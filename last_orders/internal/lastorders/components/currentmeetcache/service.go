package currentmeetcache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"last_orders/internal/lastorders/components/meetcache"
	"last_orders/internal/lastorders/components/projectionlifecycle"
	"last_orders/internal/lastorders/components/sse"
	"last_orders/internal/lastorders/components/venuecache"
)

const (
	entryLifetime = 6 * time.Hour
	initialWait   = 5 * time.Second
)

type Service struct {
	store           *Store
	source          Source
	venues          *venuecache.Store
	venueResolver   VenueResolver
	hub             *sse.Hub
	logger          *slog.Logger
	now             func() time.Time
	location        *time.Location
	diagnostics     bool
	openDiagnostics bool
	lifecycle       *projectionlifecycle.Lifecycle[projectionKey, QuerySnapshot]
	retirementMu    sync.Mutex
	mu              sync.Mutex
	states          map[projectionKey]*projectionState
	venueAvailable  bool
	venueChanged    chan struct{}
}

type VenueResolver interface {
	GetForMeet(context.Context, string) (venuecache.VenueProjection, bool, error)
}

type projectionState struct {
	owner      string
	validUntil time.Time
	ready      bool
	venueIDs   map[string]struct{}
	lastDigest string
}

func NewService(store *Store, source Source, venues *venuecache.Store, hub *sse.Hub, logger *slog.Logger, now func() time.Time) (*Service, error) {
	return NewServiceWithVenueResolver(store, source, venues, venues, hub, logger, now)
}

