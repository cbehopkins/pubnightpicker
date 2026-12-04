package accountdata

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
	"last_orders/internal/lastorders/components/deletionguard"
	"last_orders/internal/lastorders/endpoints/deletionrequests"
)

func TestProfilePatchCannotCommitAfterDeletionAdmission(t *testing.T) {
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
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	projectID := fmt.Sprintf("demo-profile-deletion-guard-%d", time.Now().UnixNano())
	client, err := firestore.NewClient(ctx, projectID)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	uid := "racing-user"
	profile := client.Collection("user-public").Doc(uid)
	if _, err := profile.Set(ctx, map[string]any{"name": "Before"}); err != nil {
		t.Fatal(err)
	}
	repository := &firestoreRepository{client: client}
	store, err := deletionrequests.NewFirestoreStore(client)
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	writeResult := make(chan error, 1)
	requestResult := make(chan error, 1)
	go func() {
		<-start
		writeResult <- repository.PatchPublic(ctx, uid, map[string]any{"name": "After"})
	}()
	go func() {
		<-start
		_, err := store.CreateRequest(ctx, uid, uid)
		requestResult <- err
	}()
	close(start)
	writeErr := <-writeResult
	requestErr := <-requestResult
	if requestErr != nil {
		t.Fatalf("self-deletion request failed: %v", requestErr)
	}
	if writeErr != nil && !errors.Is(writeErr, deletionguard.ErrDeletionInProgress) {
		t.Fatalf("profile write failed unexpectedly: %v", writeErr)
	}
	document, err := profile.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	name, _ := document.Data()["name"].(string)
	if writeErr != nil && name != "Before" {
		t.Fatalf("rejected profile write changed name to %q", name)
	}
	if writeErr == nil {
		requestDocuments, err := client.Collection("admin_delete_requests").Where("targetUid", "==", uid).Documents(ctx).GetAll()
		if err != nil || len(requestDocuments) != 1 {
			t.Fatalf("request docs=%d err=%v", len(requestDocuments), err)
		}
		createdAt, ok := requestDocuments[0].Data()["createdAt"].(time.Time)
		if !ok || document.UpdateTime.After(createdAt) {
			t.Fatalf("profile write committed after deletion admission: profile=%v request=%v", document.UpdateTime, createdAt)
		}
	}
}
