package messagecleanup

import (
	"context"
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
	"last_orders/internal/lastorders/services/votecleanup"
)

type cleanupRepositoryStub struct {
	targetUID string
	result    votecleanup.Result
	err       error
}

func (repository *cleanupRepositoryStub) RemoveUser(_ context.Context, targetUID string) (votecleanup.Result, error) {
	repository.targetUID = targetUID
	return repository.result, repository.err
}

func TestCleanerValidatesAndPreservesPartialFailureResult(t *testing.T) {
	want := errors.New("partial write failure")
	repository := &cleanupRepositoryStub{result: votecleanup.Result{UpdatedDocuments: 1}, err: want}
	cleaner := &FirestoreCleaner{repository: repository}

	if _, err := cleaner.RemoveUser(context.Background(), ""); err == nil {
		t.Fatal("empty target uid accepted")
	}
	result, err := cleaner.RemoveUser(context.Background(), "target")
	if !errors.Is(err, want) || result.UpdatedDocuments != 1 || repository.targetUID != "target" {
		t.Fatalf("result=%+v error=%v repository target=%q", result, err, repository.targetUID)
	}
}

func TestFirestoreCleanerAnonymisesMessagesAndRetryIsEmpty(t *testing.T) {
	if testing.Short() {
		t.Skip("Firestore emulator integration test")
	}
	firestoreHost := os.Getenv("FIRESTORE_EMULATOR_HOST")
	if firestoreHost == "" {
		t.Skip("FIRESTORE_EMULATOR_HOST must be set")
	}
	hostname, _, err := net.SplitHostPort(firestoreHost)
	if err != nil {
		t.Fatalf("parse Firestore emulator host: %v", err)
	}
	address := net.ParseIP(hostname)
	if hostname != "localhost" && (address == nil || !address.IsLoopback()) {
		t.Fatalf("Firestore emulator host %q is not loopback", firestoreHost)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	projectID := "demo-message-cleanup-local"
	client, err := firestore.NewClient(ctx, projectID)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	if _, err := client.Collection("messages").Doc("message-one").Set(ctx, map[string]any{"uid": "target", "name": "Target", "text": "first"}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Collection("messages").Doc("message-two").Set(ctx, map[string]any{"uid": "target", "name": "Target", "text": "second"}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Collection("messages").Doc("other").Set(ctx, map[string]any{"uid": "other", "name": "Other", "text": "keep"}); err != nil {
		t.Fatal(err)
	}

	cleaner, err := NewFirestoreCleaner(client)
	if err != nil {
		t.Fatal(err)
	}
	first, err := cleaner.RemoveUser(ctx, "target")
	if err != nil {
		t.Fatal(err)
	}
	if first.UpdatedDocuments != 2 {
		t.Fatalf("first updated documents=%d, want 2", first.UpdatedDocuments)
	}

	for _, id := range []string{"message-one", "message-two"} {
		doc, err := client.Collection("messages").Doc(id).Get(ctx)
		if err != nil {
			t.Fatal(err)
		}
		data := doc.Data()
		if data["uid"] != "__deleted_user__" || data["name"] != "Deleted User" || data["text"] != "{user deleted}" || data["deletedUserUid"] != "target" {
			t.Fatalf("message %s anonymisation=%v", id, data)
		}
		if _, ok := data["deletedAt"]; !ok {
			t.Fatalf("message %s missing deletedAt", id)
		}
	}
	other, err := client.Collection("messages").Doc("other").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := other.Data()["text"]; got != "keep" {
		t.Fatalf("unrelated message text=%v, want keep", got)
	}

	if _, err := client.Collection("messages").Doc("later").Set(ctx, map[string]any{"uid": "target", "name": "Later", "text": "written after cleanup"}); err != nil {
		t.Fatal(err)
	}

	second, err := cleaner.RemoveUser(ctx, "target")
	if err != nil {
		t.Fatal(err)
	}
	if second.UpdatedDocuments != 1 {
		t.Fatalf("retry updated documents=%d, want 1 for later message", second.UpdatedDocuments)
	}

	later, err := client.Collection("messages").Doc("later").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	laterData := later.Data()
	if laterData["uid"] != "__deleted_user__" || laterData["name"] != "Deleted User" || laterData["text"] != "{user deleted}" || laterData["deletedUserUid"] != "target" {
		t.Fatalf("later message anonymisation=%v", laterData)
	}

	third, err := cleaner.RemoveUser(ctx, "target")
	if err != nil {
		t.Fatal(err)
	}
	if third.UpdatedDocuments != 0 {
		t.Fatalf("second retry updated documents=%d, want 0", third.UpdatedDocuments)
	}
}
