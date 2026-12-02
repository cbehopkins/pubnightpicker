package chatcache

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestCapacityApproachLogsAtThresholdsWithoutSensitiveFields(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	service := &Service{logger: logger}

	service.logCapacityApproach("scope", ScopeLimit, 16)
	service.logCapacityApproach("scope", ScopeLimit, 17)
	service.logCapacityApproach("scope", ScopeLimit, 18)
	service.logCapacityApproach("scope", ScopeLimit, 18)

	logs := output.String()
	if strings.Count(logs, "chat capacity approaching") != 2 {
		t.Fatalf("approach log count=%d, want 2: %s", strings.Count(logs, "chat capacity approaching"), logs)
	}
	if !strings.Contains(logs, `"limit":20`) || !strings.Contains(logs, `"current_count":16`) || !strings.Contains(logs, `"current_count":18`) {
		t.Fatalf("approach logs missing structured capacity fields: %s", logs)
	}
	if strings.Contains(logs, "scope_id") || strings.Contains(logs, "message") || strings.Contains(logs, "credential") {
		t.Fatalf("approach logs contain sensitive fields: %s", logs)
	}
}

func TestProjectionMapsLegacyNamesSortsTiesAndBoundsNewest50(t *testing.T) {
	created := time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC)
	documents := make([]Document, 0, NewestLimit+3)
	for i := 0; i < NewestLimit+3; i++ {
		id := string(rune('a' + i))
		documents = append(documents, Document{
			ID:     id,
			Exists: true,
			Data: map[string]any{
				"text": "message",
				"uid":  "user",
				"name": "Legacy Name",
			},
			Version: created,
		})
	}

	messages := projectionFromDocuments(documents)
	if len(messages) != NewestLimit {
		t.Fatalf("message count=%d, want %d", len(messages), NewestLimit)
	}
	if messages[0].ID != string(rune('d')) {
		t.Fatalf("first retained ID=%q, want d", messages[0].ID)
	}
	for _, message := range messages {
		if message.DisplayName != "Legacy Name" {
			t.Fatalf("display name=%q, want Legacy Name", message.DisplayName)
		}
	}
}
