package autocomplete_test

import (
	"context"
	"testing"

	"cellar/pkg/cellar"
	"last_orders/internal/lastorders/components/idempotency"
	"last_orders/internal/lastorders/services/autocomplete"
	"last_orders/internal/lastorders/services/autocomplete/autocompletetest"
	"last_orders/internal/lastorders/truths"
)

func TestDiscoveryFindsOverduePollsWithinPollsSinceAndGroup(t *testing.T) {
	source := autocompletetest.New()
	source.PollsSince = "2026-10-01"
	source.SeedPoll("overdue-poll", map[string]any{
		"groupId": "group-a", "date": "2026-10-25", "completed": false,
		"pubs": []string{"venue-1"},
	})
	source.SeedPoll("other-group-poll", map[string]any{
		"groupId": "group-b", "date": "2026-10-25", "completed": false,
		"pubs": []string{"venue-1"},
	})
	source.SeedPoll("before-polls-since", map[string]any{
		"groupId": "group-a", "date": "2026-09-30", "completed": false,
		"pubs": []string{"venue-1"},
	})
	source.SeedPoll("future-poll", map[string]any{
		"groupId": "group-a", "date": "2026-10-27", "completed": false,
		"pubs": []string{"venue-1"},
	})

	result := (autocomplete.DiscoveryHandler{Source: source}).Handle(context.Background(), truths.ScheduledPollAutoCompleteDiscovery{
		GroupID: "group-a", ObservedOn: "2026-10-26", Timezone: "Europe/London",
	})

	complete, ok := result.(cellar.Complete)
	if !ok {
		t.Fatalf("result type = %T, want cellar.Complete", result)
	}
	if len(complete.NewCells) != 1 {
		t.Fatalf("discovery created %d cells, want only the overdue poll inside PollsSince..observedOn", len(complete.NewCells))
	}
	check, err := cellar.JSONCodec[idempotency.CheckPayload]().Unmarshal(complete.NewCells[0].Steps[0].Payload)
	if err != nil {
		t.Fatalf("decode work payload: %v", err)
	}
	if check.Key != "group-a_overdue-poll_2026-10-25" {
		t.Fatalf("work key = %q, want group-a_overdue-poll_2026-10-25", check.Key)
	}
}
