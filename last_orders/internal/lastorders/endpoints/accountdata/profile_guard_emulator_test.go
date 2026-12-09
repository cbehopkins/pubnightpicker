package accountdata

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"last_orders/internal/lastorders/components/deletionguard"
	"last_orders/internal/lastorders/endpoints/deletionrequests"
	"last_orders/internal/lastorders/services/pushendpointcleanup"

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

func TestPushAPIMutationsComposeRefreshAndRespectDeletionGuard(t *testing.T) {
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
	projectID := fmt.Sprintf("demo-push-api-%d", time.Now().UnixNano())
	client, err := firestore.NewClient(ctx, projectID)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	const uid = "push-api-user"
	profile := client.Collection("users").Doc(uid)
	if _, err := profile.Set(ctx, map[string]any{
		"webPushEnabled":  true,
		"pushPreferences": map[string]any{"globalChat": true, "eventChatMutedPollIds": []string{"existing-meet"}},
	}); err != nil {
		t.Fatal(err)
	}
	endpoint := &Endpoint{Client: client}
	mux := http.NewServeMux()
	endpoint.RegisterWithAuth(mux, testAuthVerifier{})
	performAs := func(callerUID, method, path, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+callerUID)
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		return response
	}
	perform := func(method, path, body string) *httptest.ResponseRecorder {
		return performAs(uid, method, path, body)
	}

	start := make(chan struct{})
	muteResponses := make(chan *httptest.ResponseRecorder, 2)
	for _, meetID := range []string{"meet-a", "meet-b"} {
		go func(meetID string) {
			<-start
			muteResponses <- perform(http.MethodPut, "/api/users/"+uid+"/push-preferences/muted-meets/"+meetID, "")
		}(meetID)
	}
	close(start)
	for range 2 {
		if response := <-muteResponses; response.Code != http.StatusNoContent {
			t.Fatalf("mute status=%d body=%s", response.Code, response.Body)
		}
	}
	profileResponse := perform(http.MethodGet, "/api/users/"+uid+"/private-profile", "")
	if profileResponse.Code != http.StatusOK {
		t.Fatalf("private profile status=%d body=%s", profileResponse.Code, profileResponse.Body)
	}
	var profileData map[string]any
	if err := json.Unmarshal(profileResponse.Body.Bytes(), &profileData); err != nil {
		t.Fatal(err)
	}
	preferences := profileData["pushPreferences"].(map[string]any)
	mutedMeets := preferences["eventChatMutedPollIds"].([]any)
	mutedSet := make(map[string]bool, len(mutedMeets))
	for _, raw := range mutedMeets {
		mutedSet[raw.(string)] = true
	}
	for _, meetID := range []string{"existing-meet", "meet-a", "meet-b"} {
		if !mutedSet[meetID] {
			t.Fatalf("muted meets=%v, missing %q", mutedMeets, meetID)
		}
	}
	if response := perform(http.MethodDelete, "/api/users/"+uid+"/push-preferences/muted-meets/meet-a", ""); response.Code != http.StatusNoContent {
		t.Fatalf("unmute status=%d body=%s", response.Code, response.Body)
	}
	profileResponse = perform(http.MethodGet, "/api/users/"+uid+"/private-profile", "")
	if err := json.Unmarshal(profileResponse.Body.Bytes(), &profileData); err != nil {
		t.Fatal(err)
	}
	preferences = profileData["pushPreferences"].(map[string]any)
	mutedMeets = preferences["eventChatMutedPollIds"].([]any)
	mutedSet = make(map[string]bool, len(mutedMeets))
	for _, raw := range mutedMeets {
		mutedSet[raw.(string)] = true
	}
	if mutedSet["meet-a"] || !mutedSet["meet-b"] || !mutedSet["existing-meet"] {
		t.Fatalf("unmute changed unrelated Meet preferences: %v", mutedMeets)
	}
	if strings.Contains(profileResponse.Body.String(), "push_endpoints") || strings.Contains(profileResponse.Body.String(), "p256dh") {
		t.Fatalf("private profile exposed endpoint secrets: %s", profileResponse.Body)
	}

	privateKey, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	publicKey := privateKey.PublicKey().Bytes()
	registration, err := json.Marshal(PushEndpointRegistration{
		Endpoint: "https://push.example.test/subscription/guarded",
		P256DH:   base64.RawURLEncoding.EncodeToString(publicKey),
		Auth:     base64.RawURLEncoding.EncodeToString(make([]byte, 16)),
	})
	if err != nil {
		t.Fatal(err)
	}
	register := func(payload []byte) string {
		response := perform(http.MethodPut, "/api/users/"+uid+"/push-endpoints", string(payload))
		if response.Code != http.StatusOK {
			t.Fatalf("registration status=%d body=%s", response.Code, response.Body)
		}
		var result struct {
			EndpointID string `json:"endpoint_id"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(response.Body.String(), "push.example.test") || strings.Contains(response.Body.String(), "p256dh") {
			t.Fatalf("registration response exposed subscription data: %s", response.Body)
		}
		return result.EndpointID
	}
	endpointID := register(registration)
	if endpointID != "ep_2923053f" {
		t.Fatalf("registration endpoint ID=%q, want browser-compatible ep_2923053f", endpointID)
	}
	endpointRef := profile.Collection("push_endpoints").Doc(endpointID)
	first, err := endpointRef.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	firstCreatedAt := first.Data()["createdAt"].(time.Time)
	if refreshedID := register(registration); refreshedID != endpointID {
		t.Fatalf("refresh endpoint ID=%q, want %q", refreshedID, endpointID)
	}
	refreshed, err := endpointRef.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.Data()["active"] != true || !refreshed.Data()["createdAt"].(time.Time).Equal(firstCreatedAt) {
		t.Fatalf("refreshed endpoint did not preserve active/createdAt: %v", refreshed.Data())
	}
	for range 2 {
		if response := perform(http.MethodDelete, "/api/users/"+uid+"/push-endpoints/"+endpointID, ""); response.Code != http.StatusNoContent {
			t.Fatalf("deactivation status=%d body=%s", response.Code, response.Body)
		}
	}
	deactivated, err := endpointRef.Get(ctx)
	if err != nil || deactivated.Data()["active"] != false {
		t.Fatalf("endpoint deactivation data=%v err=%v", deactivated.Data(), err)
	}
	secondRegistration, err := json.Marshal(PushEndpointRegistration{
		Endpoint: "https://push.example.test/subscription/other-device",
		P256DH:   base64.RawURLEncoding.EncodeToString(publicKey),
		Auth:     base64.RawURLEncoding.EncodeToString(make([]byte, 16)),
	})
	if err != nil {
		t.Fatal(err)
	}
	secondEndpointID := register(secondRegistration)
	if secondEndpointID == endpointID {
		t.Fatalf("distinct browser subscriptions shared endpoint ID %q", endpointID)
	}
	secondEndpoint, err := profile.Collection("push_endpoints").Doc(secondEndpointID).Get(ctx)
	if err != nil || secondEndpoint.Data()["active"] != true {
		t.Fatalf("other device endpoint changed: data=%v err=%v", secondEndpoint.Data(), err)
	}
	profileResponse = perform(http.MethodGet, "/api/users/"+uid+"/private-profile", "")
	if err := json.Unmarshal(profileResponse.Body.Bytes(), &profileData); err != nil || profileData["webPushEnabled"] != true {
		t.Fatalf("endpoint deactivation changed global preference: profile=%v err=%v", profileData, err)
	}

	store, err := deletionrequests.NewFirestoreStore(client)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateRequest(ctx, uid, uid); err != nil {
		t.Fatal(err)
	}
	for _, mutation := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPut, "/api/users/" + uid + "/push-preferences/muted-meets/meet-after-delete", ""},
		{http.MethodDelete, "/api/users/" + uid + "/push-endpoints/" + endpointID, ""},
		{http.MethodPatch, "/api/users/" + uid + "/private-profile", `{"webPushEnabled":true}`},
	} {
		if response := perform(mutation.method, mutation.path, mutation.body); response.Code != http.StatusConflict {
			t.Fatalf("guarded %s %s status=%d body=%s", mutation.method, mutation.path, response.Code, response.Body)
		}
	}

	const racingUID = "push-registration-race-user"
	if _, err := client.Collection("users").Doc(racingUID).Set(ctx, map[string]any{"webPushEnabled": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateRequest(ctx, racingUID, racingUID); err != nil {
		t.Fatal(err)
	}
	raceRegistration, err := json.Marshal(PushEndpointRegistration{
		Endpoint: "https://push.example.test/subscription/race",
		P256DH:   base64.RawURLEncoding.EncodeToString(publicKey),
		Auth:     base64.RawURLEncoding.EncodeToString(make([]byte, 16)),
	})
	if err != nil {
		t.Fatal(err)
	}
	raceEndpointRef := client.Collection("users").Doc(racingUID).Collection("push_endpoints").Doc(pushEndpointID("https://push.example.test/subscription/race"))
	registrationResponse := performAs(racingUID, http.MethodPut, "/api/users/"+racingUID+"/push-endpoints", string(raceRegistration))
	if registrationResponse.Code != http.StatusOK {
		t.Fatalf("registration after deletion admission status=%d body=%s", registrationResponse.Code, registrationResponse.Body)
	}
	if _, err := raceEndpointRef.Get(ctx); err != nil {
		t.Fatalf("late endpoint missing before profile cleanup: %v", err)
	}
	if _, err := client.Collection("users").Doc(racingUID).Delete(ctx); err != nil {
		t.Fatal(err)
	}
	removed, err := pushendpointcleanup.SweepOrphaned(ctx, client)
	if err != nil || removed != 1 {
		t.Fatalf("orphan sweep removed=%d err=%v, want 1 and nil", removed, err)
	}
	if _, err := raceEndpointRef.Get(ctx); status.Code(err) != codes.NotFound {
		t.Fatalf("orphan endpoint remains after housekeeping; err=%v", err)
	}
}
