package votecache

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
	lifecycle *projectionlifecycle.Lifecycle[string, Document]
}

func NewService(store *Store, source Source, logger *slog.Logger, now func() time.Time) (*Service, error) {
	return NewServiceWithHub(store, source, nil, logger, now)
}

func NewServiceWithHub(store *Store, source Source, hub *sse.Hub, logger *slog.Logger, now func() time.Time) (*Service, error) {
	if store == nil {
		return nil, fmt.Errorf("voting projection store is required")
	}
	if source == nil {
		return nil, fmt.Errorf("vote source is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	if now == nil {
		now = time.Now
	}
	diagnostics := os.Getenv("LAST_ORDERS_VOTING_PROJECTION_DIAGNOSTICS") == "true"
	lifecycle, err := projectionlifecycle.New(projectionlifecycle.Config[string, Document]{
		Source: votingLifecycleSource{source: source},
		Admit: func(ctx context.Context, meetID, owner string, validUntil time.Time) error {
			if err := store.Admit(ctx, meetID, owner, validUntil); err != nil {
				logger.Warn("voting projection admission failed", "meet_id", maskedMeetID(meetID), "error_type", fmt.Sprintf("%T", err))
				if diagnostics {
					logger.Info("voting projection admission failure detail", "meet_id", maskedMeetID(meetID), "err", err)
				}
				return err
			}
			if diagnostics {
				logger.Info("voting projection admitted", "meet_id", maskedMeetID(meetID), "valid_until", validUntil)
			}
			return nil
		},
		Apply: func(ctx context.Context, meetID, owner string, document Document) error {
			projection, err := ProjectionFromDocument(document)
			if err != nil {
				return err
			}
			snapshot, err := store.Apply(ctx, meetID, owner, projection, document.Version)
			if err == nil && hub != nil && snapshot.Sequence > 0 {
				hub.PublishChanged("voting:"+meetID, snapshot.Sequence)
			}
			return err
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
			}
			return expired, nil
		},
		Reset: func(meetID string) {
			if hub != nil {
				hub.ResetView("voting:" + meetID)
			}
		},
		WatchOpened: func(meetID string) {
			if diagnostics {
				logger.Info("voting projection watch opened", "meet_id", maskedMeetID(meetID))
			}
		},
		Baseline: func(meetID string) {
			if diagnostics {
				logger.Info("voting projection baseline committed", "meet_id", maskedMeetID(meetID))
			}
		},
		Failure: func(meetID string, err error) {
			logger.Warn("voting projection source unavailable", "meet_id", maskedMeetID(meetID), "error_type", fmt.Sprintf("%T", err))
			if diagnostics {
				logger.Info("voting projection baseline attempt failed", "meet_id", maskedMeetID(meetID), "err", err)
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
		if errors.Is(err, projectionlifecycle.ErrUnavailable) {
			return Snapshot{}, ErrUnavailable
		}
		return Snapshot{}, err
	}
	var snapshot Snapshot
	err = entry.WithReady(ctx, func(owner string) error {
		var readErr error
		snapshot, readErr = s.store.Get(ctx, meetID, owner)
		return readErr
	})
	if errors.Is(err, projectionlifecycle.ErrUnavailable) {
		return Snapshot{}, ErrUnavailable
	}
	if err != nil {
		return Snapshot{}, err
	}
	return snapshot, nil
}

func (s *Service) EvictExpired(ctx context.Context, now time.Time) error {
	return s.lifecycle.Sweep(ctx, now)
}

func (s *Service) Close() {
	s.lifecycle.Close()
}

type votingLifecycleSource struct {
	source Source
}

func (source votingLifecycleSource) Watch(ctx context.Context, meetID string) (projectionlifecycle.Stream[Document], error) {
	return source.source.Watch(ctx, meetID)
}

func maskedMeetID(meetID string) string {
	digest := sha256.Sum256([]byte(meetID))
	return fmt.Sprintf("%x", digest[:4])
}
