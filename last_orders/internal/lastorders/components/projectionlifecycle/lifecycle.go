package projectionlifecycle

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	entryLifetime = 6 * time.Hour
	retryDelay    = 5 * time.Second
	initialWait   = 5 * time.Second
)

var ErrUnavailable = errors.New("projection lifecycle entry unavailable")
var ErrAbsent = errors.New("projection source confirmed absence")

type Stream[T any] interface {
	Next() (T, error)
	Stop()
}

type Source[K comparable, T any] interface {
	Watch(context.Context, K) (Stream[T], error)
}

type ExpiredEntry[K comparable] struct {
	Key   K
	Owner string
}

type VictimCandidate[K comparable] struct {
	Key        K
	LastActive time.Time
}

type CapacityPolicy[K comparable] func([]VictimCandidate[K]) (K, bool)

func LeastRecentlyActive[K comparable](candidates []VictimCandidate[K]) (K, bool) {
	if len(candidates) == 0 {
		var zero K
		return zero, false
	}
	victim := candidates[0]
	for _, candidate := range candidates[1:] {
		if candidate.LastActive.Before(victim.LastActive) {
			victim = candidate
		}
	}
	return victim.Key, true
}

type Config[K comparable, T any] struct {
	Capacity        int
	CapacityPolicy  CapacityPolicy[K]
	CapacityEvicted func(limit, currentCount int)
	Source          Source[K, T]
	Admit           func(context.Context, K, string, time.Time) error
	Apply           func(context.Context, K, string, T) error
	Recent          func(T) bool
	Absent          func(T) bool
	OnAbsent        func(K)
	Delete          func(context.Context, K, string) error
	Expired         func(context.Context, time.Time) ([]ExpiredEntry[K], error)
	Reset           func(K)
	WatchOpened     func(K)
	Baseline        func(K)
	Failure         func(K, error)
	Now             func() time.Time
}

type Lifecycle[K comparable, T any] struct {
	config  Config[K, T]
	mu      sync.Mutex
	entries map[K]*runtimeEntry[K, T]
	closed  bool
	workers sync.WaitGroup
}

type runtimeEntry[K comparable, T any] struct {
	key           K
	owner         string
	validUntil    time.Time
	lastActive    time.Time
	ctx           context.Context
	cancel        context.CancelFunc
	changed       chan struct{}
	ready         bool
	available     bool
	retired       bool
	terminalErr   error
	failureLogged bool
	watch         *managedWatch[T]
}

type Entry[K comparable, T any] struct {
	lifecycle    *Lifecycle[K, T]
	current      *runtimeEntry[K, T]
	waitDeadline time.Time
}

type managedWatch[T any] struct {
	stream Stream[T]
	cancel context.CancelFunc
	once   sync.Once
}

