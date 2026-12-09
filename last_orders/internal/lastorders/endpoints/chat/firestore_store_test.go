package chat

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"last_orders/internal/lastorders/components/deletionguard"
	meetsendpoint "last_orders/internal/lastorders/endpoints/meets"

	"cloud.google.com/go/firestore"
	"github.com/google/uuid"
)

func TestFirestoreStoreOlderPagesPreserveTiesAndScope(t *testing.T) {
	if testing.Short() {
		t.Skip("Firestore emulator integration test")
	}
	host := os.Getenv("FIRESTORE_EMULATOR_HOST")
	if host == "" {
		t.Skip("Firestore emulator is not configured")
	}
	hostname, _, err := net.SplitHostPort(host)
	if err != nil || (hostname != "localhost" && !net.ParseIP(hostname).IsLoopback()) {
		t.Fatal("chat pagination tests require a loopback Firestore emulator")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	client, err := firestore.NewClient(ctx, "demo-chat-pagination-"+uuid.NewString()[:8])
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	createdAt := time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC)
	for index := 0; index < 55; index++ {
		messageID := "message-" + fmt.Sprintf("%02d", index)
		_, err := client.Collection("messages").Doc(messageID).Set(ctx, map[string]any{
			"uid": "author", "text": messageID, "displayName": "Author", "scopeType": "global", "scopeId": "main", "createdAt": createdAt,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := client.Collection("messages").Doc("meet-only").Set(ctx, map[string]any{
		"uid": "other", "text": "meet", "displayName": "Other", "scopeType": "event", "scopeId": "meet-1", "createdAt": createdAt,
	}); err != nil {
		t.Fatal(err)
	}

	store, err := NewFirestoreStore(client)
	if err != nil {
		t.Fatal(err)
	}
	first, hasOlder, err := store.Older(ctx, "global", "main", time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC), "message-54")
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 50 || !hasOlder {
		t.Fatalf("first older page len=%d hasOlder=%t, want 50,true", len(first), hasOlder)
	}
	if first[0].ID != "message-04" || first[len(first)-1].ID != "message-53" {
		t.Fatalf("first older page boundaries=%s..%s, want message-04..message-53", first[0].ID, first[len(first)-1].ID)
	}

	if _, err := client.Collection("messages").Doc("message-zz-concurrent").Set(ctx, map[string]any{
		"uid": "author", "text": "concurrent", "displayName": "Author", "scopeType": "global", "scopeId": "main", "createdAt": createdAt,
	}); err != nil {
		t.Fatal(err)
	}
	second, hasOlder, err := store.Older(ctx, "global", "main", createdAt, first[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != 4 || hasOlder {
		t.Fatalf("second older page len=%d hasOlder=%t, want 4,false", len(second), hasOlder)
	}
	for _, message := range append(first, second...) {
		if message.ID == "meet-only" {
			t.Fatal("Meet message leaked into global older history")
		}
	}
}

func TestFirestoreStoreDeletionAndAdminInheritance(t *testing.T) {
	if testing.Short() {
		t.Skip("Firestore emulator integration test")
	}
	host := os.Getenv("FIRESTORE_EMULATOR_HOST")
	if host == "" {
		t.Skip("Firestore emulator is not configured")
	}
	hostname, _, err := net.SplitHostPort(host)
	if err != nil || (hostname != "localhost" && !net.ParseIP(hostname).IsLoopback()) {
		t.Fatal("chat deletion tests require a loopback Firestore emulator")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	client, err := firestore.NewClient(ctx, "demo-chat-delete-"+uuid.NewString()[:8])
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	globalMessage := client.Collection("messages").Doc("global-message")
	meetMessage := client.Collection("messages").Doc("meet-message")
	if _, err := globalMessage.Set(ctx, map[string]any{"uid": "caller", "scopeType": "global", "scopeId": "main"}); err != nil {
		t.Fatal(err)
	}
	if _, err := meetMessage.Set(ctx, map[string]any{"uid": "other", "scopeType": "event", "scopeId": "meet-1"}); err != nil {
		t.Fatal(err)
	}

	store, err := NewFirestoreStore(client)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Inspect(ctx, "event", "meet-1", "global-message"); !errors.Is(err, ErrMessageNotFound) {
		t.Fatalf("cross-scope Inspect error=%v, want ErrMessageNotFound", err)
	}
	if err := store.Delete(ctx, "global", "main", "global-message"); err != nil {
		t.Fatal(err)
	}
	if _, err := globalMessage.Get(ctx); err == nil {
		t.Fatal("global message still exists after deletion")
	}
	if err := store.Delete(ctx, "event", "meet-2", "meet-message"); !errors.Is(err, ErrMessageNotFound) {
		t.Fatalf("cross-scope Delete error=%v, want ErrMessageNotFound", err)
	}
	if _, err := meetMessage.Get(ctx); err != nil {
		t.Fatal("cross-scope Delete removed the Meet message")
	}

	if _, err := client.Collection("polls").Doc("meet-1").Set(ctx, map[string]any{"date": "2026-12-01"}); err != nil {
		t.Fatal(err)
	}
	exists, err := store.MeetExists(ctx, "meet-1")
	if err != nil || !exists {
		t.Fatalf("MeetExists(meet-1)=(%t,%v), want (true,nil)", exists, err)
	}

	if _, err := client.Collection("roles").Doc("admin").Set(ctx, map[string]any{"caller": true}); err != nil {
		t.Fatal(err)
	}
	authorizer, err := meetsendpoint.NewFirestoreWriteAuthorizer(client)
	if err != nil {
		t.Fatal(err)
	}
	for _, permission := range []string{"canChat", "canDeleteAnyMessage"} {
		allowed, err := authorizer.CanWrite(ctx, "caller", permission)
		if err != nil || !allowed {
			t.Fatalf("global admin %s=(%t,%v), want (true,nil)", permission, allowed, err)
		}
	}
}

func TestFirestoreWriterRefusesCreationDuringDeletion(t *testing.T) {
	host := os.Getenv("FIRESTORE_EMULATOR_HOST")
	if host == "" {
		t.Skip("Firestore emulator is not configured")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	client, err := firestore.NewClient(ctx, "demo-chat-deletion-guard-"+uuid.NewString()[:8])
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := client.Collection("admin_delete_requests").Doc("delete-author").Set(ctx, map[string]any{
		"targetUid": "author", "status": "pending",
	}); err != nil {
		t.Fatal(err)
	}
	writer, err := NewFirestoreWriter(client)
	if err != nil {
		t.Fatal(err)
	}
	_, err = writer.Create(ctx, CreateInput{AuthorUserID: "author", Text: "hello", ScopeType: "global", ScopeID: "main"})
	if !errors.Is(err, deletionguard.ErrDeletionInProgress) {
		t.Fatalf("guarded chat create error=%v", err)
	}
	documents, err := client.Collection("messages").Where("uid", "==", "author").Documents(ctx).GetAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(documents) != 0 {
		t.Fatalf("guarded chat create wrote %d messages", len(documents))
	}
}
