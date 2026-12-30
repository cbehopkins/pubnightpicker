package chatcache

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"last_orders/internal/lastorders/components/projectionlifecycle"
	"last_orders/internal/lastorders/components/sse"
)

type chatScope struct {
	scopeType string
	scopeID   string
}

func (scope chatScope) viewKey() string {
	return "chat:" + scope.scopeType + ":" + scope.scopeID
}

type chatLifecycleChange struct {
	documents  []Document
	baseline   bool
	newMessage bool
}

type Service struct {
	store                  *Store
	logger                 *slog.Logger
	now                    func() time.Time
	hub                    *sse.Hub
	lifecycle              *projectionlifecycle.Lifecycle[chatScope, chatLifecycleChange]
	mu                     sync.Mutex
	streamDone             chan struct{}
	closeDone              chan struct{}
	streamCleanup          sync.WaitGroup
	streamCount            int
	streamCounts           map[string]int
	closed                 bool
	capacityMu             sync.Mutex
	capacityApproachLogged map[string]bool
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
	service := &Service{
		store: store, logger: logger, now: now, hub: hub,
		streamDone: make(chan struct{}), closeDone: make(chan struct{}),
		streamCounts: make(map[string]int), capacityApproachLogged: make(map[string]bool),
	}
	lifecycle, err := projectionlifecycle.New(projectionlifecycle.Config[chatScope, chatLifecycleChange]{
		Capacity:       ScopeLimit,
		CapacityPolicy: projectionlifecycle.LeastRecentlyActive[chatScope],
		CapacityEvicted: func(limit, currentCount int) {
			logger.Info("chat projection capacity eviction", "limit", limit, "current_count", currentCount)
		},
		Source: chatLifecycleSource{source: source},
		Admit: func(ctx context.Context, scope chatScope, owner string, validUntil time.Time) error {
			if err := store.Admit(ctx, scope.scopeType, scope.scopeID, owner, validUntil); err != nil {
				logger.Warn("chat projection admission failed", "scope_type", scope.scopeType, "error_type", fmt.Sprintf("%T", err))
				return err
			}
			return nil
		},
		Apply: func(ctx context.Context, scope chatScope, owner string, change chatLifecycleChange) error {
			messages := projectionFromDocuments(change.documents)
			snapshot, err := store.Apply(ctx, scope.scopeType, scope.scopeID, owner, messages)
			if err != nil {
				return err
			}
			if hub != nil {
				if change.baseline {
					if snapshot.Sequence > 0 {
						hub.PublishChanged(chatKey("view", ""), snapshot.Sequence)
						hub.PublishChanged(scope.viewKey(), snapshot.Sequence)
					}
				} else {
					hub.PublishChanged(scope.viewKey(), snapshot.Sequence)
				}
			}
			return nil
		},
		Recent: func(change chatLifecycleChange) bool { return change.newMessage },
		Delete: func(ctx context.Context, scope chatScope, owner string) error {
			return store.DeleteIfOwner(ctx, scope.scopeType, scope.scopeID, owner)
		},
		Expired: func(ctx context.Context, now time.Time) ([]projectionlifecycle.ExpiredEntry[chatScope], error) {
			entries, err := store.Expired(ctx, now)
			if err != nil {
				return nil, err
			}
			expired := make([]projectionlifecycle.ExpiredEntry[chatScope], 0, len(entries))
			for _, entry := range entries {
				expired = append(expired, projectionlifecycle.ExpiredEntry[chatScope]{
					Key: chatScope{scopeType: entry.ScopeType, scopeID: entry.ScopeID}, Owner: entry.Owner,
				})
			}
			return expired, nil
		},
		Reset: func(scope chatScope) {
			if hub != nil {
				hub.ResetView(scope.viewKey())
			}
		},
		Failure: func(scope chatScope, err error) {
			logger.Warn("chat projection source unavailable", "scope_type", scope.scopeType, "error_type", fmt.Sprintf("%T", err))
		},
		Now: now,
	})
	if err != nil {
		return nil, err
	}
	service.lifecycle = lifecycle
	return service, nil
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
	entry, err := s.lifecycle.Acquire(ctx, chatScope{scopeType: scopeType, scopeID: scopeID})
	if err != nil {
		return nil, "", 0, chatLifecycleError(err)
	}
	s.logCapacityApproach("scope", ScopeLimit, s.lifecycle.Len())
	var snapshot Snapshot
	err = entry.WithReady(ctx, func(owner string) error {
		var readErr error
		snapshot, readErr = s.store.Get(ctx, scopeType, scopeID, owner)
		return readErr
	})
	if err != nil {
		return nil, "", 0, chatLifecycleError(err)
	}
	return snapshot.Messages, snapshot.Generation, snapshot.Sequence, nil
}

