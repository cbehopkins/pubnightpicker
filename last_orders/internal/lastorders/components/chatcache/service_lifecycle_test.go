package chatcache

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"last_orders/internal/lastorders/basestore"
	"last_orders/internal/lastorders/components/sse"
)

type lifecycleEmptySource struct{}

func (lifecycleEmptySource) Watch(ctx context.Context, _, _ string) (Stream, error) {
	return &lifecycleEmptyStream{ctx: ctx}, nil
}

type lifecycleEmptyStream struct{ ctx context.Context }

func (s *lifecycleEmptyStream) Next() ([]Document, error) {
	select {
	case <-s.ctx.Done():
		return nil, s.ctx.Err()
	case <-time.After(time.Millisecond):
		return []Document{}, nil
	}
}

func (*lifecycleEmptyStream) Stop() {}

func TestNewestReturnsEmptyBaseline(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	base, err := basestore.New(db)
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(base)
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewService(store, lifecycleEmptySource{}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	messages, _, _, err := service.Newest(ctx, "global", "main")
	if err != nil {
		t.Fatalf("Newest returned error: %v", err)
	}
	if len(messages) != 0 {
		t.Fatalf("Newest messages=%+v, want empty", messages)
	}
}

func TestChatScopeExpiryIsFixedAtSixHours(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	base, err := basestore.New(db)
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(base)
	if err != nil {
		t.Fatal(err)
	}
	instant := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	service, err := NewService(store, fixedBaselineSource{}, nil, nil, func() time.Time { return instant })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })

	ctx := t.Context()
	if _, _, _, err := service.Newest(ctx, "global", "main"); err != nil {
		t.Fatalf("admit empty chat scope: %v", err)
	}
	instant = instant.Add(6*time.Hour - time.Second)
	streamContext, cancelStream := context.WithCancel(ctx)
	defer cancelStream()
	if err := service.AcceptStream(streamContext, "global", "main"); err != nil {
		t.Fatalf("accept stream before fixed expiry: %v", err)
	}
	cancelStream()
	waitForStreamCleanup(t, service)
	if _, _, _, err := service.Newest(ctx, "global", "main"); err != nil {
		t.Fatalf("read scope before its fixed expiry: %v", err)
	}
	expired, err := store.Expired(ctx, instant)
	if err != nil {
		t.Fatal(err)
	}
	if len(expired) != 0 {
		t.Fatalf("scope expired before six hours: %+v", expired)
	}

	instant = instant.Add(time.Second)
	expired, err = store.Expired(ctx, instant)
	if err != nil {
		t.Fatal(err)
	}
	if len(expired) != 1 {
		t.Fatalf("expired scopes=%d at six hours, want 1", len(expired))
	}
}

func TestNewMessageRecencyEvictsAndResetsLeastRecentStream(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	base, err := basestore.New(db)
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(base)
	if err != nil {
		t.Fatal(err)
	}
	instant := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	source := newControlledChatSource()
	hub := sse.NewHub()
	t.Cleanup(hub.Shutdown)
	service, err := NewService(store, source, hub, nil, func() time.Time { return instant })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)

	for index := 0; index < ScopeLimit; index++ {
		instant = time.Date(2026, 12, 2, 12, index, 0, 0, time.UTC)
		if _, _, _, err := service.Newest(t.Context(), "global", scopeID(index)); err != nil {
			t.Fatalf("admit scope %d: %v", index, err)
		}
	}

	streamedID := scopeID(1)
	streamedView := "chat:global:" + streamedID
	streamedEntry, ok := service.lifecycle.Lookup(chatScope{scopeType: "global", scopeID: streamedID})
	if !ok {
		t.Fatal("streamed scope was not found before eviction")
	}
	previousOwner := streamedEntry.Owner()
	subscription := hub.Register(streamedView, streamedView, "test-user")
	streamContext, cancelStream := context.WithCancel(t.Context())
	t.Cleanup(cancelStream)
	instant = time.Date(2026, 12, 2, 12, 1, 30, 0, time.UTC)
	if err := service.AcceptStream(streamContext, "global", streamedID); err != nil {
		t.Fatalf("accept stream: %v", err)
	}

	newMessageStream := source.stream(chatKey("global", scopeID(0)))
	instant = time.Date(2026, 12, 2, 12, 20, 0, 0, time.UTC)
	changeSubscription := hub.Register("chat:global:"+scopeID(0), "chat:global:"+scopeID(0), "test-user")
	newMessageStream.updates <- []Document{{
		ID: "new-message", Exists: true, Version: instant,
		Data: map[string]any{"text": "hello", "uid": "user", "createdAt": instant},
	}}
	select {
	case <-changeSubscription.Changed():
	case <-time.After(time.Second):
		t.Fatal("new message delta was not applied")
	}
	if _, _, _, err := service.Newest(t.Context(), "global", scopeID(0)); err != nil {
		t.Fatalf("read scope after new message: %v", err)
	}

	instant = time.Date(2026, 12, 2, 12, 21, 0, 0, time.UTC)
	if _, _, _, err := service.Newest(t.Context(), "global", scopeID(ScopeLimit)); err != nil {
		t.Fatalf("admit scope beyond capacity: %v", err)
	}
	select {
	case <-subscription.Invalidated():
	case <-time.After(time.Second):
		t.Fatal("evicted streamed scope did not receive a view reset")
	}
	select {
	case <-source.stream(chatKey("global", streamedID)).stopped:
	case <-time.After(time.Second):
		t.Fatal("evicted streamed scope did not stop source observation")
	}
	select {
	case <-newMessageStream.stopped:
		t.Fatal("new-message activity failed to protect its scope from LRU eviction")
	default:
	}
	if _, _, _, err := service.Newest(t.Context(), "global", streamedID); err != nil {
		t.Fatalf("read evicted scope after reconnect: %v", err)
	}
	replacement, ok := service.lifecycle.Lookup(chatScope{scopeType: "global", scopeID: streamedID})
	if !ok || replacement.Owner() == previousOwner {
		t.Fatal("reconnected scope did not receive a fresh owner after baseline admission")
	}
}

