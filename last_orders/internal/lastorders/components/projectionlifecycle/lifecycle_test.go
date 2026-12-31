package projectionlifecycle

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type testSource struct {
	mu         sync.Mutex
	watchCount int
	started    chan struct{}
	release    chan struct{}
	stopped    chan struct{}
	onStop     func()
}

func (source *testSource) Watch(ctx context.Context, _ string) (Stream[string], error) {
	source.mu.Lock()
	source.watchCount++
	source.mu.Unlock()
	select {
	case source.started <- struct{}{}:
	default:
	}
	return &testStream{ctx: ctx, release: source.release, stopped: source.stopped, onStop: source.onStop}, nil
}

func (source *testSource) watches() int {
	source.mu.Lock()
	defer source.mu.Unlock()
	return source.watchCount
}

type testStream struct {
	ctx     context.Context
	release <-chan struct{}
	stopped chan struct{}
	onStop  func()
	sent    bool
}

func (stream *testStream) Next() (string, error) {
	if !stream.sent {
		stream.sent = true
		select {
		case <-stream.release:
			return "baseline", nil
		case <-stream.ctx.Done():
			return "", stream.ctx.Err()
		}
	}
	<-stream.ctx.Done()
	return "", stream.ctx.Err()
}

func (stream *testStream) Stop() {
	if stream.onStop != nil {
		stream.onStop()
	}
	if stream.stopped != nil {
		close(stream.stopped)
	}
}

