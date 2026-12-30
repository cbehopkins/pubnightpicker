package accountdata

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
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
	public             map[string]map[string]any
	private            map[string]map[string]any
	globalAdmins       map[string]bool
	publicPatches      map[string]map[string]any
	privatePatches     map[string]map[string]any
	publicReadResults  []profileReadResult
	privateReadResults []profileReadResult
	mutedMeetChanges   []mutedMeetChange
	pushRegistrations  []PushEndpointRegistration
	pushDeactivations  []string
	endpointErr        error
	patchErr           error
	ensureErr          error
	ensureCalls        int
	publicStream       PublicProfileStream
	publicStreams      []PublicProfileStream
}

type profileReadResult struct {
	data   map[string]any
	exists bool
	err    error
}

type mutedMeetChange struct {
	uid    string
	meetID string
	muted  bool
}

type testPublicProfileStream struct {
	initial []UserRecord
	batches [][]PublicProfileChange
	index   int
}

func (s *testPublicProfileStream) Initial() ([]UserRecord, error) {
	return s.initial, nil
}

func (s *testPublicProfileStream) Next() ([]PublicProfileChange, error) {
	if s.index == len(s.batches) {
		return nil, io.EOF
	}
	batch := s.batches[s.index]
	s.index++
	return batch, nil
}

func (*testPublicProfileStream) Stop() {}

func (r *testRepository) ReadPublic(_ context.Context, uid string) (map[string]any, bool, error) {
	if len(r.publicReadResults) > 0 {
		result := r.publicReadResults[0]
		r.publicReadResults = r.publicReadResults[1:]
		return result.data, result.exists, result.err
	}
	value, exists := r.public[uid]
	return value, exists, nil
}

func (r *testRepository) ReadPrivate(_ context.Context, uid string) (map[string]any, bool, error) {
	if len(r.privateReadResults) > 0 {
		result := r.privateReadResults[0]
		r.privateReadResults = r.privateReadResults[1:]
		return result.data, result.exists, result.err
	}
	value, exists := r.private[uid]
	return value, exists, nil
}

func (r *testRepository) IsGlobalAdmin(_ context.Context, uid string) (bool, error) {
	return r.globalAdmins[uid], nil
}

func (r *testRepository) EnsureProfiles(_ context.Context, uid string, private, public map[string]any) error {
	r.ensureCalls++
	if r.ensureErr != nil {
		return r.ensureErr
	}
	if _, exists := r.private[uid]; !exists {
		r.private[uid] = private
	}
	if _, exists := r.public[uid]; !exists {
		r.public[uid] = public
	}
	return nil
}

func (r *testRepository) WatchPublicProfiles(context.Context) (PublicProfileStream, error) {
	if len(r.publicStreams) > 0 {
		stream := r.publicStreams[0]
		r.publicStreams = r.publicStreams[1:]
		return stream, nil
	}
	return r.publicStream, nil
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

func (r *testRepository) ChangeMutedMeet(_ context.Context, uid, meetID string, muted bool) error {
	r.mutedMeetChanges = append(r.mutedMeetChanges, mutedMeetChange{uid: uid, meetID: meetID, muted: muted})
	return nil
}

func (r *testRepository) RegisterPushEndpoint(_ context.Context, uid string, registration PushEndpointRegistration) (string, error) {
	if r.endpointErr != nil {
		return "", r.endpointErr
	}
	r.pushRegistrations = append(r.pushRegistrations, registration)
	return "ep_1234abcd", nil
}

func (r *testRepository) DeactivatePushEndpoint(_ context.Context, uid, endpointID string) error {
	if r.endpointErr != nil {
		return r.endpointErr
	}
	r.pushDeactivations = append(r.pushDeactivations, uid+":"+endpointID)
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

func TestDecodeObjectRejectsNull(t *testing.T) {
	request := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader("null"))
	got, err := decodeObject(request)
	if err == nil {
		t.Fatalf("decodeObject(null) error = nil, want non-nil")
	}
	if got != nil {
		t.Errorf("decodeObject(null) = %v, want nil", got)
	}
}

func TestDecodeObjectRejectsMultipleValues(t *testing.T) {
	request := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(`{"name":"First"} {"name":"Second"}`))
	got, err := decodeObject(request)
	if err == nil {
		t.Fatalf("decodeObject with multiple values error = nil, want non-nil")
	}
	if got != nil {
		t.Errorf("decodeObject with multiple values = %v, want nil", got)
	}
}