func chatKey(scopeType, scopeID string) string { return scopeType + "\x00" + scopeID }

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

func (s *Service) AcceptStream(ctx context.Context, scopeType, scopeID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	scope := chatScope{scopeType: scopeType, scopeID: scopeID}
	entry, ok := s.lifecycle.Lookup(scope)
	if !ok {
		return ErrUnavailable
	}
	if err := entry.WithReady(ctx, func(string) error { return nil }); err != nil {
		return chatLifecycleError(err)
	}
	owner := entry.Owner()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrUnavailable
	}
	if s.streamCount >= StreamLimit {
		count := s.streamCount
		s.mu.Unlock()
		s.logger.Warn("chat stream capacity rejected", "limit", StreamLimit, "current_count", count)
		return ErrCapacity
	}
	s.streamCount++
	s.streamCounts[owner]++
	count := s.streamCount
	s.streamCleanup.Add(1)
	s.mu.Unlock()
	if !entry.Touch() {
		s.releaseStream(scope, owner)
		s.streamCleanup.Done()
		return ErrUnavailable
	}
	s.logCapacityApproach("stream", StreamLimit, count)
	go func() {
		defer s.streamCleanup.Done()
		select {
		case <-ctx.Done():
		case <-s.streamDone:
		}
		s.releaseStream(scope, owner)
	}()
	return nil
}

func (s *Service) logCapacityApproach(resource string, limit, count int) {
	if s == nil || s.logger == nil || count < (limit*80/100) {
		return
	}
	s.capacityMu.Lock()
	defer s.capacityMu.Unlock()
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

func (s *Service) releaseStream(scope chatScope, owner string) {
	s.mu.Lock()
	count := s.streamCounts[owner]
	if count == 0 {
		s.mu.Unlock()
		return
	}
	if s.streamCount > 0 {
		s.streamCount--
	}
	last := count == 1
	if last {
		delete(s.streamCounts, owner)
	} else {
		s.streamCounts[owner] = count - 1
	}
	touch := last && !s.closed
	s.mu.Unlock()
	if touch {
		entry, ok := s.lifecycle.Lookup(scope)
		if ok && entry.Owner() == owner {
			entry.Touch()
		}
	}
}

func (s *Service) EvictExpired(ctx context.Context, now time.Time) error {
	return s.lifecycle.Sweep(ctx, now)
}

func (s *Service) Close() {
	s.mu.Lock()
	if s.closed {
		closeDone := s.closeDone
		s.mu.Unlock()
		<-closeDone
		return
	}
	s.closed = true
	close(s.streamDone)
	s.mu.Unlock()
	s.streamCleanup.Wait()
	s.lifecycle.Close()
	close(s.closeDone)
}

type chatLifecycleSource struct{ source Source }

func (source chatLifecycleSource) Watch(ctx context.Context, scope chatScope) (projectionlifecycle.Stream[chatLifecycleChange], error) {
	stream, err := source.source.Watch(ctx, scope.scopeType, scope.scopeID)
	if err != nil || stream == nil {
		return nil, err
	}
	return &chatLifecycleStream{stream: stream, baseline: true}, nil
}

type chatLifecycleStream struct {
	stream   Stream
	baseline bool
	previous map[string]struct{}
}

func (stream *chatLifecycleStream) Next() (chatLifecycleChange, error) {
	documents, err := stream.stream.Next()
	if err != nil {
		return chatLifecycleChange{}, err
	}
	messages := projectionFromDocuments(documents)
	change := chatLifecycleChange{documents: documents, baseline: stream.baseline}
	current := make(map[string]struct{}, len(messages))
	for _, message := range messages {
		current[message.ID] = struct{}{}
		if !stream.baseline {
			if _, existed := stream.previous[message.ID]; !existed {
				change.newMessage = true
			}
		}
	}
	stream.previous = current
	stream.baseline = false
	return change, nil
}

func (stream *chatLifecycleStream) Stop() { stream.stream.Stop() }

func chatLifecycleError(err error) error {
	if errors.Is(err, projectionlifecycle.ErrUnavailable) || errors.Is(err, projectionlifecycle.ErrAbsent) || errors.Is(err, ErrRetired) {
		return ErrUnavailable
	}
	return err
}
