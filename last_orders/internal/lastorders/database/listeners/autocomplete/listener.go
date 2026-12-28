package autocomplete

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"cellar/pkg/cellar"
	"last_orders/internal/lastorders/components/idempotency"
	"last_orders/internal/lastorders/truths"
)

const TimerName cellar.HandlerName = "autocomplete.daily"

const timerComponent = "autocomplete.discovery"

type Listener struct {
	store    cellar.Store
	logger   *slog.Logger
	location *time.Location
}

func New(store cellar.Store, logger *slog.Logger) (*Listener, error) {
	if store == nil {
		return nil, fmt.Errorf("cellar store is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	location, err := time.LoadLocation("Europe/London")
	if err != nil {
		return nil, fmt.Errorf("load London location: %w", err)
	}
	return &Listener{store: store, logger: logger, location: location}, nil
}

func (listener *Listener) RunOnce(ctx context.Context, timerName string, groupID string, occurrence time.Time, timezone string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if groupID == "" {
		return fmt.Errorf("scheduled Group ID is required")
	}
	if timezone == "" {
		return fmt.Errorf("schedule timezone is required")
	}
	location, err := time.LoadLocation(timezone)
	if err != nil {
		return fmt.Errorf("load schedule timezone %q: %w", timezone, err)
	}
	truth := truths.ScheduledPollAutoCompleteDiscovery{
		TimerName: timerName, GroupID: groupID, ObservedOn: occurrence.In(location).Format(time.DateOnly), Timezone: timezone,
	}
	envelope, err := truths.NewEnvelope(truths.ScheduledPollAutoCompleteDiscoveryFanout, truth)
	if err != nil {
		return fmt.Errorf("marshal scheduled auto-completion truth: %w", err)
	}
	request, err := idempotency.NewCellRequest(timerComponent, truth.Identity(), envelope)
	if err != nil {
		return fmt.Errorf("build scheduled auto-completion cell: %w", err)
	}
	if _, err := listener.store.Add([]cellar.CellRequest{request}); err != nil {
		return fmt.Errorf("add scheduled auto-completion cell: %w", err)
	}
	listener.logger.Info("scheduled auto-completion truth observed", "group_id", truth.GroupID, "observed_on", truth.ObservedOn, "timezone", truth.Timezone)
	return nil
}
