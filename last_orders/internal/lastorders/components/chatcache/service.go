package chatcache

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"last_orders/internal/lastorders/components/sourcewatch"
	"last_orders/internal/lastorders/components/sse"

	"github.com/google/uuid"
)

const (
	entryLifetime = 2 * time.Hour
	initialWait   = 5 * time.Second
	retryDelay    = 5 * time.Second
)

type Service struct {
	store                  *Store
	source                 Source
	logger                 *slog.Logger
	now                    func() time.Time
	hub                    *sse.Hub
	mu                     sync.Mutex
	entries                map[string]*entry
	streamCount            int
	closed                 bool
	capacityApproachLogged map[string]bool
}

type entry struct {
	key           string
	scopeType     string
	scopeID       string
	owner         string
	validUntil    time.Time
	lastActive    time.Time
	ctx           context.Context
	cancel        context.CancelFunc
	changed       chan struct{}
	ready         bool
	available     bool
	retired       bool
	streams       int
	watch         *sourcewatch.Watch
	lifecycle     *sourcewatch.Lifecycle
	failureLogged bool
}

func NewService(store *Store, source Source, hub *sse.Hub, logger *slog.Logger, now func() time.Time) (*Service, error) {
	if store == nil {
		return nil, fmt.Errorf("chat projection store is required")
	}
	if source == nil {
		return nil, fmt.Errorf("chat source is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	if now == nil {
		now = time.Now
	}
	return &Service{store: store, source: source, logger: logger, now: now, hub: hub, entries: make(map[string]*entry), capacityApproachLogged: make(map[string]bool)}, nil
}

func (s *Service) Ready() <-chan struct{} {
	ready := make(chan struct{})
	close(ready)
	return ready
}

func (s *Service) Newest(ctx context.Context, scopeType, scopeID string) ([]Message, string, int64, error) {
	if scopeType == "" || scopeID == "" {
		return nil, "", 0, ErrUnavailable
	}
	current, err := s.admit(scopeType, scopeID)
	if err != nil {
		return nil, "", 0, err
	}
	timer := time.NewTimer(initialWait)
	defer timer.Stop()
	for {
		s.mu.Lock()
		if current.retired {
			s.mu.Unlock()
			return nil, "", 0, ErrUnavailable
		}
		if current.ready && current.available {
			snapshot, readErr := s.store.Get(ctx, scopeType, scopeID, current.owner)
			if readErr == nil {
				s.mu.Unlock()
				return snapshot.Messages, snapshot.Generation, snapshot.Sequence, nil
			}
			s.mu.Unlock()
			if ctx.Err() != nil {
				return nil, "", 0, ctx.Err()
			}
			return nil, "", 0, readErr
		}
		changed := current.changed
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, "", 0, ctx.Err()
		case <-timer.C:
			return nil, "", 0, ErrUnavailable
		case <-changed:
		}
	}
}

func chatKey(scopeType, scopeID string) string { return scopeType + "\x00" + scopeID }

func (s *Service) admit(scopeType, scopeID string) (*entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrUnavailable
	}
	key := chatKey(scopeType, scopeID)
	if current := s.entries[key]; current != nil && !current.retired {
		return current, nil
	}
	if len(s.entries) >= ScopeLimit {
		var victim *entry
		for _, candidate := range s.entries {
			if candidate.retired || candidate.streams > 0 {
				continue
			}
			if victim == nil || candidate.lastActive.Before(victim.lastActive) {
				victim = candidate
			}
		}
		if victim == nil {
			s.logger.Warn("chat projection admission rejected", "limit", ScopeLimit, "current_count", len(s.entries))
			return nil, ErrCapacity
		}
		s.logger.Info("chat projection capacity eviction", "limit", ScopeLimit, "current_count", len(s.entries))
		delete(s.entries, victim.key)
		victim.retired = true
		victim.cancel()
		if victim.watch != nil {
			victim.lifecycle.Retire()
			victim.watch = nil
		}
		signalEntry(victim)
		storeCtx, cancelStore := context.WithTimeout(context.Background(), 5*time.Second)
		_ = s.store.DeleteIfOwner(storeCtx, victim.scopeType, victim.scopeID, victim.owner)
		cancelStore()
	}
	owner := uuid.NewString()
	validUntil := s.now().Add(entryLifetime)
	storeCtx, cancelStore := context.WithTimeout(context.Background(), 5*time.Second)
	err := s.store.Admit(storeCtx, scopeType, scopeID, owner, validUntil)
	cancelStore()
	if err != nil {
		s.logger.Warn("chat projection admission failed", "scope_type", scopeType, "error_type", fmt.Sprintf("%T", err))
		return nil, ErrUnavailable
	}
	watchCtx, cancel := context.WithCancel(context.Background())
	current := &entry{key: key, scopeType: scopeType, scopeID: scopeID, owner: owner, validUntil: validUntil, lastActive: s.now(), ctx: watchCtx, cancel: cancel, changed: make(chan struct{}), lifecycle: sourcewatch.NewLifecycle()}
	s.entries[key] = current
	s.logCapacityApproach("scope", ScopeLimit, len(s.entries))
	go s.observe(current)
	return current, nil
}