func New[K comparable, T any](config Config[K, T]) (*Lifecycle[K, T], error) {
	if config.Source == nil {
		return nil, fmt.Errorf("projection source is required")
	}
	if config.Admit == nil || config.Apply == nil || config.Delete == nil {
		return nil, fmt.Errorf("projection admission, apply, and delete callbacks are required")
	}
	if config.Capacity < 0 {
		return nil, fmt.Errorf("projection capacity cannot be negative")
	}
	if config.Capacity > 0 && config.CapacityPolicy == nil {
		return nil, fmt.Errorf("projection capacity policy is required when capacity is set")
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	return &Lifecycle[K, T]{config: config, entries: make(map[K]*runtimeEntry[K, T])}, nil
}

func (lifecycle *Lifecycle[K, T]) Acquire(ctx context.Context, key K) (*Entry[K, T], error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	waitDeadline := time.Now().Add(initialWait)
	for {
		lifecycle.mu.Lock()
		if lifecycle.closed {
			lifecycle.mu.Unlock()
			return nil, ErrUnavailable
		}
		if current := lifecycle.entries[key]; current != nil && !current.retired {
			if lifecycle.config.Now().Before(current.validUntil) {
				entry := newEntry(lifecycle, current, waitDeadline)
				lifecycle.mu.Unlock()
				return entry, nil
			}
			watch := lifecycle.retireLocked(current)
			lifecycle.mu.Unlock()
			watch.stop()
			if err := lifecycle.deleteWithTimeout(current.key, current.owner); err != nil {
				return nil, fmt.Errorf("%w: retire expired projection: %v", ErrUnavailable, err)
			}
			continue
		}
		if capacity := lifecycle.config.Capacity; capacity > 0 && len(lifecycle.entries) >= capacity {
			candidates := make([]VictimCandidate[K], 0, len(lifecycle.entries))
			for candidateKey, candidate := range lifecycle.entries {
				candidates = append(candidates, VictimCandidate[K]{Key: candidateKey, LastActive: candidate.lastActive})
			}
			victimKey, ok := lifecycle.config.CapacityPolicy(candidates)
			victim := lifecycle.entries[victimKey]
			if !ok || victim == nil {
				lifecycle.mu.Unlock()
				return nil, fmt.Errorf("capacity policy did not select an active projection entry")
			}
			watch := lifecycle.retireLocked(victim)
			currentCount := len(lifecycle.entries) + 1
			lifecycle.mu.Unlock()
			if lifecycle.config.CapacityEvicted != nil {
				lifecycle.config.CapacityEvicted(capacity, currentCount)
			}
			watch.stop()
			if err := lifecycle.deleteWithTimeout(victim.key, victim.owner); err != nil {
				return nil, fmt.Errorf("retire least-recently-active projection: %w", err)
			}
			continue
		}

		owner := uuid.NewString()
		now := lifecycle.config.Now()
		validUntil := now.Add(entryLifetime)
		admitCtx, cancelAdmit := context.WithDeadline(ctx, waitDeadline)
		err := lifecycle.config.Admit(admitCtx, key, owner, validUntil)
		if err == nil {
			err = admitCtx.Err()
		}
		cancelAdmit()
		if err != nil {
			lifecycle.mu.Unlock()
			return nil, fmt.Errorf("%w: admit projection: %v", ErrUnavailable, err)
		}
		watchCtx, cancel := context.WithCancel(context.Background())
		current := &runtimeEntry[K, T]{
			key: key, owner: owner, validUntil: validUntil, lastActive: now,
			ctx: watchCtx, cancel: cancel, changed: make(chan struct{}),
		}
		lifecycle.entries[key] = current
		lifecycle.workers.Add(1)
		go lifecycle.observe(current)
		entry := newEntry(lifecycle, current, waitDeadline)
		lifecycle.mu.Unlock()
		return entry, nil
	}
}

func (lifecycle *Lifecycle[K, T]) Lookup(key K) (*Entry[K, T], bool) {
	lifecycle.mu.Lock()
	defer lifecycle.mu.Unlock()
	if lifecycle.closed {
		return nil, false
	}
	current := lifecycle.entries[key]
	if current == nil || current.retired || !lifecycle.config.Now().Before(current.validUntil) {
		return nil, false
	}
	return newEntry(lifecycle, current, time.Now().Add(initialWait)), true
}

func newEntry[K comparable, T any](lifecycle *Lifecycle[K, T], current *runtimeEntry[K, T], waitDeadline time.Time) *Entry[K, T] {
	return &Entry[K, T]{lifecycle: lifecycle, current: current, waitDeadline: waitDeadline}
}

func (entry *Entry[K, T]) Owner() string {
	return entry.current.owner
}

func (lifecycle *Lifecycle[K, T]) Len() int {
	lifecycle.mu.Lock()
	defer lifecycle.mu.Unlock()
	return len(lifecycle.entries)
}

func (entry *Entry[K, T]) Touch() bool {
	lifecycle := entry.lifecycle
	current := entry.current
	lifecycle.mu.Lock()
	defer lifecycle.mu.Unlock()
	now := lifecycle.config.Now()
	if lifecycle.closed || current.retired || lifecycle.entries[current.key] != current || !now.Before(current.validUntil) {
		return false
	}
	current.lastActive = now
	return true
}

func (entry *Entry[K, T]) WithReady(ctx context.Context, use func(string) error) error {
	if use == nil {
		return fmt.Errorf("projection use callback is required")
	}
	return entry.lifecycle.withReady(ctx, entry.current, entry.waitDeadline, use)
}

func (lifecycle *Lifecycle[K, T]) withReady(ctx context.Context, current *runtimeEntry[K, T], waitDeadline time.Time, use func(string) error) error {
	waitCtx, cancelWait := context.WithDeadline(ctx, waitDeadline)
	defer cancelWait()
	for {
		lifecycle.mu.Lock()
		if lifecycle.closed || current.retired || lifecycle.entries[current.key] != current {
			if errors.Is(current.terminalErr, ErrAbsent) {
				lifecycle.mu.Unlock()
				return ErrAbsent
			}
			lifecycle.mu.Unlock()
			return ErrUnavailable
		}
		if !lifecycle.config.Now().Before(current.validUntil) {
			watch := lifecycle.retireLocked(current)
			lifecycle.mu.Unlock()
			watch.stop()
			if err := lifecycle.deleteWithTimeout(current.key, current.owner); err != nil {
				return fmt.Errorf("%w: delete expired projection: %v", ErrUnavailable, err)
			}
			return ErrUnavailable
		}
		if current.ready && current.available {
			err := use(current.owner)
			if err == nil {
				lifecycle.mu.Unlock()
				return nil
			}
			if ctx.Err() != nil {
				lifecycle.mu.Unlock()
				return ctx.Err()
			}
			watch := lifecycle.failLocked(current, err)
			lifecycle.mu.Unlock()
			watch.stop()
		} else {
			changed := current.changed
			lifecycle.mu.Unlock()
			select {
			case <-waitCtx.Done():
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return ErrUnavailable
			case <-changed:
			}
		}
	}
}

func (lifecycle *Lifecycle[K, T]) observe(current *runtimeEntry[K, T]) {
	defer lifecycle.workers.Done()
	for current.ctx.Err() == nil {
		watchCtx, cancelWatch := context.WithCancel(current.ctx)
		stream, err := lifecycle.config.Source.Watch(watchCtx, current.key)
		if err == nil && stream == nil {
			err = fmt.Errorf("projection source returned a nil stream")
		}
		if err != nil {
			cancelWatch()
			if current.ctx.Err() != nil {
				return
			}
			lifecycle.fail(current, nil, err)
			if !waitRetry(current.ctx) {
				return
			}
			continue
		}

		watch := &managedWatch[T]{stream: stream, cancel: cancelWatch}
		if !lifecycle.attach(current, watch) {
			watch.stop()
			return
		}
		baseline := true
		for current.ctx.Err() == nil {
			change, nextErr := stream.Next()
			if nextErr != nil {
				if current.ctx.Err() != nil {
					watch.stop()
					return
				}
				if watchCtx.Err() == nil {
					lifecycle.fail(current, watch, nextErr)
				} else {
					watch.stop()
				}
				break
			}
			if err := lifecycle.apply(current, change, baseline); err != nil {
				break
			}
			baseline = false
		}
		watch.stop()
		if !waitRetry(current.ctx) {
			return
		}
	}
}

func (lifecycle *Lifecycle[K, T]) attach(current *runtimeEntry[K, T], watch *managedWatch[T]) bool {
	lifecycle.mu.Lock()
	defer lifecycle.mu.Unlock()
	if lifecycle.closed || current.retired || lifecycle.entries[current.key] != current {
		return false
	}
	current.watch = watch
	if lifecycle.config.WatchOpened != nil {
		lifecycle.config.WatchOpened(current.key)
	}
	return true
}

func (lifecycle *Lifecycle[K, T]) apply(current *runtimeEntry[K, T], change T, baseline bool) error {
	lifecycle.mu.Lock()
	if lifecycle.closed || current.retired || lifecycle.entries[current.key] != current {
		lifecycle.mu.Unlock()
		return ErrUnavailable
	}
	if lifecycle.config.Absent != nil && lifecycle.config.Absent(change) {
		current.terminalErr = ErrAbsent
		watch := lifecycle.retireLocked(current)
		lifecycle.mu.Unlock()
		watch.stop()
		if lifecycle.config.OnAbsent != nil {
			lifecycle.config.OnAbsent(current.key)
		}
		if err := lifecycle.deleteWithTimeout(current.key, current.owner); err != nil {
			return fmt.Errorf("%w: delete absent projection: %v", ErrUnavailable, err)
		}
		return ErrAbsent
	}
	err := lifecycle.config.Apply(current.ctx, current.key, current.owner, change)
	if err != nil {
		stopped := lifecycle.failLocked(current, err)
		lifecycle.mu.Unlock()
		stopped.stop()
		return err
	}
	if lifecycle.config.Recent != nil && lifecycle.config.Recent(change) {
		current.lastActive = lifecycle.config.Now()
	}
	if baseline {
		current.ready = true
		current.available = true
		current.failureLogged = false
		if lifecycle.config.Baseline != nil {
			lifecycle.config.Baseline(current.key)
		}
		signal(current)
	}
	lifecycle.mu.Unlock()
	return nil
}

func (lifecycle *Lifecycle[K, T]) fail(current *runtimeEntry[K, T], watch *managedWatch[T], err error) {
	lifecycle.mu.Lock()
	stopped := lifecycle.failLocked(current, err)
	if watch != nil && stopped == nil && current.watch == watch {
		current.watch = nil
		stopped = watch
	}
	lifecycle.mu.Unlock()
	stopped.stop()
}

func (lifecycle *Lifecycle[K, T]) failLocked(current *runtimeEntry[K, T], err error) *managedWatch[T] {
	if lifecycle.closed || current.retired || lifecycle.entries[current.key] != current {
		return nil
	}
	current.available = false
	if lifecycle.config.Reset != nil {
		lifecycle.config.Reset(current.key)
	}
	if !current.failureLogged && lifecycle.config.Failure != nil {
		lifecycle.config.Failure(current.key, err)
	}
	current.failureLogged = true
	signal(current)
	watch := current.watch
	current.watch = nil
	return watch
}

func (lifecycle *Lifecycle[K, T]) retireLocked(current *runtimeEntry[K, T]) *managedWatch[T] {
	if lifecycle.config.Reset != nil {
		lifecycle.config.Reset(current.key)
	}
	current.retired = true
	current.cancel()
	delete(lifecycle.entries, current.key)
	signal(current)
	watch := current.watch
	current.watch = nil
	return watch
}

func (lifecycle *Lifecycle[K, T]) Retire(ctx context.Context, key K) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	lifecycle.mu.Lock()
	current := lifecycle.entries[key]
	if current == nil || current.retired {
		lifecycle.mu.Unlock()
		return nil
	}
	watch := lifecycle.retireLocked(current)
	lifecycle.mu.Unlock()
	watch.stop()
	if err := lifecycle.config.Delete(ctx, key, current.owner); err != nil {
		return fmt.Errorf("delete retired projection entry: %w", err)
	}
	return nil
}