func TestDecodeObjectRejectsEmptyAndMalformedInput(t *testing.T) {
	for _, test := range []struct {
		name string
		body string
	}{
		{name: "empty object", body: "{}"},
		{name: "malformed input", body: `{"name":`},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(test.body))
			got, err := decodeObject(request)
			if err == nil {
				t.Fatalf("decodeObject(%q) error = nil, want non-nil", test.body)
			}
			if got != nil {
				t.Errorf("decodeObject(%q) = %v, want nil", test.body, got)
			}
		})
	}
}

func TestProfilePatchRejectsMalformedJSONBodies(t *testing.T) {
	for _, test := range []struct {
		name string
		body string
	}{
		{name: "null", body: "null"},
		{name: "multiple values", body: `{"name":"First"} {"name":"Second"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := &testRepository{
				public:       map[string]map[string]any{"owner": {"name": "Owner"}},
				private:      map[string]map[string]any{},
				globalAdmins: map[string]bool{},
			}
			endpoint := &Endpoint{Repository: repository, Auth: testAuthVerifier{}}
			mux := http.NewServeMux()
			endpoint.Register(mux)
			request := httptest.NewRequest(http.MethodPatch, "/api/users/owner/public-profile", strings.NewReader(test.body))
			request.Header.Set("Authorization", "Bearer owner")
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)

			if response.Code != http.StatusBadRequest {
				t.Fatalf("TestProfilePatchRejectsMalformedJSONBodies(PATCH body=%q) status = %d, response = %q, want %d", test.body, response.Code, response.Body.String(), http.StatusBadRequest)
			}
			var body struct {
				Error struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatalf("TestProfilePatchRejectsMalformedJSONBodies(PATCH body=%q) json.Unmarshal(response=%q) error = %v, want nil", test.body, response.Body.String(), err)
			}
			if body.Error.Code != "malformed_write" || body.Error.Message != "request body must be a JSON object" {
				t.Errorf("TestProfilePatchRejectsMalformedJSONBodies(PATCH body=%q) error response = %+v, want code=%q and message=%q", test.body, body.Error, "malformed_write", "request body must be a JSON object")
			}
			if repository.publicPatches["owner"] != nil {
				t.Errorf("TestProfilePatchRejectsMalformedJSONBodies(PATCH body=%q) public patches = %v, want none", test.body, repository.publicPatches["owner"])
			}
		})
	}
}

func TestProfileInitialisationCreatesOnlyMissingDocuments(t *testing.T) {
	for _, test := range []struct {
		name        string
		public      map[string]map[string]any
		private     map[string]map[string]any
		wantPublic  map[string]any
		wantPrivate map[string]any
	}{
		{
			name:   "creates both missing profiles",
			public: map[string]map[string]any{}, private: map[string]map[string]any{},
			wantPublic:  map[string]any{"name": "New User", "photoUrl": "https://example.test/photo", "customPhotoUrl": "", "votesVisible": true},
			wantPrivate: map[string]any{"email": "new@example.test", "authProvider": "google"},
		},
		{
			name:   "preserves existing public profile",
			public: map[string]map[string]any{"owner": {"name": "Existing", "votesVisible": false}}, private: map[string]map[string]any{},
			wantPublic:  map[string]any{"name": "Existing", "votesVisible": false},
			wantPrivate: map[string]any{"email": "new@example.test", "authProvider": "google"},
		},
		{
			name:   "preserves existing private profile",
			public: map[string]map[string]any{}, private: map[string]map[string]any{"owner": {"notificationEmail": "saved@example.test"}},
			wantPublic:  map[string]any{"name": "New User", "photoUrl": "https://example.test/photo", "customPhotoUrl": "", "votesVisible": true},
			wantPrivate: map[string]any{"notificationEmail": "saved@example.test"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := &testRepository{public: test.public, private: test.private, globalAdmins: map[string]bool{}}
			endpoint := &Endpoint{Repository: repository, Auth: testAuthVerifier{}}
			mux := http.NewServeMux()
			endpoint.Register(mux)
			request := httptest.NewRequest(http.MethodPost, "/api/users/owner/profile", strings.NewReader(`{"name":"New User","email":"new@example.test","authProvider":"google","photoUrl":"https://example.test/photo"}`))
			request.Header.Set("Authorization", "Bearer owner")
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			if response.Code != http.StatusNoContent {
				t.Fatalf("status=%d body=%s", response.Code, response.Body)
			}
			if repository.ensureCalls != 1 {
				t.Fatalf("EnsureProfiles calls=%d, want 1", repository.ensureCalls)
			}
			if got := repository.public["owner"]; !equalFields(got, test.wantPublic) {
				t.Fatalf("public profile=%v, want %v", got, test.wantPublic)
			}
			if got := repository.private["owner"]; !equalFields(got, test.wantPrivate) {
				t.Fatalf("private profile=%v, want %v", got, test.wantPrivate)
			}
		})
	}
}

func TestProfileInitialisationRejectsOtherUsersAndDeletion(t *testing.T) {
	for _, test := range []struct {
		name       string
		caller     string
		ensureErr  error
		wantStatus int
	}{
		{name: "other user", caller: "other", wantStatus: http.StatusForbidden},
		{name: "deletion in progress", caller: "owner", ensureErr: deletionguard.ErrDeletionInProgress, wantStatus: http.StatusConflict},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := &testRepository{public: map[string]map[string]any{}, private: map[string]map[string]any{}, globalAdmins: map[string]bool{}, ensureErr: test.ensureErr}
			endpoint := &Endpoint{Repository: repository, Auth: testAuthVerifier{}}
			mux := http.NewServeMux()
			endpoint.Register(mux)
			request := httptest.NewRequest(http.MethodPost, "/api/users/owner/profile", strings.NewReader(`{"name":"Owner","email":null,"authProvider":"local","photoUrl":null}`))
			request.Header.Set("Authorization", "Bearer "+test.caller)
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("status=%d body=%s, want %d", response.Code, response.Body, test.wantStatus)
			}
			if test.caller != "owner" && repository.ensureCalls != 0 {
				t.Fatalf("unauthorised request called EnsureProfiles %d times", repository.ensureCalls)
			}
		})
	}
}

func TestPublicProfileStreamSnapshotsChangesAndRecovers(t *testing.T) {
	first := &testPublicProfileStream{
		initial: []UserRecord{{UID: "user-a", Fields: map[string]any{"name": "Before", "votesVisible": true, "email": "private@example.test", "auth": "secret"}}},
		batches: [][]PublicProfileChange{{
			{Kind: "modified", Record: UserRecord{UID: "user-a", Fields: map[string]any{"name": "Updated", "email": "private@example.test"}}},
			{Kind: "removed", Record: UserRecord{UID: "user-b"}},
		}},
	}
	second := &testPublicProfileStream{
		initial: []UserRecord{{UID: "user-a", Fields: map[string]any{"name": "Updated", "votesVisible": false}}},
	}
	repository := &testRepository{public: map[string]map[string]any{}, private: map[string]map[string]any{}, globalAdmins: map[string]bool{}}
	repository.publicStreams = []PublicProfileStream{first, second}
	endpoint := &Endpoint{Repository: repository, Auth: testAuthVerifier{}}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	request := httptest.NewRequest(http.MethodGet, "/api/users/public-profiles/stream", nil)
	request.Header.Set("Authorization", "Bearer viewer")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("stream status=%d body=%s", response.Code, response.Body)
	}
	body := response.Body.String()
	for _, expected := range []string{
		"event: snapshot", `"name":"Before"`, `"uid":"user-a"`,
		"event: upsert", `"name":"Updated"`, "event: remove", `"uid":"user-b"`,
	} {
		if !strings.Contains(body, expected) {
			t.Fatalf("stream body missing %q: %s", expected, body)
		}
	}
	if strings.Contains(body, "private@example.test") || strings.Contains(body, "secret") {
		t.Fatalf("stream exposed non-public profile fields: %s", body)
	}

	request = httptest.NewRequest(http.MethodGet, "/api/users/public-profiles/stream", nil)
	request.Header.Set("Authorization", "Bearer viewer")
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"votesVisible":false`) {
		t.Fatalf("reconnected stream status=%d body=%s", response.Code, response.Body)
	}
}

func equalFields(left, right map[string]any) bool {
	if len(left) != len(right) {
		return false
	}
	for key, value := range left {
		if right[key] != value {
			return false
		}
	}
	return true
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
		public: map[string]map[string]any{},
		private: map[string]map[string]any{"owner": {
			"notificationEmail": "private@example.com", "notificationEmailEnabled": true, "name": "Do not expose",
			"pushPreferences": map[string]any{"globalChat": true, "endpoint": "https://secret.example.test", "p256dh": "private-key", "auth": "private-auth"},
		}},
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
	if !contains(body, `"globalChat":true`) || contains(body, "secret.example.test") || contains(body, "private-key") || contains(body, "private-auth") {
		t.Fatalf("private profile did not project safe push preferences: %s", body)
	}
}

func TestPublicProfileOwnerPatch(t *testing.T) {
	repository := &testRepository{
		public:       map[string]map[string]any{"owner": {"name": "Old", "votesVisible": true}},
		private:      map[string]map[string]any{},
		globalAdmins: map[string]bool{},
		publicReadResults: []profileReadResult{
			{data: map[string]any{"name": "Old", "votesVisible": true}, exists: true},
			{data: map[string]any{"name": "New", "votesVisible": true}, exists: true},
		},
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
	if !strings.Contains(response.Body.String(), `"name":"New"`) {
		t.Fatalf("TestPublicProfileOwnerPatch(PATCH body=%q) response = %q, want JSON containing %q", `{"name":"New"}`, response.Body.String(), `"name":"New"`)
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

func TestPublicProfilePatchReadBackErrorReturnsNoContentAndLogs(t *testing.T) {
	readError := errors.New("read-back unavailable")
	repository := &testRepository{
		publicReadResults: []profileReadResult{
			{data: map[string]any{"name": "Old"}, exists: true},
			{err: readError},
		},
		public:       map[string]map[string]any{},
		private:      map[string]map[string]any{},
		globalAdmins: map[string]bool{},
	}
	var logs bytes.Buffer
	endpoint := &Endpoint{
		Repository: repository,
		Auth:       testAuthVerifier{},
		Logger:     slog.New(slog.NewJSONHandler(&logs, nil)),
	}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	request := httptest.NewRequest(http.MethodPatch, "/api/users/owner/public-profile", strings.NewReader(`{"name":"New"}`))
	request.Header.Set("Authorization", "Bearer owner")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusNoContent || response.Body.Len() != 0 {
		t.Fatalf("TestPublicProfilePatchReadBackErrorReturnsNoContentAndLogs(PATCH body=%q) response = (%d, %q), want (%d, %q)", `{"name":"New"}`, response.Code, response.Body.String(), http.StatusNoContent, "")
	}
	for _, want := range []string{"public profile read-back failed", `"err":"read-back unavailable"`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("TestPublicProfilePatchReadBackErrorReturnsNoContentAndLogs(PATCH body=%q) logs = %q, want substring %q", `{"name":"New"}`, logs.String(), want)
		}
	}
}

func TestPrivateProfilePatchReadBackErrorReturnsNoContentAndLogs(t *testing.T) {
	readError := errors.New("read-back unavailable")
	repository := &testRepository{
		privateReadResults: []profileReadResult{
			{data: map[string]any{"notificationEmail": "old@example.test"}, exists: true},
			{err: readError},
		},
		public:       map[string]map[string]any{},
		private:      map[string]map[string]any{},
		globalAdmins: map[string]bool{},
	}
	var logs bytes.Buffer
	endpoint := &Endpoint{
		Repository: repository,
		Auth:       testAuthVerifier{},
		Logger:     slog.New(slog.NewJSONHandler(&logs, nil)),
	}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	request := httptest.NewRequest(http.MethodPatch, "/api/users/owner/private-profile", strings.NewReader(`{"notificationEmail":"new@example.test"}`))
	request.Header.Set("Authorization", "Bearer owner")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusNoContent || response.Body.Len() != 0 {
		t.Fatalf("TestPrivateProfilePatchReadBackErrorReturnsNoContentAndLogs(PATCH body=%q) response = (%d, %q), want (%d, %q)", `{"notificationEmail":"new@example.test"}`, response.Code, response.Body.String(), http.StatusNoContent, "")
	}
	for _, want := range []string{"private profile read-back failed", `"err":"read-back unavailable"`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("TestPrivateProfilePatchReadBackErrorReturnsNoContentAndLogs(PATCH body=%q) logs = %q, want substring %q", `{"notificationEmail":"new@example.test"}`, logs.String(), want)
		}
	}
}

func TestProfilePatchMissingReadBackReturnsNoContentAndLogs(t *testing.T) {
	for _, test := range []struct {
		name               string
		path               string
		body               string
		publicReadResults  []profileReadResult
		privateReadResults []profileReadResult
		wantLog            string
	}{
		{
			name: "public profile",
			path: "/api/users/owner/public-profile",
			body: `{"name":"New"}`,
			publicReadResults: []profileReadResult{
				{data: map[string]any{"name": "Old"}, exists: true},
				{exists: false},
			},
			wantLog: "public profile missing after update",
		},
		{
			name: "private profile",
			path: "/api/users/owner/private-profile",
			body: `{"notificationEmail":"new@example.test"}`,
			privateReadResults: []profileReadResult{
				{data: map[string]any{"notificationEmail": "old@example.test"}, exists: true},
				{exists: false},
			},
			wantLog: "private profile missing after update",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := &testRepository{
				public:            map[string]map[string]any{},
				private:           map[string]map[string]any{},
				globalAdmins:      map[string]bool{},
				publicReadResults: test.publicReadResults, privateReadResults: test.privateReadResults,
			}
			var logs bytes.Buffer
			endpoint := &Endpoint{
				Repository: repository,
				Auth:       testAuthVerifier{},
				Logger:     slog.New(slog.NewJSONHandler(&logs, nil)),
			}
			mux := http.NewServeMux()
			endpoint.Register(mux)

			request := httptest.NewRequest(http.MethodPatch, test.path, strings.NewReader(test.body))
			request.Header.Set("Authorization", "Bearer owner")
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)

			if response.Code != http.StatusNoContent || response.Body.Len() != 0 {
				t.Fatalf("TestProfilePatchMissingReadBackReturnsNoContentAndLogs(PATCH %s body=%q) response = (%d, %q), want (%d, %q)", test.path, test.body, response.Code, response.Body.String(), http.StatusNoContent, "")
			}
			if !strings.Contains(logs.String(), test.wantLog) {
				t.Errorf("TestProfilePatchMissingReadBackReturnsNoContentAndLogs(PATCH %s body=%q) logs = %q, want substring %q", test.path, test.body, logs.String(), test.wantLog)
			}
		})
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
		privateReadResults: []profileReadResult{
			{data: map[string]any{"notificationEmail": "old@example.com", "notificationEmailEnabled": true}, exists: true},
			{data: map[string]any{"notificationEmail": "new@example.com", "notificationEmailEnabled": true, "pushPreferences": map[string]any{"pollOpens": true, "globalChat": true}}, exists: true},
		},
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
	if !strings.Contains(response.Body.String(), `"notificationEmail":"new@example.com"`) || !strings.Contains(response.Body.String(), `"globalChat":true`) {
		t.Fatalf("TestPrivateProfileOwnerPartialPatch(PATCH body=%q) response = %q, want updated notification email and globalChat", `{"notificationEmail":"new@example.com","pushPreferences":{"globalChat":true}}`, response.Body.String())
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

func TestOwnerCanChangeMeetChatMuteThroughAuthenticatedAPI(t *testing.T) {
	repository := &testRepository{
		public:       map[string]map[string]any{},
		private:      map[string]map[string]any{"owner": {}, "target": {}},
		globalAdmins: map[string]bool{"admin": true},
	}
	endpoint := &Endpoint{Repository: repository, Auth: testAuthVerifier{}}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	request := httptest.NewRequest(http.MethodPut, "/api/users/owner/push-preferences/muted-meets/meet-1", nil)
	request.Header.Set("Authorization", "Bearer owner")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusNoContent {
		t.Fatalf("status=%d body=%s, want %d", response.Code, response.Body, http.StatusNoContent)
	}
	if len(repository.mutedMeetChanges) != 1 || repository.mutedMeetChanges[0] != (mutedMeetChange{uid: "owner", meetID: "meet-1", muted: true}) {
		t.Fatalf("muted meet changes=%+v", repository.mutedMeetChanges)
	}

	request = httptest.NewRequest(http.MethodDelete, "/api/users/target/push-preferences/muted-meets/meet-1", nil)
	request.Header.Set("Authorization", "Bearer admin")
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent || repository.mutedMeetChanges[1] != (mutedMeetChange{uid: "target", meetID: "meet-1", muted: false}) {
		t.Fatalf("admin unmute status=%d changes=%+v body=%s", response.Code, repository.mutedMeetChanges, response.Body)
	}

	request = httptest.NewRequest(http.MethodPut, "/api/users/target/push-preferences/muted-meets/meet-2", nil)
	request.Header.Set("Authorization", "Bearer other")
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("unrelated caller status=%d body=%s, want %d", response.Code, response.Body, http.StatusForbidden)
	}
}

func TestBrowserPushEndpointLifecycleIsOwnerScopedAndDoesNotReturnSecrets(t *testing.T) {
	repository := &testRepository{
		public:       map[string]map[string]any{},
		private:      map[string]map[string]any{"owner": {}, "target": {}},
		globalAdmins: map[string]bool{"admin": true},
	}
	endpoint := &Endpoint{Repository: repository, Auth: testAuthVerifier{}}
	mux := http.NewServeMux()
	endpoint.Register(mux)
	privateKey, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	publicKey := privateKey.PublicKey().Bytes()
	payload, err := json.Marshal(PushEndpointRegistration{
		Endpoint:  "https://push.example.test/subscription/1",
		P256DH:    base64.RawURLEncoding.EncodeToString(publicKey),
		Auth:      base64.RawURLEncoding.EncodeToString(make([]byte, 16)),
		UserAgent: "browser", Platform: "desktop", AppVersion: "1.2.3",
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPut, "/api/users/owner/push-endpoints", strings.NewReader(string(payload)))
	request.Header.Set("Authorization", "Bearer owner")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("registration status=%d body=%s", response.Code, response.Body)
	}
	if strings.Contains(response.Body.String(), "push.example.test") || strings.Contains(response.Body.String(), "p256dh") || strings.Contains(response.Body.String(), "auth") {
		t.Fatalf("registration response exposed subscription data: %s", response.Body)
	}
	var result struct {
		EndpointID string `json:"endpoint_id"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.EndpointID == "" {
		t.Fatalf("registration response=%s err=%v", response.Body, err)
	}
	request = httptest.NewRequest(http.MethodPut, "/api/users/owner/push-endpoints", strings.NewReader(`{"endpoint":"http://push.example.test"}`))
	request.Header.Set("Authorization", "Bearer owner")
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest || len(repository.pushRegistrations) != 1 {
		t.Fatalf("invalid registration status=%d registrations=%d body=%s", response.Code, len(repository.pushRegistrations), response.Body)
	}

	request = httptest.NewRequest(http.MethodPut, "/api/users/target/push-endpoints", strings.NewReader(string(payload)))
	request.Header.Set("Authorization", "Bearer admin")
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden || len(repository.pushRegistrations) != 1 {
		t.Fatalf("administrator registration status=%d registrations=%d body=%s", response.Code, len(repository.pushRegistrations), response.Body)
	}

	request = httptest.NewRequest(http.MethodDelete, "/api/users/owner/push-endpoints/"+result.EndpointID, nil)
	request.Header.Set("Authorization", "Bearer owner")
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent || len(repository.pushDeactivations) != 1 {
		t.Fatalf("deactivation status=%d calls=%v body=%s", response.Code, repository.pushDeactivations, response.Body)
	}

	request = httptest.NewRequest(http.MethodDelete, "/api/users/target/push-endpoints/ep_1234abcd", nil)
	request.Header.Set("Authorization", "Bearer admin")
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("administrator endpoint deactivation status=%d body=%s", response.Code, response.Body)
	}
}

func TestDeactivatePushEndpointIDLengths(t *testing.T) {
	for _, test := range []struct {
		endpointID string
		wantStatus int
	}{
		{"ep_0", http.StatusNoContent},
		{"ep_1", http.StatusNoContent},
		{"ep_ab", http.StatusNoContent},
		{"ep_abc", http.StatusNoContent},
		{"ep_abcd", http.StatusNoContent},
		{"ep_abcde", http.StatusNoContent},
		{"ep_abcdef", http.StatusNoContent},
		{"ep_abcdef1", http.StatusNoContent},
		{"ep_abcdef12", http.StatusNoContent},
		{"ep_", http.StatusBadRequest},
		{"ep_abcdef123", http.StatusBadRequest},
		{"ep_abcdeg", http.StatusBadRequest},
		{"ep_+1", http.StatusBadRequest},
		{"ep_-1", http.StatusBadRequest},
		{"ep_0x1", http.StatusBadRequest},
		{"other_1234abcd", http.StatusBadRequest},
	} {
		t.Run(test.endpointID, func(t *testing.T) {
			repository := &testRepository{}
			endpoint := &Endpoint{Repository: repository, Auth: testAuthVerifier{}}
			mux := http.NewServeMux()
			endpoint.Register(mux)
			request := httptest.NewRequest(http.MethodDelete, "/api/users/owner/push-endpoints/"+test.endpointID, nil)
			request.Header.Set("Authorization", "Bearer owner")
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("status=%d body=%s, want %d", response.Code, response.Body, test.wantStatus)
			}
			if test.wantStatus == http.StatusNoContent {
				if len(repository.pushDeactivations) != 1 || repository.pushDeactivations[0] != "owner:"+test.endpointID {
					t.Fatalf("deactivations=%v, want owner:%s", repository.pushDeactivations, test.endpointID)
				}
			} else if len(repository.pushDeactivations) != 0 {
				t.Fatalf("invalid endpoint reached repository: %v", repository.pushDeactivations)
			}
		})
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

type failingJSONWriter struct {
	header http.Header
	status int
}

func (writer *failingJSONWriter) Header() http.Header {
	return writer.header
}

func (writer *failingJSONWriter) WriteHeader(status int) {
	writer.status = status
}

func (writer *failingJSONWriter) Write([]byte) (int, error) {
	return 0, errors.New("connection reset")
}

func TestWriteJSONHandlesEncodingAndWriteFailures(t *testing.T) {
	t.Run("encoding failure precedes commitment", func(t *testing.T) {
		response := httptest.NewRecorder()
		writeJSON(response, http.StatusOK, map[string]any{"unsupported": make(chan int)})
		if response.Code != http.StatusInternalServerError {
			t.Fatalf("status=%d, want %d", response.Code, http.StatusInternalServerError)
		}
		if strings.Contains(response.Body.String(), "unsupported") {
			t.Fatalf("encoding error exposed response content: %s", response.Body)
		}
	})

	t.Run("write failure is observed after commitment", func(t *testing.T) {
		response := &failingJSONWriter{header: make(http.Header)}
		writeJSON(response, http.StatusOK, map[string]string{"status": "ok"})
		if response.status != http.StatusOK {
			t.Fatalf("status=%d, want %d", response.status, http.StatusOK)
		}
	})
}
