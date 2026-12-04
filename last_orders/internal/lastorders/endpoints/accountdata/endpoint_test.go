package accountdata

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"last_orders/internal/lastorders/components/deletionguard"
	"last_orders/internal/lastorders/components/firebaseauth"
)

type testAuthVerifier struct{}

func (testAuthVerifier) Verify(_ context.Context, token string) (firebaseauth.Principal, error) {
	if token == "" {
		return firebaseauth.Principal{}, firebaseauth.ErrUnauthenticated
	}
	return firebaseauth.Principal{UID: token}, nil
}

type testRepository struct {
	public         map[string]map[string]any
	private        map[string]map[string]any
	globalAdmins   map[string]bool
	publicPatches  map[string]map[string]any
	privatePatches map[string]map[string]any
	patchErr       error
}

func (r *testRepository) ReadPublic(_ context.Context, uid string) (map[string]any, bool, error) {
	value, exists := r.public[uid]
	return value, exists, nil
}

func (r *testRepository) ReadPrivate(_ context.Context, uid string) (map[string]any, bool, error) {
	value, exists := r.private[uid]
	return value, exists, nil
}

func (r *testRepository) IsGlobalAdmin(_ context.Context, uid string) (bool, error) {
	return r.globalAdmins[uid], nil
}

func (r *testRepository) PatchPublic(_ context.Context, uid string, fields map[string]any) error {
	if r.patchErr != nil {
		return r.patchErr
	}
	if r.publicPatches == nil {
		r.publicPatches = make(map[string]map[string]any)
	}
	r.publicPatches[uid] = fields
	return nil
}
func (r *testRepository) PatchPrivate(_ context.Context, uid string, fields map[string]any) error {
	if r.patchErr != nil {
		return r.patchErr
	}
	if r.privatePatches == nil {
		r.privatePatches = make(map[string]map[string]any)
	}
	r.privatePatches[uid] = fields
	return nil
}

func TestProfilePatchReportsDeletionGuardConflict(t *testing.T) {
	repository := &testRepository{
		public:       map[string]map[string]any{"owner": {"name": "Owner"}},
		private:      map[string]map[string]any{},
		globalAdmins: map[string]bool{},
		patchErr:     deletionguard.ErrDeletionInProgress,
	}
	endpoint := &Endpoint{Repository: repository, Auth: testAuthVerifier{}}
	mux := http.NewServeMux()
	endpoint.Register(mux)
	request := httptest.NewRequest(http.MethodPatch, "/api/users/owner/public-profile", strings.NewReader(`{"name":"Updated"}`))
	request.Header.Set("Authorization", "Bearer owner")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), `"account_deletion_in_progress"`) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
}
func (r *testRepository) ListUsers(context.Context) ([]UserRecord, error) {
	records := make(map[string]map[string]any)
	for uid, fields := range r.private {
		records[uid] = fields
	}
	for uid, fields := range r.public {
		if records[uid] == nil {
			records[uid] = make(map[string]any)
		}
		for field, value := range fields {
			records[uid][field] = value
		}
	}
	result := make([]UserRecord, 0, len(records))
	for uid, fields := range records {
		result = append(result, UserRecord{UID: uid, Fields: fields})
	}
	return result, nil
}

func TestPublicProfileOwnerGet(t *testing.T) {
	repository := &testRepository{
		public:       map[string]map[string]any{"owner": {"name": "Owner", "votesVisible": true, "email": "private@example.com"}},
		private:      map[string]map[string]any{},
		globalAdmins: map[string]bool{},
	}
	endpoint := &Endpoint{Repository: repository, Auth: testAuthVerifier{}}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	request := httptest.NewRequest(http.MethodGet, "/api/users/owner/public-profile", nil)
	request.Header.Set("Authorization", "Bearer owner")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	body := response.Body.String()
	if body == "" || contains(body, "private@example.com") {
		t.Fatalf("public profile leaked private data: %s", body)
	}
	if !contains(body, `"name":"Owner"`) {
		t.Fatalf("public profile missing name: %s", body)
	}
}

