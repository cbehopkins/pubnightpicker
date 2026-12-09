package permissions

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"last_orders/internal/lastorders/components/deletionguard"
	"last_orders/internal/lastorders/components/firebaseauth"
)

type testVerifier struct{}

func (testVerifier) Verify(context.Context, string) (firebaseauth.Principal, error) {
	return firebaseauth.Principal{UID: "verified-user"}, nil
}

type testStore struct {
	watchedUID string
	watch      func(context.Context, string, func(Permissions) error) error
}

func (store *testStore) Watch(ctx context.Context, uid string, update func(Permissions) error) error {
	store.watchedUID = uid
	return store.watch(ctx, uid, update)
}

func TestPermissionStreamStartsWithCompleteVerifiedCallerSnapshot(t *testing.T) {
	store := &testStore{watch: func(_ context.Context, uid string, update func(Permissions) error) error {
		return update(Permissions{Permissions: map[string]bool{
			"admin":                 false,
			"canChat":               uid == "verified-user",
			"canCompleteMeet":       false,
			"canManagePubs":         false,
			"canVote":               true,
			"groupScopedPermission": false,
		}})
	}}
	endpoint := &Endpoint{Store: store}
	mux := http.NewServeMux()
	endpoint.Register(mux, testVerifier{})
	request := httptest.NewRequest(http.MethodGet, "/api/permissions/stream?uid=another-user", nil)
	request.Header.Set("Authorization", "Bearer verified-token")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("stream status = %d, want %d: %s", response.Code, http.StatusOK, response.Body.String())
	}
	if store.watchedUID != "verified-user" {
		t.Fatalf("stream watched UID %q, want verified caller", store.watchedUID)
	}
	if response.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("Content-Type = %q, want text/event-stream", response.Header().Get("Content-Type"))
	}
	for _, expected := range []string{
		"event: permissions",
		`"canChat":true`,
		`"canVote":true`,
		`"groupScopedPermission":false`,
	} {
		if !strings.Contains(response.Body.String(), expected) {
			t.Errorf("stream body %q does not contain %q", response.Body.String(), expected)
		}
	}
	if strings.Contains(response.Body.String(), "another-user") {
		t.Fatalf("stream exposed caller-supplied identity: %s", response.Body.String())
	}
}

func TestPermissionStreamReturnsUnavailableBeforeAnySnapshot(t *testing.T) {
	store := &testStore{watch: func(context.Context, string, func(Permissions) error) error {
		return errors.New("Firestore unavailable")
	}}
	endpoint := &Endpoint{Store: store}
	mux := http.NewServeMux()
	endpoint.Register(mux, testVerifier{})
	request := httptest.NewRequest(http.MethodGet, "/api/permissions/stream", nil)
	request.Header.Set("Authorization", "Bearer verified-token")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("stream status = %d, want %d: %s", response.Code, http.StatusServiceUnavailable, response.Body.String())
	}
	if contentType := response.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "application/json") {
		t.Fatalf("Content-Type = %q, want JSON error response", contentType)
	}
}

func TestPermissionStreamSurvivesServerWriteTimeout(t *testing.T) {
	updateReady := make(chan struct{})
	store := &testStore{watch: func(ctx context.Context, _ string, update func(Permissions) error) error {
		if err := update(Permissions{Permissions: map[string]bool{"canChat": true}}); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-updateReady:
		}
		if err := update(Permissions{Permissions: map[string]bool{"canChat": false}}); err != nil {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	}}
	mux := http.NewServeMux()
	(&Endpoint{Store: store}).Register(mux, testVerifier{})
	server := httptest.NewUnstartedServer(mux)
	server.Config.WriteTimeout = 100 * time.Millisecond
	server.Start()
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+streamPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer verified-token")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	scanner := bufio.NewScanner(response.Body)
	for scanner.Scan() && scanner.Text() != "" {
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("initial permission snapshot: %v", err)
	}
	timer := time.AfterFunc(200*time.Millisecond, func() { close(updateReady) })
	defer timer.Stop()
	for scanner.Scan() {
		if strings.Contains(scanner.Text(), `"canChat":false`) {
			return
		}
	}
	t.Fatalf("permission stream disconnected before updated snapshot: %v", scanner.Err())
}

func TestPermissionStreamSendsCompleteSnapshotsAfterRoleChanges(t *testing.T) {
	firstFlush := make(chan struct{})
	store := &testStore{watch: func(_ context.Context, _ string, update func(Permissions) error) error {
		if err := update(Permissions{Permissions: map[string]bool{"admin": false, "canChat": true}}); err != nil {
			return err
		}
		<-firstFlush
		if err := update(Permissions{Permissions: map[string]bool{"admin": false, "canChat": false}}); err != nil {
			return err
		}
		return context.Canceled
	}}
	endpoint := &Endpoint{Store: store}
	mux := http.NewServeMux()
	endpoint.Register(mux, testVerifier{})
	request := httptest.NewRequest(http.MethodGet, "/api/permissions/stream", nil)
	request.Header.Set("Authorization", "Bearer verified-token")
	response := &flushSignalRecorder{ResponseRecorder: httptest.NewRecorder(), firstFlush: firstFlush}
	mux.ServeHTTP(response, request)

	body := response.Body.String()
	if got := strings.Count(body, "event: permissions\n"); got != 2 {
		t.Fatalf("permission event count = %d, want initial and updated snapshots: %s", got, body)
	}
	if !strings.Contains(body, `"canChat":true`) || !strings.Contains(body, `"canChat":false`) {
		t.Fatalf("stream body does not contain both complete permission states: %s", body)
	}
}

