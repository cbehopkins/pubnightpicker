package chatcache

import (
	"testing"
	"time"
)

func TestProjectionMapsLegacyNamesSortsTiesAndBoundsNewest50(t *testing.T) {
	created := time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC)
	documents := make([]Document, 0, NewestLimit+3)
	for i := 0; i < NewestLimit+3; i++ {
		id := string(rune('a' + i))
		documents = append(documents, Document{
			ID: id,
			Exists: true,
			Data: map[string]any{
				"text": "message",
				"uid": "user",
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