func TestPrivateProfileOwnerGet(t *testing.T) {
	repository := &testRepository{
		public:       map[string]map[string]any{},
		private:      map[string]map[string]any{"owner": {"notificationEmail": "private@example.com", "notificationEmailEnabled": true, "name": "Do not expose"}},
		globalAdmins: map[string]bool{},
	}
	endpoint := &Endpoint{Repository: repository, Auth: testAuthVerifier{}}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	request := httptest.NewRequest(http.MethodGet, "/api/users/owner/private-profile", nil)
	request.Header.Set("Authorization", "Bearer owner")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	body := response.Body.String()
	if !contains(body, "private@example.com") {
		t.Fatalf("private profile missing allowed field: %s", body)
	}
	if contains(body, "Do not expose") {
		t.Fatalf("private profile exposed unrelated field: %s", body)
	}
}

func TestPublicProfileOwnerPatch(t *testing.T) {
	repository := &testRepository{
		public:       map[string]map[string]any{"owner": {"name": "Old", "votesVisible": true}},
		private:      map[string]map[string]any{},
		globalAdmins: map[string]bool{},
	}
	endpoint := &Endpoint{Repository: repository, Auth: testAuthVerifier{}}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	request := httptest.NewRequest(http.MethodPatch, "/api/users/owner/public-profile", strings.NewReader(`{"name":"New"}`))
	request.Header.Set("Authorization", "Bearer owner")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	patch := repository.publicPatches["owner"]
	if len(patch) != 1 || patch["name"] != "New" {
		t.Fatalf("patch=%v, want only name", patch)
	}

	request = httptest.NewRequest(http.MethodPatch, "/api/users/owner/public-profile", strings.NewReader(`{"email":"bad"}`))
	request.Header.Set("Authorization", "Bearer owner")
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("unsupported status=%d body=%s", response.Code, response.Body)
	}
}

func TestPrivateAndAdminAuthorizationMatrix(t *testing.T) {
	repository := &testRepository{
		public:       map[string]map[string]any{"owner": {"name": "Owner", "secret_public": "no"}, "target": {"name": "Target"}},
		private:      map[string]map[string]any{"owner": {"email": "owner@example.com", "secret_private": "no"}, "target": {"email": "target@example.com"}},
		globalAdmins: map[string]bool{"global": true},
	}
	endpoint := &Endpoint{Repository: repository, Auth: testAuthVerifier{}}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	for _, test := range []struct {
		name, caller, path string
		want               int
	}{
		{"group admin cannot read private", "group", "/api/users/target/private-profile", http.StatusForbidden},
		{"global admin reads private", "global", "/api/users/target/private-profile", http.StatusOK},
		{"missing private document", "missing", "/api/users/missing/private-profile", http.StatusNotFound},
		{"public read is authenticated", "other", "/api/users/target/public-profile", http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, test.path, nil)
			request.Header.Set("Authorization", "Bearer "+test.caller)
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			if response.Code != test.want {
				t.Fatalf("status=%d body=%s, want %d", response.Code, response.Body, test.want)
			}
		})
	}

	request := httptest.NewRequest(http.MethodGet, "/api/admin/users", nil)
	request.Header.Set("Authorization", "Bearer group")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("group admin list status=%d body=%s", response.Code, response.Body)
	}

	request = httptest.NewRequest(http.MethodGet, "/api/admin/users", nil)
	request.Header.Set("Authorization", "Bearer global")
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("global admin list status=%d body=%s", response.Code, response.Body)
	}
	body := response.Body.String()
	if contains(body, "secret_private") || contains(body, "secret_public") || !contains(body, `"email":"owner@example.com"`) {
		t.Fatalf("admin list allowlist failure: %s", body)
	}
}