type flushSignalRecorder struct {
	*httptest.ResponseRecorder
	firstFlush chan struct{}
	once       sync.Once
}

func (recorder *flushSignalRecorder) Flush() {
	recorder.ResponseRecorder.Flush()
	recorder.once.Do(func() { close(recorder.firstFlush) })
}

type testAdmins struct {
	allowed bool
	err     error
	uid     string
}

func (admins *testAdmins) IsGlobalAdmin(_ context.Context, uid string) (bool, error) {
	admins.uid = uid
	return admins.allowed, admins.err
}

type testGrantStore struct {
	grants map[string]map[string]bool
	actor  string
	role   string
	uid    string
	grant  bool
	err    error
}

func (store *testGrantStore) ListExplicitGrants(context.Context) (map[string]map[string]bool, error) {
	return store.grants, store.err
}

func (store *testGrantStore) SetExplicitGrant(_ context.Context, actor, role, uid string, grant bool) error {
	store.actor, store.role, store.uid, store.grant = actor, role, uid, grant
	return store.err
}

func TestAdminGrantViewRequiresGlobalAdminAndReturnsExplicitGrants(t *testing.T) {
	store := &testGrantStore{grants: map[string]map[string]bool{
		"admin":   {"verified-user": true},
		"canChat": {"member-1": true},
	}}
	admins := &testAdmins{allowed: true}
	endpoint := &Endpoint{Admins: admins, Grants: store}
	mux := http.NewServeMux()
	endpoint.Register(mux, testVerifier{})
	request := httptest.NewRequest(http.MethodGet, "/api/admin/roles", nil)
	request.Header.Set("Authorization", "Bearer verified-token")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want %d: %s", response.Code, http.StatusOK, response.Body.String())
	}
	if admins.uid != "verified-user" {
		t.Fatalf("admin check UID = %q, want verified caller", admins.uid)
	}
	var payload struct {
		Grants map[string]map[string]bool `json:"grants"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if !payload.Grants["admin"]["verified-user"] || !payload.Grants["canChat"]["member-1"] {
		t.Fatalf("explicit grants = %#v, want the supplied assignments", payload.Grants)
	}
}

func TestAdminGrantViewRejectsNonAdministrator(t *testing.T) {
	store := &testGrantStore{}
	admins := &testAdmins{}
	endpoint := &Endpoint{Admins: admins, Grants: store}
	mux := http.NewServeMux()
	endpoint.Register(mux, testVerifier{})
	request := httptest.NewRequest(http.MethodGet, "/api/admin/roles", nil)
	request.Header.Set("Authorization", "Bearer verified-token")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusForbidden {
		t.Fatalf("GET status = %d, want %d: %s", response.Code, http.StatusForbidden, response.Body.String())
	}
	if admins.uid != "verified-user" || store.grants != nil {
		t.Fatalf("unauthorised request reached grants store: checked UID=%q grants=%#v", admins.uid, store.grants)
	}
}

func TestAdminGrantMutationUsesVerifiedCallerAndMapsLastAdminConflict(t *testing.T) {
	store := &testGrantStore{err: ErrLastGlobalAdmin}
	admins := &testAdmins{allowed: true}
	endpoint := &Endpoint{Admins: admins, Grants: store}
	mux := http.NewServeMux()
	endpoint.Register(mux, testVerifier{})
	request := httptest.NewRequest(http.MethodDelete, "/api/admin/roles/admin/members/member-1", nil)
	request.Header.Set("Authorization", "Bearer verified-token")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusConflict {
		t.Fatalf("DELETE status = %d, want %d: %s", response.Code, http.StatusConflict, response.Body.String())
	}
	if store.actor != "verified-user" || store.role != "admin" || store.uid != "member-1" || store.grant {
		t.Fatalf("grant mutation = (%q, %q, %q, %v), want verified caller removal", store.actor, store.role, store.uid, store.grant)
	}
}

func TestAdminGrantMutationReportsUnavailableStore(t *testing.T) {
	store := &testGrantStore{err: errors.New("Firestore unavailable")}
	endpoint := &Endpoint{Admins: &testAdmins{allowed: true}, Grants: store}
	mux := http.NewServeMux()
	endpoint.Register(mux, testVerifier{})
	request := httptest.NewRequest(http.MethodPut, "/api/admin/roles/canChat/members/member-1", nil)
	request.Header.Set("Authorization", "Bearer verified-token")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("PUT status = %d, want %d: %s", response.Code, http.StatusServiceUnavailable, response.Body.String())
	}
}

func TestAdminGrantMutationRejectsAccountsBeingDeleted(t *testing.T) {
	store := &testGrantStore{err: deletionguard.ErrDeletionInProgress}
	endpoint := &Endpoint{Admins: &testAdmins{allowed: true}, Grants: store}
	mux := http.NewServeMux()
	endpoint.Register(mux, testVerifier{})
	request := httptest.NewRequest(http.MethodPut, "/api/admin/roles/canChat/members/member-1", nil)
	request.Header.Set("Authorization", "Bearer verified-token")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "account_deletion_in_progress") {
		t.Fatalf("PUT response = %d %q, want 409 account_deletion_in_progress", response.Code, response.Body.String())
	}
}
