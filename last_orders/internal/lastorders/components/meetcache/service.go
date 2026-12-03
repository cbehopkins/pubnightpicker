package meetcache

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"last_orders/internal/lastorders/components/projectionlifecycle"
	"last_orders/internal/lastorders/components/sse"
)

type Service struct {
	store     *Store
	lifecycle *projectionlifecycle.Lifecycle[string, meetLifecycleDocument]
}

func NewService(store *Store, source Source, logger *slog.Logger, now func() time.Time) (*Service, error) {
	return NewServiceWithHub(store, source, nil, logger, now)
}

func NewServiceWithHub(store *Store, source Source, hub *sse.Hub, logger *slog.Logger, now func() time.Time) (*Service, error) {
	return NewServiceWithHubs(store, source, logger, now, hub)
}

func NewServiceWithHubs(store *Store, source Source, logger *slog.Logger, now func() time.Time, hubs ...*sse.Hub) (*Service, error) {
	if store == nil {
		return nil, fmt.Errorf("meet projection store is required")
	}
	if source == nil {
		return nil, fmt.Errorf("meet source is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	if now == nil {
		now = time.Now
	}
	diagnostics := os.Getenv("LAST_ORDERS_MEET_PROJECTION_DIAGNOSTICS") == "true"
	var hub, attendanceHub, chatHub *sse.Hub
	if len(hubs) > 0 {
		hub = hubs[0]
	}
	if len(hubs) > 1 {
		attendanceHub = hubs[1]
	}
	if len(hubs) > 2 {
		chatHub = hubs[2]
	}
	lifecycle, err := projectionlifecycle.New(projectionlifecycle.Config[string, meetLifecycleDocument]{
		Source: meetLifecycleSource{source: source},
		Admit: func(ctx context.Context, meetID, owner string, validUntil time.Time) error {
			if err := store.Admit(ctx, meetID, owner, validUntil); err != nil {
				logger.Warn("Meet projection admission failed", "meet_id", maskedMeetID(meetID), "error_type", fmt.Sprintf("%T", err))
				if diagnostics {
					logger.Info("Meet projection admission failure detail", "meet_id", maskedMeetID(meetID), "err", err)
				}
				return err
			}
			if diagnostics {
				logger.Info("Meet projection admitted", "meet_id", maskedMeetID(meetID), "valid_until", validUntil)
			}
			return nil
		},
		Apply: func(ctx context.Context, meetID, owner string, change meetLifecycleDocument) error {
			document := change.document
			projection, err := ProjectionFromDocument(document)
			if err != nil {
				return err
			}
			snapshot, err := store.Apply(ctx, meetID, owner, projection, document.Version)
			if errors.Is(err, ErrStale) {
				return nil
			}
			if err == nil && snapshot.Sequence > 0 {
				sequence := int64(1)
				if change.baseline {
					sequence = snapshot.Sequence
				}
				publishMeetChanged(meetID, sequence, hub, attendanceHub)
			}
			return err
		},
		Absent: func(change meetLifecycleDocument) bool {
			return !change.document.Exists
		},
		OnAbsent: func(meetID string) {
			if diagnostics {
				logger.Info("Meet projection retired after source deletion", "meet_id", maskedMeetID(meetID))
			}
			if chatHub != nil {
				chatHub.ResetView("chat:meet:" + meetID)
			}
		},
		Delete: func(ctx context.Context, meetID, owner string) error {
			return store.DeleteIfOwner(ctx, meetID, owner)
		},
		Expired: func(ctx context.Context, now time.Time) ([]projectionlifecycle.ExpiredEntry[string], error) {
			entries, err := store.Expired(ctx, now)
			if err != nil {
				return nil, err
			}
			expired := make([]projectionlifecycle.ExpiredEntry[string], 0, len(entries))
			for _, entry := range entries {
				expired = append(expired, projectionlifecycle.ExpiredEntry[string]{Key: entry.ID, Owner: entry.Owner})
				if diagnostics {
					logger.Info("Meet projection evicted", "meet_id", maskedMeetID(entry.ID))
				}
			}
			return expired, nil
		},
		Reset: func(meetID string) {
			if hub != nil {
				hub.ResetView("voting:" + meetID)
			}
			if attendanceHub != nil {
				attendanceHub.ResetView("attendance:" + meetID)
			}
		},
		WatchOpened: func(meetID string) {
			if diagnostics {
				logger.Info("Meet projection watch opened", "meet_id", maskedMeetID(meetID))
			}
		},
		Baseline: func(meetID string) {
			if diagnostics {
				logger.Info("Meet projection baseline committed", "meet_id", maskedMeetID(meetID))
			}
		},
		Failure: func(meetID string, err error) {
			logger.Warn("Meet projection source unavailable", "meet_id", maskedMeetID(meetID), "error_type", fmt.Sprintf("%T", err))
			if diagnostics {
				logger.Info("Meet projection baseline attempt failed", "meet_id", maskedMeetID(meetID), "err", err)
			}
		},
		Now: now,
	})
	if err != nil {
		return nil, err
	}
	return &Service{store: store, lifecycle: lifecycle}, nil
}

func (s *Service) Get(ctx context.Context, meetID string) (Snapshot, error) {
	if meetID == "" {
		return Snapshot{}, ErrNotFound
	}
	entry, err := s.lifecycle.Acquire(ctx, meetID)
	if err != nil {
		return Snapshot{}, meetLifecycleError(err)
	}
	var snapshot Snapshot
	err = entry.WithReady(ctx, func(owner string) error {
		var readErr error
		snapshot, readErr = s.store.Get(ctx, meetID, owner)
		return readErr
	})
	if err != nil {
		return Snapshot{}, meetLifecycleError(err)
	}
	return snapshot, nil
}

func (s *Service) EvictExpired(ctx context.Context, now time.Time) error {
	return s.lifecycle.Sweep(ctx, now)
}

func (s *Service) Close() {
	s.lifecycle.Close()
}

type meetLifecycleDocument struct {
	document Document
	baseline bool
}

type meetLifecycleSource struct {
	source Source
}

func (source meetLifecycleSource) Watch(ctx context.Context, meetID string) (projectionlifecycle.Stream[meetLifecycleDocument], error) {
	stream, err := source.source.Watch(ctx, meetID)
	if err != nil || stream == nil {
		return nil, err
	}
	return &meetLifecycleStream{stream: stream, baseline: true}, nil
}

type meetLifecycleStream struct {
	stream   Stream
	baseline bool
}

func (stream *meetLifecycleStream) Next() (meetLifecycleDocument, error) {
	document, err := stream.stream.Next()
	if err != nil {
		return meetLifecycleDocument{}, err
	}
	change := meetLifecycleDocument{document: document, baseline: stream.baseline}
	stream.baseline = false
	return change, nil
}

func (stream *meetLifecycleStream) Stop() {
	stream.stream.Stop()
}

func meetLifecycleError(err error) error {
	if errors.Is(err, projectionlifecycle.ErrAbsent) {
		return ErrNotFound
	}
	if errors.Is(err, projectionlifecycle.ErrUnavailable) {
		return ErrUnavailable
	}
	return err
}

func publishMeetChanged(meetID string, sequence int64, hub, attendanceHub *sse.Hub) {
	if hub != nil {
		hub.PublishChanged("voting:"+meetID, sequence)
	}
	if attendanceHub != nil {
		attendanceHub.PublishChanged("attendance:"+meetID, sequence)
	}
}

func maskedMeetID(meetID string) string {
	digest := sha256.Sum256([]byte(meetID))
	return fmt.Sprintf("%x", digest[:4])
}
