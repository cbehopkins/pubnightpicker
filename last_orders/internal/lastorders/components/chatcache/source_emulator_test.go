package chatcache

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
	"github.com/google/uuid"
)

func TestFirestoreSourceWatchGlobalBaselineAndDelta(t *testing.T) {
	if strings.TrimSpace(os.Getenv("FIRESTORE_EMULATOR_HOST")) == "" {
		t.Skip("FIRESTORE_EMULATOR_HOST is not set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	project := "chat-source-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	client, err := firestore.NewClient(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })

	source, err := NewFirestoreSource(client)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := source.Watch(ctx, "global", "main")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Stop()

	documents, err := stream.Next()
	if err != nil {
		t.Fatal(err)
	}
	if len(documents) != 0 {
		t.Fatalf("empty baseline documents=%d, want 0", len(documents))
	}

	createdAt := time.Now().UTC()
	if _, err := client.Collection("messages").Doc("global-message").Set(ctx, map[string]any{
		"scopeType": "global", "scopeId": "main", "uid": "user-a",
		"name": "Author", "text": "hello", "createdAt": createdAt,
	}); err != nil {
		t.Fatal(err)
	}

	documents, err = stream.Next()
	if err != nil {
		t.Fatal(err)
	}
	if len(documents) != 1 || documents[0].ID != "global-message" {
		t.Fatalf("delta documents=%+v, want global-message", documents)
	}
}
