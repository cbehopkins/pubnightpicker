package meetwrite

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"last_orders/internal/lastorders/components/deletionguard"
)

func TestDeletionGuardBlocksVoteAndAttendanceAdditions(t *testing.T) {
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
	projectID := fmt.Sprintf("demo-meetwrite-deletion-guard-%d", time.Now().UnixNano())
	client, err := firestore.NewClient(ctx, projectID)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	meetID := "meet-1"
	if _, err := client.Collection("polls").Doc(meetID).Set(ctx, map[string]any{
		"groupId": "group-1", "pubs": map[string]any{"venue-1": map[string]any{"name": "Venue"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Collection("pubs").Doc("venue-1").Set(ctx, map[string]any{"name": "Venue"}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Collection("admin_delete_requests").Doc("delete-user").Set(ctx, map[string]any{
		"targetUid": "user-1", "status": "pending",
	}); err != nil {
		t.Fatal(err)
	}
	service, err := New(client)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.ChangeVote(ctx, meetID, "venue-1", "user-1", true); !errors.Is(err, deletionguard.ErrDeletionInProgress) {
		t.Fatalf("guarded vote add error=%v", err)
	}
	if err := service.SetAttendance(ctx, meetID, "any", "user-1", "attending"); !errors.Is(err, deletionguard.ErrDeletionInProgress) {
		t.Fatalf("guarded attendance add error=%v", err)
	}
	if _, err := client.Collection("votes").Doc(meetID).Get(ctx); status.Code(err) != codes.NotFound {
		t.Fatalf("guarded vote add created data: %v", err)
	}
	if _, err := client.Collection("attendance").Doc(meetID).Get(ctx); status.Code(err) != codes.NotFound {
		t.Fatalf("guarded attendance add created data: %v", err)
	}
	if _, err := service.ChangeVote(ctx, meetID, "venue-1", "user-1", false); err != nil {
		t.Fatalf("vote removal should remain allowed: %v", err)
	}
	if err := service.ClearAttendance(ctx, meetID, "any", "user-1"); err != nil {
		t.Fatalf("attendance removal should remain allowed: %v", err)
	}
}
