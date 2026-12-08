package accountdata

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"last_orders/internal/lastorders/components/deletionguard"
	"last_orders/internal/lastorders/endpoints/deletionrequests"

	"cloud.google.com/go/firestore"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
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

func TestProfileInitialisationIsIdempotentPartialAndHonoursDeletion(t *testing.T) {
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
	projectID := fmt.Sprintf("demo-profile-bootstrap-%d", time.Now().UnixNano())
	client, err := firestore.NewClient(ctx, projectID)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	repository := &firestoreRepository{client: client}
	private := map[string]any{"email": "new@example.test", "authProvider": "local"}
	public := map[string]any{"name": "New", "photoUrl": nil, "customPhotoUrl": "", "votesVisible": true}

	const concurrentUID = "concurrent-bootstrap-user"
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			results <- repository.EnsureProfiles(ctx, concurrentUID, private, public)
		}()
	}
	close(start)
	for range 2 {
		if err := <-results; err != nil {
			t.Fatalf("concurrent profile initialisation failed: %v", err)
		}
	}
	for _, path := range []string{"users/" + concurrentUID, "user-public/" + concurrentUID} {
		document, err := client.Doc(path).Get(ctx)
		if err != nil || !document.Exists() {
			t.Fatalf("document %s missing after concurrent initialisation: %v", path, err)
		}
	}

	const partialUID = "public-only-user"
	publicRef := client.Collection("user-public").Doc(partialUID)
	if _, err := publicRef.Set(ctx, map[string]any{"name": "Existing", "votesVisible": false, "legacyDisplay": "preserve"}); err != nil {
		t.Fatal(err)
	}
	if err := repository.EnsureProfiles(ctx, partialUID, private, public); err != nil {
		t.Fatalf("initialise missing private document: %v", err)
	}
	publicDoc, err := publicRef.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if fields := publicDoc.Data(); fields["name"] != "Existing" || fields["votesVisible"] != false || fields["legacyDisplay"] != "preserve" {
		t.Fatalf("existing public document was changed: %v", fields)
	}
	if _, err := client.Collection("users").Doc(partialUID).Get(ctx); err != nil {
		t.Fatalf("missing private document was not created: %v", err)
	}

	const deletingUID = "deleting-user"
	deletionStore, err := deletionrequests.NewFirestoreStore(client)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := deletionStore.CreateRequest(ctx, deletingUID, deletingUID); err != nil {
		t.Fatal(err)
	}
	if err := repository.EnsureProfiles(ctx, deletingUID, private, public); !errors.Is(err, deletionguard.ErrDeletionInProgress) {
		t.Fatalf("initialisation error=%v, want deletion guard", err)
	}
	for _, path := range []string{"users/" + deletingUID, "user-public/" + deletingUID} {
		if _, err := client.Doc(path).Get(ctx); status.Code(err) != codes.NotFound {
			t.Fatalf("profile %s exists after deletion guard; err=%v", path, err)
		}
	}

}