func TestAcceptedStreamRecencyProtectsScopeFromEviction(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	base, err := basestore.New(db)
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(base)
	if err != nil {
		t.Fatal(err)
	}
	instant := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	service, err := NewService(store, fixedBaselineSource{}, nil, nil, func() time.Time { return instant })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)

	for index := 0; index < ScopeLimit; index++ {
		instant = time.Date(2026, 12, 2, 12, index, 0, 0, time.UTC)
		if _, _, _, err := service.Newest(t.Context(), "global", scopeID(index)); err != nil {
			t.Fatalf("admit scope %d: %v", index, err)
		}
	}
	streamContext, cancelStream := context.WithCancel(t.Context())
	defer cancelStream()
	instant = instant.Add(time.Minute)
	if err := service.AcceptStream(streamContext, "global", scopeID(0)); err != nil {
		t.Fatalf("accept stream: %v", err)
	}

	instant = instant.Add(time.Minute)
	if _, _, _, err := service.Newest(t.Context(), "global", scopeID(ScopeLimit)); err != nil {
		t.Fatalf("admit scope beyond capacity: %v", err)
	}
	if _, ok := service.lifecycle.Lookup(chatScope{scopeType: "global", scopeID: scopeID(0)}); !ok {
		t.Fatal("accepted stream did not update scope recency")
	}
	if _, ok := service.lifecycle.Lookup(chatScope{scopeType: "global", scopeID: scopeID(1)}); ok {
		t.Fatal("least-recent scope was not evicted")
	}
}

func TestFinalStreamDisconnectUpdatesScopeRecency(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	base, err := basestore.New(db)
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(base)
	if err != nil {
		t.Fatal(err)
	}
	instant := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	service, err := NewService(store, fixedBaselineSource{}, nil, nil, func() time.Time { return instant })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	if _, _, _, err := service.Newest(t.Context(), "global", scopeID(0)); err != nil {
		t.Fatalf("admit streamed scope: %v", err)
	}
	streamContext, cancelStream := context.WithCancel(t.Context())
	instant = instant.Add(time.Second)
	if err := service.AcceptStream(streamContext, "global", scopeID(0)); err != nil {
		t.Fatalf("accept stream: %v", err)
	}
	for index := 1; index < ScopeLimit; index++ {
		instant = time.Date(2026, 12, 2, 12, index, 0, 0, time.UTC)
		if _, _, _, err := service.Newest(t.Context(), "global", scopeID(index)); err != nil {
			t.Fatalf("admit scope %d: %v", index, err)
		}
	}

	instant = time.Date(2026, 12, 2, 13, 0, 0, 0, time.UTC)
	cancelStream()
	waitForStreamCleanup(t, service)

	instant = instant.Add(time.Second)
	if _, _, _, err := service.Newest(t.Context(), "global", scopeID(ScopeLimit)); err != nil {
		t.Fatalf("admit scope beyond capacity: %v", err)
	}
	if _, ok := service.lifecycle.Lookup(chatScope{scopeType: "global", scopeID: scopeID(0)}); !ok {
		t.Fatal("final stream disconnect did not update scope recency")
	}
	if _, ok := service.lifecycle.Lookup(chatScope{scopeType: "global", scopeID: scopeID(1)}); ok {
		t.Fatal("least-recent scope was not evicted")
	}
}