func (lifecycle *Lifecycle[K, T]) Sweep(ctx context.Context, now time.Time) error {
	var expired []ExpiredEntry[K]
	if lifecycle.config.Expired != nil {
		var err error
		expired, err = lifecycle.config.Expired(ctx, now)
		if err != nil {
			return fmt.Errorf("list expired projection entries: %w", err)
		}
	}

	type ownedKey struct {
		key   K
		owner string
	}
	toDelete := make(map[ownedKey]struct{}, len(expired))
	for _, item := range expired {
		toDelete[ownedKey{key: item.Key, owner: item.Owner}] = struct{}{}
	}
	var watches []*managedWatch[T]
	lifecycle.mu.Lock()
	for key, current := range lifecycle.entries {
		if !current.retired && !now.Before(current.validUntil) {
			toDelete[ownedKey{key: key, owner: current.owner}] = struct{}{}
			if watch := lifecycle.retireLocked(current); watch != nil {
				watches = append(watches, watch)
			}
		}
	}
	closed := lifecycle.closed
	lifecycle.mu.Unlock()

	for _, watch := range watches {
		watch.stop()
	}
	if closed {
		return nil
	}
	for item := range toDelete {
		if err := lifecycle.config.Delete(ctx, item.key, item.owner); err != nil {
			return fmt.Errorf("delete expired projection entry: %w", err)
		}
	}
	return nil
}