func TestPrivateProfileOwnerPartialPatch(t *testing.T) {
	repository := &testRepository{
		public:       map[string]map[string]any{},
		private:      map[string]map[string]any{"owner": {"notificationEmail": "old@example.com", "notificationEmailEnabled": true, "pushPreferences": map[string]any{"pollOpens": true, "globalChat": false}}},
		globalAdmins: map[string]bool{},
	}
	endpoint := &Endpoint{Repository: repository, Auth: testAuthVerifier{}}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	request := httptest.NewRequest(http.MethodPatch, "/api/users/owner/private-profile", strings.NewReader(`{"notificationEmail":"new@example.com","pushPreferences":{"globalChat":true}}`))
	request.Header.Set("Authorization", "Bearer owner")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	patch := repository.privatePatches["owner"]
	if patch["notificationEmail"] != "new@example.com" || patch["pushPreferences.globalChat"] != true {
		t.Fatalf("patch=%v", patch)
	}
	if len(patch) != 2 {
		t.Fatalf("omitted private fields were not preserved: %v", patch)
	}

	request = httptest.NewRequest(http.MethodPatch, "/api/users/owner/private-profile", strings.NewReader(`{"pushPreferences":{"unknown":true}}`))
	request.Header.Set("Authorization", "Bearer owner")
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("unsupported private status=%d body=%s", response.Code, response.Body)
	}
}

func TestPrivateProfileEmailPreferencePatchAuthorization(t *testing.T) {
	for _, test := range []struct {
		name, caller, target string
		wantStatus           int
	}{
		{"owner can unsubscribe self", "owner", "owner", http.StatusOK},
		{"global admin can edit another user's preference", "global", "target", http.StatusOK},
		{"another user cannot edit preference", "other", "target", http.StatusForbidden},
		{"signed-out caller cannot edit preference", "", "target", http.StatusUnauthorized},
		{"missing private profile is reported", "missing", "missing", http.StatusNotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := &testRepository{
				public:       map[string]map[string]any{},
				private:      map[string]map[string]any{"owner": {}, "target": {}},
				globalAdmins: map[string]bool{"global": true},
			}
			endpoint := &Endpoint{Repository: repository, Auth: testAuthVerifier{}}
			mux := http.NewServeMux()
			endpoint.Register(mux)

			request := httptest.NewRequest(http.MethodPatch,
				"/api/users/"+test.target+"/private-profile",
				strings.NewReader(`{"notificationEmailEnabled":false}`),
			)
			if test.caller != "" {
				request.Header.Set("Authorization", "Bearer "+test.caller)
			}
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("status=%d body=%s, want %d", response.Code, response.Body, test.wantStatus)
			}

			patch := repository.privatePatches[test.target]
			if test.wantStatus == http.StatusOK {
				if len(patch) != 1 || patch["notificationEmailEnabled"] != false {
					t.Fatalf("patch=%v, want notificationEmailEnabled=false only", patch)
				}
				return
			}
			if patch != nil {
				t.Fatalf("unauthorized or missing profile was patched: %v", patch)
			}
		})
	}
}

func TestPrivateProfileEmailPreferencePatchValidation(t *testing.T) {
	for _, test := range []struct {
		name, body string
	}{
		{"notification address must be a string", `{"notificationEmail":false}`},
		{"personal email setting must be a boolean", `{"notificationEmailEnabled":"false"}`},
		{"poll-open email setting must be a boolean", `{"openPollEmailEnabled":0}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := &testRepository{
				public:       map[string]map[string]any{},
				private:      map[string]map[string]any{"owner": {}},
				globalAdmins: map[string]bool{},
			}
			endpoint := &Endpoint{Repository: repository, Auth: testAuthVerifier{}}
			mux := http.NewServeMux()
			endpoint.Register(mux)

			request := httptest.NewRequest(http.MethodPatch,
				"/api/users/owner/private-profile",
				strings.NewReader(test.body),
			)
			request.Header.Set("Authorization", "Bearer owner")
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s, want %d", response.Code, response.Body, http.StatusBadRequest)
			}
			if repository.privatePatches["owner"] != nil {
				t.Fatalf("invalid preference was patched: %v", repository.privatePatches["owner"])
			}
		})
	}
}

func contains(value, substring string) bool {
	for i := 0; i+len(substring) <= len(value); i++ {
		if value[i:i+len(substring)] == substring {
			return true
		}
	}
	return false
}