func TestStreamLimitRejectsConnection101(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	base, err := basestore.New(db)
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(base)
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewService(store, fixedBaselineSource{}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	if _, _, _, err := service.Newest(t.Context(), "global", "main"); err != nil {
		t.Fatalf("admit chat scope: %v", err)
	}

	cancels := make([]context.CancelFunc, 0, StreamLimit)
	for index := 0; index < StreamLimit; index++ {
		streamContext, cancelStream := context.WithCancel(t.Context())
		cancels = append(cancels, cancelStream)
		if err := service.AcceptStream(streamContext, "global", "main"); err != nil {
			t.Fatalf("accept stream %d: %v", index+1, err)
		}
	}

	if err := service.AcceptStream(t.Context(), "global", "main"); !errors.Is(err, ErrCapacity) {
		t.Fatalf("stream 101 error=%v, want capacity error", err)
	}
	if service.streamCount != StreamLimit {
		t.Fatalf("accepted stream count=%d, want %d", service.streamCount, StreamLimit)
	}
	for _, cancelStream := range cancels {
		cancelStream()
	}
	waitForStreamCleanup(t, service)
}

func TestCloseCleansAcceptedStreamsWithoutRequestCancellation(t *testing.T) {
	service := newLifecycleTestService(t, fixedBaselineSource{})
	if _, _, _, err := service.Newest(t.Context(), "global", "main"); err != nil {
		t.Fatalf("admit chat scope: %v", err)
	}

	streamContext, cancelStream := context.WithCancel(t.Context())
	t.Cleanup(cancelStream)
	for range 2 {
		if err := service.AcceptStream(streamContext, "global", "main"); err != nil {
			t.Fatalf("TestCloseCleansAcceptedStreamsWithoutRequestCancellation() AcceptStream(scopeType=%q, scopeID=%q) error = %v, want nil", "global", "main", err)
		}
	}

	service.Close()
	if err := streamContext.Err(); err != nil {
		t.Fatalf("TestCloseCleansAcceptedStreamsWithoutRequestCancellation() streamContext.Err() = %v, want nil", err)
	}
	waitForStreamCleanup(t, service)
	if service.streamCount != 0 {
		t.Errorf("TestCloseCleansAcceptedStreamsWithoutRequestCancellation() Service.Close() stream count = %d, want 0", service.streamCount)
	}
}

func TestConcurrentStreamAdmissionAndClose(t *testing.T) {
	service := newLifecycleTestService(t, fixedBaselineSource{})
	if _, _, _, err := service.Newest(t.Context(), "global", "main"); err != nil {
		t.Fatalf("admit chat scope: %v", err)
	}

	const admissions = 20
	start := make(chan struct{})
	ready := make(chan struct{}, admissions+1)
	results := make(chan error, admissions)
	var callers sync.WaitGroup
	for range admissions {
		callers.Add(1)
		go func() {
			defer callers.Done()
			ready <- struct{}{}
			<-start
			results <- service.AcceptStream(t.Context(), "global", "main")
		}()
	}
	closeDone := make(chan struct{})
	go func() {
		ready <- struct{}{}
		<-start
		service.Close()
		close(closeDone)
	}()
	for range admissions + 1 {
		<-ready
	}
	close(start)
	callers.Wait()
	<-closeDone
	close(results)
	for err := range results {
		if err != nil && !errors.Is(err, ErrUnavailable) {
			t.Errorf("AcceptStream(scopeType=%q, scopeID=%q) during concurrent Close() error = %v, want nil or ErrUnavailable", "global", "main", err)
		}
	}
	waitForStreamCleanup(t, service)
	if service.streamCount != 0 {
		t.Errorf("Service.Close() after concurrent AcceptStream(scopeType=%q, scopeID=%q) stream count = %d, want 0", "global", "main", service.streamCount)
	}
}

func TestMultipleStreamsForOwnerAreReleasedByCancellation(t *testing.T) {
	service := newLifecycleTestService(t, fixedBaselineSource{})
	if _, _, _, err := service.Newest(t.Context(), "global", "main"); err != nil {
		t.Fatalf("admit chat scope: %v", err)
	}

	cancels := make([]context.CancelFunc, 0, 2)
	for range 2 {
		streamContext, cancelStream := context.WithCancel(t.Context())
		cancels = append(cancels, cancelStream)
		if err := service.AcceptStream(streamContext, "global", "main"); err != nil {
			t.Fatalf("TestMultipleStreamsForOwnerAreReleasedByCancellation() AcceptStream(scopeType=%q, scopeID=%q) error = %v, want nil", "global", "main", err)
		}
	}
	for _, cancelStream := range cancels {
		cancelStream()
	}
	waitForStreamCleanup(t, service)
	if service.streamCount != 0 {
		t.Errorf("TestMultipleStreamsForOwnerAreReleasedByCancellation(cancelled admissions=%d) stream count = %d, want 0", len(cancels), service.streamCount)
	}
}

func newLifecycleTestService(t *testing.T, source Source) *Service {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("newLifecycleTestService() sql.Open(:memory:) error = %v, want nil", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("newLifecycleTestService() db.Close() error = %v, want nil", err)
		}
	})
	base, err := basestore.New(db)
	if err != nil {
		t.Fatalf("newLifecycleTestService() basestore.New(db) error = %v, want nil", err)
	}
	store, err := NewStore(base)
	if err != nil {
		t.Fatalf("newLifecycleTestService() NewStore(base) error = %v, want nil", err)
	}
	service, err := NewService(store, source, nil, nil, nil)
	if err != nil {
		t.Fatalf("newLifecycleTestService(source=%T) NewService() error = %v, want nil", source, err)
	}
	t.Cleanup(service.Close)
	return service
}

