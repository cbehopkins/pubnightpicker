package deletionguard

import (
	"context"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
)

func TestCheckRejectsActiveRequestsAndAllowsExpiredGuards(t *testing.T) {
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
	projectID := fmt.Sprintf("demo-deletion-guard-%d", time.Now().UnixNano())
	client, err := firestore.NewClient(ctx, projectID)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	requests := client.Collection("admin_delete_requests")
	now := time.Now().UTC()
	if _, err := requests.Doc("pending").Set(ctx, map[string]any{"targetUid": "pending-user", "status": "pending"}); err != nil {
		t.Fatal(err)
	}
	if _, err := requests.Doc("expired").Set(ctx, map[string]any{"targetUid": "expired-user", "status": "auth_deleted", "guardExpiresAt": now.Add(-time.Second)}); err != nil {
		t.Fatal(err)
	}

	check := func(uid string) error {
		return client.RunTransaction(ctx, func(ctx context.Context, transaction *firestore.Transaction) error {
			return Check(ctx, transaction, client, uid, now)
		})
	}
	if err := check("pending-user"); err != ErrDeletionInProgress {
		t.Fatalf("active guard error=%v, want %v", err, ErrDeletionInProgress)
	}
	if err := check("expired-user"); err != nil {
		t.Fatalf("expired guard error=%v, want nil", err)
	}
	if err := check("untracked-user"); err != nil {
		t.Fatalf("missing guard error=%v, want nil", err)
	}
}
