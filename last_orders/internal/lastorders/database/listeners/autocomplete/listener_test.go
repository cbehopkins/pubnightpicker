package autocomplete

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"cellar/pkg/cellar"
	"last_orders/internal/lastorders/components/idempotency"
	"last_orders/internal/lastorders/truths"
)

func TestRunOncePersistsCapturedOccurrenceForLaterExecution(t *testing.T) {
	location, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	occurrence := time.Date(2026, time.July, 4, 16, 0, 0, 0, location)
	store := cellar.NewMemoryStore(nil)
	listener, err := New(store, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if err := listener.RunOnce(context.Background(), "autocomplete.group.group-a", "group-a", occurrence, "Europe/London"); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Later execution must use the persisted occurrence, not a newer clock date.
	advancedClock := occurrence.Add(24 * time.Hour)
	if got, want := advancedClock.In(location).Format(time.DateOnly), "2026-07-05"; got != want {
		t.Fatalf("advanced clock date = %q, want %q", got, want)
	}

	cells, err := store.ListActive()
	if err != nil {
		t.Fatal(err)
	}
	if len(cells) != 1 {
		t.Fatalf("active cells = %d, want 1", len(cells))
	}
	check, err := cellar.JSONCodec[idempotency.CheckPayload]().Unmarshal(cells[0].Steps[0].Payload)
	if err != nil {
		t.Fatalf("decode idempotency payload: %v", err)
	}
	if check.Key != "autocomplete.group.group-a_group-a_2026-07-04_Europe/London" {
		t.Fatalf("idempotency key = %q, want captured Group and occurrence identity", check.Key)
	}
	if check.Truth.FanoutName != truths.ScheduledPollAutoCompleteDiscoveryFanout {
		t.Fatalf("Truth fanout = %q, want %q", check.Truth.FanoutName, truths.ScheduledPollAutoCompleteDiscoveryFanout)
	}
	truth, err := cellar.JSONCodec[truths.ScheduledPollAutoCompleteDiscovery]().Unmarshal(check.Truth.Payload)
	if err != nil {
		t.Fatalf("decode discovery Truth: %v", err)
	}
	if truth.GroupID != "group-a" || truth.ObservedOn != "2026-07-04" || truth.Timezone != "Europe/London" {
		t.Fatalf("Truth evidence = %+v, want Group, captured occurrence and timezone", truth)
	}
	if truth.Identity() != check.Key {
		t.Fatalf("Truth identity = %q, want idempotency key %q", truth.Identity(), check.Key)
	}
}