func waitForStreamCleanup(t *testing.T, service *Service) {
	t.Helper()
	timeout := time.NewTimer(time.Second)
	defer timeout.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		service.mu.Lock()
		activeStreams := service.streamCount
		service.mu.Unlock()
		if activeStreams == 0 {
			service.streamCleanup.Wait()
			return
		}
		select {
		case <-ticker.C:
		case <-timeout.C:
			t.Fatalf("waitForStreamCleanup(stream_count=%d) timed out, want 0", activeStreams)
		}
	}
}

func scopeID(index int) string {
	return fmt.Sprintf("scope-%d", index)
}

type controlledChatSource struct {
	mu      sync.Mutex
	streams map[string]*controlledChatStream
}

func newControlledChatSource() *controlledChatSource {
	return &controlledChatSource{streams: make(map[string]*controlledChatStream)}
}

func (source *controlledChatSource) Watch(ctx context.Context, scopeType, scopeID string) (Stream, error) {
	stream := &controlledChatStream{ctx: ctx, updates: make(chan []Document, 1), stopped: make(chan struct{})}
	source.mu.Lock()
	source.streams[chatKey(scopeType, scopeID)] = stream
	source.mu.Unlock()
	return stream, nil
}

func (source *controlledChatSource) stream(key string) *controlledChatStream {
	source.mu.Lock()
	defer source.mu.Unlock()
	return source.streams[key]
}

type controlledChatStream struct {
	ctx     context.Context
	updates chan []Document
	stopped chan struct{}
	once    sync.Once
	sent    bool
}

func (stream *controlledChatStream) Next() ([]Document, error) {
	if !stream.sent {
		stream.sent = true
		return []Document{}, nil
	}
	select {
	case documents := <-stream.updates:
		return documents, nil
	case <-stream.ctx.Done():
		return nil, stream.ctx.Err()
	}
}

func (stream *controlledChatStream) Stop() {
	stream.once.Do(func() { close(stream.stopped) })
}

type fixedBaselineSource struct{}

func (fixedBaselineSource) Watch(ctx context.Context, _, _ string) (Stream, error) {
	return &fixedBaselineStream{ctx: ctx}, nil
}

type fixedBaselineStream struct {
	ctx  context.Context
	sent bool
}

func (stream *fixedBaselineStream) Next() ([]Document, error) {
	if !stream.sent {
		stream.sent = true
		return []Document{}, nil
	}
	<-stream.ctx.Done()
	return nil, stream.ctx.Err()
}

func (*fixedBaselineStream) Stop() {}
