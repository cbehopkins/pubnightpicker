package deletionrequests

import (
	"context"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
)

func TestFirestoreStoreCreatesCompatibleRequestAndProtectsLastAdmin(t *testing.T) {
	host := os.Getenv("FIRESTORE_EMULATOR_HOST")
	if host == "" {
		t.Skip("FIRESTORE_EMULATOR_HOST is not set")
	}
	hostname, _, err := net.SplitHostPort(host)
	if err != nil {
		t.Fatal(err)
	}
	address := net.ParseIP(hostname)
	if hostname != "localhost" && (address == nil || !address.IsLoopback()) {
		t.Fatalf("Firestore emulator host %q is not loopback", host)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	projectID := fmt.Sprintf("demo-deletion-request-%d", time.Now().UnixNano())
	client, err := firestore.NewClient(ctx, projectID)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	admins := client.Collection("roles").Doc("admin")
	if _, err := admins.Set(ctx, map[string]any{"owner": true, "other-admin": true}); err != nil {
		t.Fatal(err)
	}
	store, err := NewFirestoreStore(client)
	if err != nil {
		t.Fatal(err)
	}
	request, err := store.CreateRequest(ctx, "owner", "owner")
	if err != nil {
		t.Fatal(err)
	}
	if request.ID == "" || request.Status != "pending" {
		t.Fatalf("request=%+v", request)
	}
	document, err := client.Collection("admin_delete_requests").Doc(request.ID).Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	data := document.Data()
	if len(data) != 10 || data["schemaVersion"] != int64(1) || data["targetUid"] != "owner" || data["requestedByUid"] != "owner" || data["reason"] != "self_service_account_delete" || data["scrubbedAppData"] != false || data["status"] != "pending" {
		t.Fatalf("request fields=%v", data)
	}
	if _, exists := data["targetEmail"]; !exists || data["targetEmail"] != nil {
		t.Fatalf("targetEmail=%v, want explicit null", data["targetEmail"])
	}
	if _, exists := data["requestedByEmail"]; !exists || data["requestedByEmail"] != nil {
		t.Fatalf("requestedByEmail=%v, want explicit null", data["requestedByEmail"])
	}
	if _, ok := data["createdAt"].(time.Time); !ok {
		t.Fatalf("createdAt has type %T", data["createdAt"])
	}
	if _, ok := data["updatedAt"].(time.Time); !ok {
		t.Fatalf("updatedAt has type %T", data["updatedAt"])
	}
	adminRequest, err := store.CreateRequest(ctx, "other-admin", "target-user")
	if err != nil {
		t.Fatalf("global administrator request: %v", err)
	}
	adminDocument, err := client.Collection("admin_delete_requests").Doc(adminRequest.ID).Get(ctx)
	if err != nil || adminDocument.Data()["reason"] != "admin_user_delete" || adminDocument.Data()["targetUid"] != "target-user" {
		t.Fatalf("administrator request=%v err=%v", adminDocument, err)
	}

	if _, err := admins.Set(ctx, map[string]any{"owner": true}); err != nil {
		t.Fatal(err)
	}
	_, err = store.CreateRequest(ctx, "owner", "owner")
	if err != ErrLastGlobalAdmin {
		t.Fatalf("last-admin error=%v, want %v", err, ErrLastGlobalAdmin)
	}
	_, err = store.CreateRequest(ctx, "ordinary-user", "someone-else")
	if err != ErrNotAuthorised {
		t.Fatalf("non-admin error=%v, want %v", err, ErrNotAuthorised)
	}
}