func (s *Service) observe(current *entry) {
	for current.ctx.Err() == nil {
		watchCtx, cancelWatch := context.WithCancel(current.ctx)
		stream, err := s.source.Watch(watchCtx, current.scopeType, current.scopeID)
		if err != nil {
			cancelWatch()
			s.markUnavailable(current, err)
			if !waitChatRetry(current.ctx) {
				return
			}
			continue
		}
		watch := sourcewatch.New(cancelWatch, stream)
		stopStream := func() { watch.Stop(); s.clearWatch(current, watch) }
		s.setWatch(current, watch)
		documents, err := stream.Next()
		if err != nil {
			stopStream()
			s.markUnavailable(current, err)
			if !waitChatRetry(current.ctx) {
				return
			}
			continue
		}
		messages := projectionFromDocuments(documents)
		snapshot, err := s.apply(current, messages, nil)
		if err != nil {
			stopStream()
			s.markUnavailable(current, err)
			if !waitChatRetry(current.ctx) {
				return
			}
			continue
		}
		s.markAvailable(current)
		if s.hub != nil && snapshot.Sequence > 0 {
			s.hub.PublishChanged(chatKey("view", ""), snapshot.Sequence)
			s.hub.PublishChanged("chat:"+current.scopeType+":"+current.scopeID, snapshot.Sequence)
		}
		for current.ctx.Err() == nil {
			documents, err = stream.Next()
			if err != nil {
				stopStream()
				s.markUnavailable(current, err)
				break
			}
			messages = projectionFromDocuments(documents)
			renew := s.now().Add(entryLifetime)
			snapshot, err = s.apply(current, messages, &renew)
			if err != nil {
				stopStream()
				s.markUnavailable(current, err)
				break
			}
			if s.hub != nil {
				s.hub.PublishChanged("chat:"+current.scopeType+":"+current.scopeID, snapshot.Sequence)
			}
		}
		stopStream()
		if !waitChatRetry(current.ctx) {
			return
		}
	}
}

func projectionFromDocuments(documents []Document) []Message {
	messages := make([]Message, 0, len(documents))
	for _, document := range documents {
		if !document.Exists || document.Data == nil {
			continue
		}
		text, _ := document.Data["text"].(string)
		uid, _ := document.Data["uid"].(string)
		name, _ := document.Data["displayName"].(string)
		if name == "" {
			name, _ = document.Data["name"].(string)
		}
		created := document.Version
		if value, ok := document.Data["createdAt"].(time.Time); ok {
			created = value
		}
		messages = append(messages, Message{ID: document.ID, AuthorUserID: uid, Text: text, DisplayName: name, CreatedAt: created})
	}
	sort.Slice(messages, func(i, j int) bool {
		if messages[i].CreatedAt.Equal(messages[j].CreatedAt) {
			return messages[i].ID < messages[j].ID
		}
		return messages[i].CreatedAt.Before(messages[j].CreatedAt)
	})
	if len(messages) > NewestLimit {
		messages = append([]Message(nil), messages[len(messages)-NewestLimit:]...)
	}
	return messages
}

func (s *Service) apply(current *entry, messages []Message, renew *time.Time) (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries[current.key] != current || current.retired {
		return Snapshot{}, ErrRetired
	}
	return s.store.Apply(current.ctx, current.scopeType, current.scopeID, current.owner, messages, renew)
}

func (s *Service) setWatch(current *entry, watch *sourcewatch.Watch) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries[current.key] != current || current.retired || !current.lifecycle.AttachWatch(watch) {
		watch.Stop()
		return
	}
	current.watch = watch
}

func (s *Service) clearWatch(current *entry, watch *sourcewatch.Watch) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current.lifecycle.ClearWatch(watch)
	if current.watch == watch {
		current.watch = nil
	}
}

func (s *Service) markAvailable(current *entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries[current.key] != current || current.retired {
		return
	}
	current.ready = true
	current.available = true
	current.failureLogged = false
	signalEntry(current)
}