func (lifecycle *Lifecycle[K, T]) deleteWithTimeout(key K, owner string) error {
	ctx, cancel := context.WithTimeout(context.Background(), initialWait)
	defer cancel()
	return lifecycle.config.Delete(ctx, key, owner)
}

func (lifecycle *Lifecycle[K, T]) Close() {
	lifecycle.mu.Lock()
	if lifecycle.closed {
		lifecycle.mu.Unlock()
		return
	}
	lifecycle.closed = true
	watches := make([]*managedWatch[T], 0, len(lifecycle.entries))
	for key, current := range lifecycle.entries {
		delete(lifecycle.entries, key)
		if lifecycle.config.Reset != nil {
			lifecycle.config.Reset(key)
		}
		current.retired = true
		current.cancel()
		signal(current)
		if current.watch != nil {
			watches = append(watches, current.watch)
			current.watch = nil
		}
	}
	lifecycle.mu.Unlock()
	for _, watch := range watches {
		watch.stop()
	}
	lifecycle.workers.Wait()
}

func (watch *managedWatch[T]) stop() {
	if watch == nil {
		return
	}
	watch.once.Do(func() {
		watch.cancel()
		watch.stream.Stop()
	})
}

func waitRetry(ctx context.Context) bool {
	timer := time.NewTimer(retryDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}

func signal[K comparable, T any](current *runtimeEntry[K, T]) {
	close(current.changed)
	current.changed = make(chan struct{})
}
