package pushendpointcleanup

import (
	"context"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestSweepOrphanedPushEndpointsKeepsOnlyPrivateProfiles(t *testing.T) {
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
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	projectID := fmt.Sprintf("demo-push-endpoint-cleanup-%d", time.Now().UnixNano())
	client, err := firestore.NewClient(ctx, projectID)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	if _, err := client.Collection("users").Doc("live").Set(ctx, map[string]any{"webPushEnabled": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Collection("user-public").Doc("public-only").Set(ctx, map[string]any{"name": "Public only"}); err != nil {
		t.Fatal(err)
	}
	liveEndpoint := client.Doc("users/live/push_endpoints/device")
	publicOnlyEndpoint := client.Doc("users/public-only/push_endpoints/device")
	missingProfileEndpoint := client.Doc("users/missing/push_endpoints/device")
	for _, endpoint := range []*firestore.DocumentRef{liveEndpoint, publicOnlyEndpoint, missingProfileEndpoint} {
		if _, err := endpoint.Set(ctx, map[string]any{
			"endpoint": "https://push.example.test/private-subscription",
			"p256dh":   "private-key",
			"auth":     "private-auth",
			"active":   true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	endpointSnapshots, err := client.CollectionGroup("push_endpoints").Documents(ctx).GetAll()
	if err != nil || len(endpointSnapshots) != 3 {
		t.Fatalf("collection-group endpoints=%d err=%v, want 3", len(endpointSnapshots), err)
	}

	removed, err := SweepOrphaned(ctx, client)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 2 {
		t.Fatalf("removed endpoints=%d, want 2", removed)
	}
	if _, err := liveEndpoint.Get(ctx); err != nil {
		t.Fatalf("live user's endpoint was removed: %v", err)
	}
	for _, endpoint := range []*firestore.DocumentRef{publicOnlyEndpoint, missingProfileEndpoint} {
		if _, err := endpoint.Get(ctx); status.Code(err) != codes.NotFound {
			t.Fatalf("orphan endpoint %q remains; err=%v", endpoint.Path, err)
		}
	}

	removed, err = SweepOrphaned(ctx, client)
	if err != nil || removed != 0 {
		t.Fatalf("repeated sweep removed=%d err=%v, want 0 and nil", removed, err)
	}
}