func TestConcurrentAcquireSharesWatchAndWaitsForCommittedBaseline(t *testing.T) {
	source := &testSource{started: make(chan struct{}, 1), release: make(chan struct{})}
	applyStarted := make(chan struct{})
	applyRelease := make(chan struct{})
	clock := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	lifecycle, err := New(Config[string, string]{
		Source: source,
		Admit:  func(context.Context, string, string, time.Time) error { return nil },
		Apply: func(context.Context, string, string, string) error {
			close(applyStarted)
			<-applyRelease
			return nil
		},
		Delete: func(context.Context, string, string) error { return nil },
		Now:    func() time.Time { return clock },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lifecycle.Close)

	const callers = 8
	entries := make([]*Entry[string, string], callers)
	var callersDone sync.WaitGroup
	for index := range callers {
		callersDone.Add(1)
		go func(index int) {
			defer callersDone.Done()
			entry, acquireErr := lifecycle.Acquire(t.Context(), "meet-a")
			if acquireErr != nil {
				t.Errorf("acquire entry: %v", acquireErr)
				return
			}
			entries[index] = entry
		}(index)
	}
	callersDone.Wait()
	for _, entry := range entries[1:] {
		if entry.Owner() != entries[0].Owner() {
			t.Fatal("concurrent admission returned different owners")
		}
	}

	used := make(chan struct{}, 1)
	useResult := make(chan error, 1)
	go func() {
		useResult <- entries[0].WithReady(t.Context(), func(string) error {
			used <- struct{}{}
			return nil
		})
	}()
	select {
	case <-source.started:
	case <-time.After(time.Second):
		t.Fatal("source watch did not start")
	}
	close(source.release)
	select {
	case <-applyStarted:
	case <-time.After(time.Second):
		t.Fatal("baseline was not passed to the projection adapter")
	}
	select {
	case <-used:
		t.Fatal("entry was used before the baseline apply completed")
	default:
	}
	close(applyRelease)
	select {
	case err := <-useResult:
		if err != nil {
			t.Fatalf("use ready entry: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("entry did not become ready after the baseline commit")
	}
	if source.watches() != 1 {
		t.Fatalf("source watch count=%d, want one", source.watches())
	}
}

func TestConfirmedAbsenceRetiresEntryAndAllowsFreshAdmission(t *testing.T) {
	source := &absenceTestSource{}
	var admissions atomic.Int32
	var deletions atomic.Int32
	deleted := make(chan struct{})
	lifecycle, err := New(Config[string, string]{
		Source: source,
		Admit: func(context.Context, string, string, time.Time) error {
			admissions.Add(1)
			return nil
		},
		Apply: func(context.Context, string, string, string) error { return nil },
		Delete: func(context.Context, string, string) error {
			deletions.Add(1)
			close(deleted)
			return nil
		},
		Absent: func(value string) bool { return value == "missing" },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lifecycle.Close)

	first, err := lifecycle.Acquire(t.Context(), "meet-a")
	if err != nil {
		t.Fatal(err)
	}
	if err := first.WithReady(t.Context(), func(string) error { return nil }); !errors.Is(err, ErrAbsent) {
		t.Fatalf("confirmed absence error=%v, want ErrAbsent", err)
	}
	select {
	case <-deleted:
	case <-time.After(time.Second):
		t.Fatal("confirmed absence did not delete the owned admission")
	}

	second, err := lifecycle.Acquire(t.Context(), "meet-a")
	if err != nil {
		t.Fatal(err)
	}
	if err := second.WithReady(t.Context(), func(string) error { return nil }); err != nil {
		t.Fatalf("use freshly admitted entry: %v", err)
	}
	if got := admissions.Load(); got != 2 {
		t.Fatalf("admissions=%d, want a fresh admission after absence", got)
	}
	if got := deletions.Load(); got != 1 {
		t.Fatalf("deletions=%d, want the absent entry's owned row removed", got)
	}
}

type absenceTestSource struct {
	calls atomic.Int32
}

func (source *absenceTestSource) Watch(ctx context.Context, _ string) (Stream[string], error) {
	value := "missing"
	if source.calls.Add(1) > 1 {
		value = "baseline"
	}
	return &absenceTestStream{ctx: ctx, value: value}, nil
}

type absenceTestStream struct {
	ctx   context.Context
	value string
	sent  bool
}

func (stream *absenceTestStream) Next() (string, error) {
	if !stream.sent {
		stream.sent = true
		return stream.value, nil
	}
	<-stream.ctx.Done()
	return "", stream.ctx.Err()
}

func (*absenceTestStream) Stop() {}

func TestUseReadyReturnsContextErrorBeforeBaseline(t *testing.T) {
	source := &testSource{started: make(chan struct{}, 1), release: make(chan struct{})}
	lifecycle, err := New(Config[string, string]{
		Source: source,
		Admit:  func(context.Context, string, string, time.Time) error { return nil },
		Apply:  func(context.Context, string, string, string) error { return nil },
		Delete: func(context.Context, string, string) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lifecycle.Close)
	entry, err := lifecycle.Acquire(t.Context(), "meet-a")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	err = entry.WithReady(ctx, func(string) error { return nil })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("wait before baseline error=%v, want context deadline", err)
	}
}

func TestAcquireAndWithReadyShareOneRequestWaitBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := &testSource{started: make(chan struct{}, 1), release: make(chan struct{})}
		lifecycle, err := New(Config[string, string]{
			Source: source,
			Admit: func(context.Context, string, string, time.Time) error {
				time.Sleep(3 * time.Second)
				return nil
			},
			Apply:  func(context.Context, string, string, string) error { return nil },
			Delete: func(context.Context, string, string) error { return nil },
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(lifecycle.Close)

		entry, err := lifecycle.Acquire(t.Context(), "meet-a")
		if err != nil {
			t.Fatalf("admit projection: %v", err)
		}
		synctest.Wait()
		select {
		case <-source.started:
		default:
			t.Fatal("source watch did not start after admission")
		}

		time.Sleep(3 * time.Second)
		synctest.Wait()
		close(source.release)

		err = entry.WithReady(t.Context(), func(string) error { return nil })
		if !errors.Is(err, ErrUnavailable) {
			t.Fatalf("wait across admission and baseline error=%v, want the shared five-second budget to expire", err)
		}
	})
}

func TestSweepUsesFixedExpiryAndResetsBeforeStoppingAndDeleting(t *testing.T) {
	instant := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	stopped := make(chan struct{})
	var order []string
	source := &testSource{
		started: make(chan struct{}, 1), release: make(chan struct{}), stopped: stopped,
		onStop: func() { order = append(order, "stop") },
	}
	var expiry time.Time
	lifecycle, err := New(Config[string, string]{
		Source: source,
		Admit: func(_ context.Context, _ string, _ string, validUntil time.Time) error {
			expiry = validUntil
			return nil
		},
		Apply:  func(context.Context, string, string, string) error { return nil },
		Delete: func(context.Context, string, string) error { order = append(order, "delete"); return nil },
		Reset:  func(string) { order = append(order, "reset") },
		Now:    func() time.Time { return instant },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lifecycle.Close)
	entry, err := lifecycle.Acquire(t.Context(), "meet-a")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-source.started:
	case <-time.After(time.Second):
		t.Fatal("source watch did not start")
	}
	close(source.release)
	if err := entry.WithReady(t.Context(), func(string) error { return nil }); err != nil {
		t.Fatalf("wait for baseline: %v", err)
	}
	if err := entry.WithReady(t.Context(), func(string) error { return nil }); err != nil {
		t.Fatalf("reuse ready entry: %v", err)
	}
	if want := instant.Add(6 * time.Hour); !expiry.Equal(want) {
		t.Fatalf("expiry=%s, want fixed admission expiry %s", expiry, want)
	}

	instant = expiry
	if err := lifecycle.Sweep(t.Context(), instant); err != nil {
		t.Fatalf("sweep expired entry: %v", err)
	}
	select {
	case <-stopped:
	default:
		t.Fatal("expiry did not stop the source watch")
	}
	if len(order) != 3 || order[0] != "reset" || order[1] != "stop" || order[2] != "delete" {
		t.Fatalf("retirement order=%v, want reset, stop, delete", order)
	}
	if err := entry.WithReady(t.Context(), func(string) error { return nil }); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("retired entry use error=%v, want unavailable", err)
	}
}

func TestRetireResetsStopsAndDeletesTheOwnedEntry(t *testing.T) {
	stopped := make(chan struct{})
	var order []string
	source := &testSource{
		started: make(chan struct{}, 1), release: make(chan struct{}), stopped: stopped,
		onStop: func() { order = append(order, "stop") },
	}
	lifecycle, err := New(Config[string, string]{
		Source: source,
		Admit:  func(context.Context, string, string, time.Time) error { return nil },
		Apply:  func(context.Context, string, string, string) error { return nil },
		Delete: func(context.Context, string, string) error { order = append(order, "delete"); return nil },
		Reset:  func(string) { order = append(order, "reset") },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lifecycle.Close)
	entry, err := lifecycle.Acquire(t.Context(), "meet-a")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-source.started:
	case <-time.After(time.Second):
		t.Fatal("source watch did not start")
	}
	close(source.release)
	if err := entry.WithReady(t.Context(), func(string) error { return nil }); err != nil {
		t.Fatalf("wait for baseline: %v", err)
	}
	if err := lifecycle.Retire(t.Context(), "meet-a"); err != nil {
		t.Fatalf("retire entry: %v", err)
	}
	select {
	case <-stopped:
	default:
		t.Fatal("retirement did not stop the source watch")
	}
	if len(order) != 3 || order[0] != "reset" || order[1] != "stop" || order[2] != "delete" {
		t.Fatalf("retirement order=%v, want reset, stop, delete", order)
	}
	if err := entry.WithReady(t.Context(), func(string) error { return nil }); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("retired entry use error=%v, want unavailable", err)
	}
}

func TestCapacityEvictsLeastRecentlyActiveEntry(t *testing.T) {
	instant := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	var resetKeys, deletedKeys []string
	lifecycle, err := New(Config[string, string]{
		Source:         capacityTestSource{},
		Capacity:       2,
		CapacityPolicy: LeastRecentlyActive[string],
		Admit:          func(context.Context, string, string, time.Time) error { return nil },
		Apply:          func(context.Context, string, string, string) error { return nil },
		Delete: func(_ context.Context, key, _ string) error {
			deletedKeys = append(deletedKeys, key)
			return nil
		},
		Reset: func(key string) { resetKeys = append(resetKeys, key) },
		Now:   func() time.Time { return instant },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lifecycle.Close)

	leastRecent, err := lifecycle.Acquire(t.Context(), "least-recent")
	if err != nil {
		t.Fatal(err)
	}
	instant = instant.Add(time.Second)
	mostRecent, err := lifecycle.Acquire(t.Context(), "most-recent")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range []*Entry[string, string]{leastRecent, mostRecent} {
		if err := entry.WithReady(t.Context(), func(string) error { return nil }); err != nil {
			t.Fatalf("wait for baseline: %v", err)
		}
	}

	instant = instant.Add(time.Second)
	if !leastRecent.Touch() {
		t.Fatal("could not update recency of active entry")
	}
	instant = instant.Add(time.Second)
	if _, err := lifecycle.Acquire(t.Context(), "new-entry"); err != nil {
		t.Fatalf("admit entry at capacity: %v", err)
	}
	if err := mostRecent.WithReady(t.Context(), func(string) error { return nil }); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("least-recent entry error=%v, want retired entry", err)
	}
	if err := leastRecent.WithReady(t.Context(), func(string) error { return nil }); err != nil {
		t.Fatalf("touched entry was evicted: %v", err)
	}
	if len(resetKeys) != 1 || resetKeys[0] != "most-recent" {
		t.Fatalf("reset keys=%v, want [most-recent]", resetKeys)
	}
	if len(deletedKeys) != 1 || deletedKeys[0] != "most-recent" {
		t.Fatalf("deleted keys=%v, want [most-recent]", deletedKeys)
	}
}

func TestCapacityUsesConfiguredVictimPolicy(t *testing.T) {
	instant := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	lifecycle, err := New(Config[string, string]{
		Source:   capacityTestSource{},
		Capacity: 2,
		CapacityPolicy: func(candidates []VictimCandidate[string]) (string, bool) {
			for _, candidate := range candidates {
				if candidate.Key == "chosen-victim" {
					return candidate.Key, true
				}
			}
			return "", false
		},
		Admit:  func(context.Context, string, string, time.Time) error { return nil },
		Apply:  func(context.Context, string, string, string) error { return nil },
		Delete: func(context.Context, string, string) error { return nil },
		Now:    func() time.Time { return instant },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lifecycle.Close)

	chosenVictim, err := lifecycle.Acquire(t.Context(), "chosen-victim")
	if err != nil {
		t.Fatal(err)
	}
	instant = instant.Add(time.Second)
	if _, err := lifecycle.Acquire(t.Context(), "other-entry"); err != nil {
		t.Fatal(err)
	}
	if err := chosenVictim.WithReady(t.Context(), func(string) error { return nil }); err != nil {
		t.Fatalf("make chosen victim ready: %v", err)
	}

	if _, err := lifecycle.Acquire(t.Context(), "new-entry"); err != nil {
		t.Fatalf("admit at capacity: %v", err)
	}
	if err := chosenVictim.WithReady(t.Context(), func(string) error { return nil }); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("configured victim error=%v, want unavailable", err)
	}
}

type capacityTestSource struct{}

func (capacityTestSource) Watch(ctx context.Context, _ string) (Stream[string], error) {
	return &capacityTestStream{ctx: ctx}, nil
}

type capacityTestStream struct {
	ctx  context.Context
	sent bool
}

func (stream *capacityTestStream) Next() (string, error) {
	if !stream.sent {
		stream.sent = true
		return "baseline", nil
	}
	<-stream.ctx.Done()
	return "", stream.ctx.Err()
}

func (*capacityTestStream) Stop() {}

type retrySource struct {
	mu          sync.Mutex
	calls       int
	secondWatch chan struct{}
}

func (source *retrySource) Watch(ctx context.Context, _ string) (Stream[string], error) {
	source.mu.Lock()
	source.calls++
	call := source.calls
	source.mu.Unlock()
	if call == 1 {
		return &failedStream{}, nil
	}
	select {
	case source.secondWatch <- struct{}{}:
	default:
	}
	return &recoveryStream{ctx: ctx}, nil
}

type failedStream struct{}

func (*failedStream) Next() (string, error) { return "", errors.New("watch read failed") }
func (*failedStream) Stop()                 {}

type recoveryStream struct {
	ctx  context.Context
	sent bool
}

func (stream *recoveryStream) Next() (string, error) {
	if !stream.sent {
		stream.sent = true
		return "fresh-baseline", nil
	}
	<-stream.ctx.Done()
	return "", stream.ctx.Err()
}

func (*recoveryStream) Stop() {}

func TestRetryRequiresFreshBaselineBeforeEntryIsAvailable(t *testing.T) {
	source := &retrySource{secondWatch: make(chan struct{}, 1)}
	var applied []string
	var mu sync.Mutex
	var resetCount atomic.Int32
	lifecycle, err := New(Config[string, string]{
		Source: source,
		Admit:  func(context.Context, string, string, time.Time) error { return nil },
		Apply: func(_ context.Context, _, _ string, value string) error {
			mu.Lock()
			applied = append(applied, value)
			mu.Unlock()
			return nil
		},
		Delete: func(context.Context, string, string) error { return nil },
		Reset:  func(string) { resetCount.Add(1) },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lifecycle.Close)
	entry, err := lifecycle.Acquire(t.Context(), "meet-a")
	if err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	err = entry.WithReady(waitCtx, func(string) error { return nil })
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("failed watch exposed entry: %v", err)
	}
	select {
	case <-source.secondWatch:
	case <-time.After(6 * time.Second):
		t.Fatal("watch was not retried after the fixed delay")
	}
	if err := entry.WithReady(t.Context(), func(string) error { return nil }); err != nil {
		t.Fatalf("use entry after fresh baseline: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(applied) != 1 || applied[0] != "fresh-baseline" {
		t.Fatalf("applied snapshots=%v, want only the fresh recovery baseline", applied)
	}
	if resetCount.Load() == 0 {
		t.Fatal("watch failure did not reset the affected view")
	}
}

func TestCloseStopsAndJoinsBlockedWatchWorker(t *testing.T) {
	source := &testSource{started: make(chan struct{}, 1), release: make(chan struct{})}
	lifecycle, err := New(Config[string, string]{
		Source: source,
		Admit:  func(context.Context, string, string, time.Time) error { return nil },
		Apply:  func(context.Context, string, string, string) error { return nil },
		Delete: func(context.Context, string, string) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lifecycle.Acquire(t.Context(), "meet-a"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-source.started:
	case <-time.After(time.Second):
		t.Fatal("source watch did not start")
	}
	closed := make(chan struct{})
	go func() {
		lifecycle.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("close did not stop and join the blocked watch worker")
	}
}