func NewServiceWithVenueResolver(store *Store, source Source, venues *venuecache.Store, resolver VenueResolver, hub *sse.Hub, logger *slog.Logger, now func() time.Time) (*Service, error) {
	if store == nil || source == nil || venues == nil || resolver == nil || hub == nil {
		return nil, fmt.Errorf("group Meet store, source, Venue store, Venue resolver, and stream hub are required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	if now == nil {
		now = time.Now
	}
	location, err := time.LoadLocation("Europe/London")
	if err != nil {
		return nil, fmt.Errorf("load London time zone: %w", err)
	}
	service := &Service{
		store: store, source: source, venues: venues, hub: hub, logger: logger, now: now,
		venueResolver: resolver,
		location:      location, diagnostics: os.Getenv("LAST_ORDERS_CURRENT_MEET_DIAGNOSTICS") == "true",
		openDiagnostics: os.Getenv("LAST_ORDERS_OPEN_MEET_DIAGNOSTICS") == "true",
		states:          make(map[projectionKey]*projectionState), venueAvailable: true, venueChanged: make(chan struct{}),
	}
	lifecycle, err := projectionlifecycle.New(projectionlifecycle.Config[projectionKey, QuerySnapshot]{
		Source: projectionSource{source: source},
		Admit: func(ctx context.Context, key projectionKey, owner string, validUntil time.Time) error {
			if err := store.Admit(ctx, key.kind, key.groupID, key.date, owner, validUntil); err != nil {
				return err
			}
			service.mu.Lock()
			service.states[key] = &projectionState{owner: owner, validUntil: validUntil, venueIDs: make(map[string]struct{})}
			service.mu.Unlock()
			return nil
		},
		Apply: service.apply,
		Delete: func(ctx context.Context, key projectionKey, owner string) error {
			if err := store.DeleteIfOwner(ctx, key.expiredEntry(owner)); err != nil {
				return err
			}
			service.mu.Lock()
			if state := service.states[key]; state != nil && state.owner == owner {
				delete(service.states, key)
			}
			service.mu.Unlock()
			return nil
		},
		Expired: func(ctx context.Context, now time.Time) ([]projectionlifecycle.ExpiredEntry[projectionKey], error) {
			expired, err := store.Expired(ctx, now)
			if err != nil {
				return nil, err
			}
			result := make([]projectionlifecycle.ExpiredEntry[projectionKey], 0, len(expired))
			for _, item := range expired {
				result = append(result, projectionlifecycle.ExpiredEntry[projectionKey]{Key: projectionKey{kind: item.Kind, groupID: item.GroupID, date: item.Date}, Owner: item.Owner})
			}
			return result, nil
		},
		Reset: func(key projectionKey) {
			hub.ResetView(key.viewKey())
		},
		WatchOpened: func(key projectionKey) {
			if service.diagnosticsEnabled(key.kind) {
				logger.Info(viewLabel(key.kind)+" query watch opened", "group_id", maskID(key.groupID), "date", key.date)
			}
		},
		Baseline: func(key projectionKey) {
			service.mu.Lock()
			if state := service.states[key]; state != nil {
				state.ready = true
			}
			service.mu.Unlock()
		},
		Failure: func(key projectionKey, err error) {
			service.mu.Lock()
			if state := service.states[key]; state != nil {
				state.ready = false
			}
			service.mu.Unlock()
			logger.Warn(viewLabel(key.kind)+" projection unavailable", "group_id", maskID(key.groupID), "date", key.date, "error_type", fmt.Sprintf("%T", err))
			if service.diagnosticsEnabled(key.kind) {
				logger.Info(viewLabel(key.kind)+" baseline attempt failed", "group_id", maskID(key.groupID), "date", key.date, "err", err)
			}
		},
		Now: now,
	})
	if err != nil {
		return nil, err
	}
	service.lifecycle = lifecycle
	return service, nil
}

func (s *Service) CurrentDate() string {
	return s.now().In(s.location).Format(time.DateOnly)
}

func (s *Service) Get(ctx context.Context, groupID string) (Snapshot, error) {
	if groupID == "" {
		return Snapshot{}, ErrUnavailable
	}
	date := s.CurrentDate()
	if err := s.RetireBefore(ctx, date); err != nil {
		return Snapshot{}, fmt.Errorf("retire prior current-Meets date: %w", err)
	}
	return s.get(ctx, CurrentView, groupID, date)
}

func (s *Service) GetOpen(ctx context.Context, groupID string) (Snapshot, error) {
	if groupID == "" {
		return Snapshot{}, ErrUnavailable
	}
	return s.get(ctx, OpenView, groupID, "")
}

func (s *Service) snapshot(ctx context.Context, kind ViewKind, groupID, date, owner string) (Snapshot, error) {
	confirmedMissing := make(map[string]struct{})
	for {
		snapshot, err := s.store.snapshot(ctx, kind, groupID, date, owner, s.venues, confirmedMissing)
		if err == nil {
			return snapshot, nil
		}
		cacheMiss, isCacheMiss := err.(missingVenueCacheEntry)
		if !isCacheMiss {
			return Snapshot{}, err
		}
		venue, missing, err := s.venueResolver.GetForMeet(ctx, cacheMiss.venueID)
		if err != nil {
			return Snapshot{}, fmt.Errorf("resolve selected Venue %q: %w", cacheMiss.venueID, err)
		}
		if missing {
			confirmedMissing[cacheMiss.venueID] = struct{}{}
			continue
		}
		if _, err := s.venues.PutIfAbsent(ctx, venue); err != nil {
			return Snapshot{}, fmt.Errorf("persist resolved Venue %q: %w", cacheMiss.venueID, err)
		}
	}
}

func (s *Service) get(ctx context.Context, kind ViewKind, groupID, date string) (Snapshot, error) {
	key := projectionKey{kind: kind, groupID: groupID, date: date}
	entry, err := s.lifecycle.Acquire(ctx, key)
	if err != nil {
		return Snapshot{}, err
	}
	timer := time.NewTimer(initialWait)
	defer timer.Stop()
	for {
		s.mu.Lock()
		state := s.states[key]
		venueBlocked := !s.venueAvailable && state != nil && len(state.venueIDs) > 0
		changed := s.venueChanged
		s.mu.Unlock()
		if venueBlocked {
			select {
			case <-ctx.Done():
				return Snapshot{}, ctx.Err()
			case <-timer.C:
				return Snapshot{}, ErrUnavailable
			case <-changed:
			}
			continue
		}
		var result Snapshot
		venueBlockedAfterRead := false
		err := entry.WithReady(ctx, func(owner string) error {
			snapshot, err := s.snapshot(ctx, kind, groupID, date, owner)
			if err != nil {
				return err
			}
			if kind == CurrentView && date != s.CurrentDate() {
				return ErrRetired
			}
			s.mu.Lock()
			state := s.states[key]
			venueBlockedAfterRead = !s.venueAvailable && state != nil && len(state.venueIDs) > 0
			if !venueBlockedAfterRead {
				result = snapshot
				if state != nil && state.owner == owner {
					state.lastDigest = digest(snapshot)
				}
			}
			s.mu.Unlock()
			return nil
		})
		if err != nil {
			if kind == CurrentView && date != s.CurrentDate() {
				_ = s.RetireBefore(ctx, s.CurrentDate())
				return Snapshot{}, ErrRetired
			}
			if errors.Is(err, projectionlifecycle.ErrUnavailable) {
				return Snapshot{}, ErrUnavailable
			}
			return Snapshot{}, err
		}
		if venueBlockedAfterRead {
			continue
		}
		return result, nil
	}
}

func (s *Service) Renew(ctx context.Context, groupID, date string) error {
	return s.renew(ctx, CurrentView, groupID, date)
}

func (s *Service) RenewOpen(ctx context.Context, groupID string) error {
	return s.renew(ctx, OpenView, groupID, "")
}

func (s *Service) renew(ctx context.Context, kind ViewKind, groupID, date string) error {
	if kind == CurrentView && date != s.CurrentDate() {
		return ErrRetired
	}
	key := projectionKey{kind: kind, groupID: groupID, date: date}
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.states[key]
	if state == nil || !state.ready || !s.now().Before(state.validUntil) {
		return ErrRetired
	}
	return nil
}

func (s *Service) NotifyVenueChanges(ctx context.Context, venueIDs []string) {
	changedIDs := make(map[string]struct{}, len(venueIDs))
	for _, venueID := range venueIDs {
		changedIDs[venueID] = struct{}{}
	}
	s.mu.Lock()
	if !s.venueAvailable {
		s.mu.Unlock()
		return
	}
	keys := make([]projectionKey, 0)
	for key, state := range s.states {
		if s.now().Before(state.validUntil) && referencesAny(state.venueIDs, changedIDs) {
			keys = append(keys, key)
		}
	}
	s.mu.Unlock()
	for _, key := range keys {
		entry, err := s.lifecycle.Acquire(ctx, key)
		if err != nil {
			continue
		}
		var snapshot Snapshot
		err = entry.WithReady(ctx, func(owner string) error {
			var readErr error
			snapshot, readErr = s.snapshot(ctx, key.kind, key.groupID, key.date, owner)
			return readErr
		})
		if err != nil {
			continue
		}
		newDigest := digest(snapshot)
		s.mu.Lock()
		state := s.states[key]
		if state == nil || state.owner != entry.Owner() || (!s.venueAvailable && len(state.venueIDs) > 0) {
			s.mu.Unlock()
			continue
		}
		oldDigest := state.lastDigest
		state.lastDigest = newDigest
		s.mu.Unlock()
		if oldDigest == "" || oldDigest != newDigest {
			s.hub.PublishChanged(key.viewKey(), snapshot.Sequence)
		}
	}
}

func (s *Service) VenueSourceUnavailable(err error) {
	s.mu.Lock()
	if !s.venueAvailable {
		s.mu.Unlock()
		return
	}
	s.venueAvailable = false
	close(s.venueChanged)
	s.venueChanged = make(chan struct{})
	keys := make([]projectionKey, 0, len(s.states))
	for key, state := range s.states {
		if len(state.venueIDs) > 0 {
			keys = append(keys, key)
		}
	}
	s.mu.Unlock()
	for _, key := range keys {
		s.hub.ResetView(key.viewKey())
	}
	s.logger.Warn("current-Meets Venue source unavailable", "error_type", fmt.Sprintf("%T", err))
}

func (s *Service) VenueSourceRecovered() {
	s.mu.Lock()
	if s.venueAvailable {
		s.mu.Unlock()
		return
	}
	s.venueAvailable = true
	close(s.venueChanged)
	s.venueChanged = make(chan struct{})
	s.mu.Unlock()
}

func (s *Service) EvictExpired(ctx context.Context, now time.Time) error {
	return s.lifecycle.Sweep(ctx, now)
}

func (s *Service) RetireBefore(ctx context.Context, date string) error {
	s.retirementMu.Lock()
	defer s.retirementMu.Unlock()
	s.mu.Lock()
	var retired []projectionKey
	for key := range s.states {
		if key.kind != CurrentView || key.date >= date {
			continue
		}
		retired = append(retired, key)
	}
	s.mu.Unlock()
	for _, key := range retired {
		if s.diagnosticsEnabled(key.kind) {
			s.logger.Info("current-Meets projection retired at London midnight", "group_id", maskID(key.groupID), "date", key.date)
		}
		if err := s.lifecycle.Retire(ctx, key); err != nil {
			return fmt.Errorf("retire current-Meets projection for Group %q: %w", maskID(key.groupID), err)
		}
	}
	return nil
}

func (s *Service) Close() {
	s.lifecycle.Close()
	s.mu.Lock()
	s.states = make(map[projectionKey]*projectionState)
	close(s.venueChanged)
	s.venueChanged = make(chan struct{})
	s.mu.Unlock()
}

func (s *Service) apply(ctx context.Context, key projectionKey, owner string, snapshot QuerySnapshot) error {
	if key.kind == CurrentView && key.date != s.CurrentDate() {
		return ErrRetired
	}
	projections, err := validateSnapshot(key.groupID, ViewQuery{Kind: key.kind, Date: key.date}, snapshot)
	if err != nil {
		return err
	}
	sequence, changed, err := s.store.Apply(ctx, key.kind, key.groupID, key.date, owner, projections, snapshot.ReadTime)
	if err != nil {
		return err
	}
	s.mu.Lock()
	state := s.states[key]
	if state == nil || state.owner != owner {
		s.mu.Unlock()
		return ErrRetired
	}
	state.venueIDs = selectedVenueIDs(projections)
	s.mu.Unlock()
	if changed {
		view, err := s.snapshot(ctx, key.kind, key.groupID, key.date, owner)
		if err != nil {
			return err
		}
		s.mu.Lock()
		if state := s.states[key]; state != nil && state.owner == owner {
			state.lastDigest = digest(view)
		}
		s.mu.Unlock()
		s.hub.PublishChanged(key.viewKey(), sequence)
	}
	return nil
}

func selectedVenueIDs(meets []meetcache.Projection) map[string]struct{} {
	result := make(map[string]struct{})
	for _, meet := range meets {
		if meet.SelectedVenueID != "" {
			result[meet.SelectedVenueID] = struct{}{}
		}
	}
	return result
}

func referencesAny(references, changed map[string]struct{}) bool {
	for venueID := range references {
		if _, ok := changed[venueID]; ok {
			return true
		}
	}
	return false
}

func digest(snapshot Snapshot) string {
	encoded, err := json.Marshal(snapshot.Meets)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

func viewKey(kind ViewKind, groupID, date string) string {
	if kind == OpenView {
		return "open-meets:" + groupID
	}
	return "current-meets:" + groupID + ":" + date
}

func (s *Service) diagnosticsEnabled(kind ViewKind) bool {
	if kind == OpenView {
		return s.openDiagnostics
	}
	return s.diagnostics
}

func viewLabel(kind ViewKind) string {
	if kind == OpenView {
		return "open-Meets"
	}
	return "current-Meets"
}

func maskID(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:4])
}