func (s *Service) markUnavailable(current *entry, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries[current.key] != current || current.retired {
		return
	}
	current.available = false
	signalEntry(current)
	if s.hub != nil {
		s.hub.ResetView("chat:" + current.scopeType + ":" + current.scopeID)
	}
	if !current.failureLogged {
		s.logger.Warn("chat projection source unavailable", "scope_type", current.scopeType, "error_type", fmt.Sprintf("%T", err))
		current.failureLogged = true
	}
}

func (s *Service) AcceptStream(ctx context.Context, scopeType, scopeID string) error {
	s.mu.Lock()
	if s.streamCount >= StreamLimit {
		s.mu.Unlock()
		s.logger.Warn("chat stream capacity rejected", "limit", StreamLimit, "current_count", s.streamCount)
		return ErrCapacity
	}
	key := chatKey(scopeType, scopeID)
	current := s.entries[key]
	if current == nil || current.retired {
		s.mu.Unlock()
		return ErrUnavailable
	}
	s.streamCount++
	current.streams++
	validUntil := s.now().Add(entryLifetime)
	current.validUntil = validUntil
	current.lastActive = s.now()
	owner := current.owner
	s.logCapacityApproach("stream", StreamLimit, s.streamCount)
	s.mu.Unlock()
	if err := s.store.Renew(context.Background(), scopeType, scopeID, owner, validUntil); err != nil {
		s.mu.Lock()
		s.streamCount--
		current.streams--
		s.mu.Unlock()
		return err
	}
	go func() { <-ctx.Done(); s.ReleaseStream(scopeType, scopeID, owner) }()
	return nil
}

func (s *Service) logCapacityApproach(resource string, limit, count int) {
	if s == nil || s.logger == nil || count < (limit*80/100) {
		return
	}
	threshold := (limit * 90) / 100
	if count >= threshold {
		threshold = (limit * 90) / 100
	} else {
		threshold = (limit * 80) / 100
	}
	key := fmt.Sprintf("%s:%d", resource, threshold)
	if s.capacityApproachLogged == nil {
		s.capacityApproachLogged = make(map[string]bool)
	}
	if s.capacityApproachLogged[key] {
		return
	}
	s.capacityApproachLogged[key] = true
	s.logger.Warn("chat capacity approaching", "resource", resource, "limit", limit, "current_count", count)
}

func (s *Service) ReleaseStream(scopeType, scopeID, owner string) {
	s.mu.Lock()
	key := chatKey(scopeType, scopeID)
	current := s.entries[key]
	if current == nil || current.owner != owner {
		s.mu.Unlock()
		return
	}
	if current.streams > 0 {
		current.streams--
	}
	if s.streamCount > 0 {
		s.streamCount--
	}
	validUntil := s.now().Add(entryLifetime)
	current.validUntil = validUntil
	current.lastActive = s.now()
	s.mu.Unlock()
	_ = s.store.Renew(context.Background(), scopeType, scopeID, owner, validUntil)
}

func (s *Service) EvictExpired(ctx context.Context, now time.Time) error {
	s.mu.Lock()
	expired, err := s.store.Expired(ctx, now)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	watches := make([]*sourcewatch.Watch, 0)
	for _, item := range expired {
		key := chatKey(item.ScopeType, item.ScopeID)
		current := s.entries[key]
		if current != nil && current.owner == item.Owner && current.streams == 0 {
			delete(s.entries, key)
			current.retired = true
			current.cancel()
			if current.watch != nil {
				if watch := current.lifecycle.Retire(); watch != nil {
					watches = append(watches, watch)
				}
				current.watch = nil
			}
			signalEntry(current)
		}
	}
	s.mu.Unlock()
	for _, watch := range watches {
		watch.Stop()
	}
	for _, item := range expired {
		if err := s.store.DeleteIfOwner(ctx, item.ScopeType, item.ScopeID, item.Owner); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	watches := make([]*sourcewatch.Watch, 0)
	for key, current := range s.entries {
		delete(s.entries, key)
		current.retired = true
		current.cancel()
		if current.watch != nil {
			if watch := current.lifecycle.Retire(); watch != nil {
				watches = append(watches, watch)
			}
			current.watch = nil
		}
		signalEntry(current)
	}
	s.streamCount = 0
	s.mu.Unlock()
	for _, watch := range watches {
		watch.Stop()
	}
}

func signalEntry(current *entry) {
	select {
	case current.changed <- struct{}{}:
	default:
	}
}
func waitChatRetry(ctx context.Context) bool {
	timer := time.NewTimer(retryDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
