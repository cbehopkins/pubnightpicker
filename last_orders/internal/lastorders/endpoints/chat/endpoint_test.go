package chat

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"last_orders/internal/lastorders/components/chatcache"
	"last_orders/internal/lastorders/components/deletionguard"
	"last_orders/internal/lastorders/components/firebaseauth"
	"last_orders/internal/lastorders/components/sse"
)

type testVerifier struct{}

func (testVerifier) Verify(_ context.Context, token string) (firebaseauth.Principal, error) {
	if token != "valid" {
		return firebaseauth.Principal{}, firebaseauth.ErrUnauthenticated
	}
	return firebaseauth.Principal{UID: "verified-user"}, nil
}

type testAuthorizer struct {
	allowed bool
}

func (a testAuthorizer) CanPost(context.Context, string) (bool, error) {
	return a.allowed, nil
}

type testProfiles struct {
	name  string
	found bool
}

func (p testProfiles) PublicName(context.Context, string) (string, bool, error) {
	return p.name, p.found, nil
}

type testWriter struct {
	input   CreateInput
	message Message
	err     error
}

func (w *testWriter) Create(_ context.Context, input CreateInput) (Message, error) {
	if w.err != nil {
		return Message{}, w.err
	}
	w.input = input
	w.message = Message{
		ID:           "message-1",
		AuthorUserID: input.AuthorUserID,
		Text:         input.Text,
		DisplayName:  input.DisplayName,
		CreatedAt:    time.Date(2026, time.December, 1, 12, 30, 0, 0, time.UTC),
	}
	return w.message, nil
}

func TestPostReportsDeletionGuardConflict(t *testing.T) {
	writer := &testWriter{err: deletionguard.ErrDeletionInProgress}
	endpoint := &Endpoint{
		Auth:       testVerifier{},
		Authorizer: testAuthorizer{allowed: true},
		Profiles:   testProfiles{name: "Caller Name", found: true},
		Writer:     writer,
	}
	mux := http.NewServeMux()
	endpoint.Register(mux)
	request := httptest.NewRequest(http.MethodPost, "/api/chat/global/main/messages", strings.NewReader(`{"text":"hello"}`))
	request.Header.Set("Authorization", "Bearer valid")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), `"account_deletion_in_progress"`) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
}

type newestPageReaderStub struct{}

func (newestPageReaderStub) Newest(context.Context, string, string) ([]Message, string, int64, error) {
	return []Message{}, "", 1, nil
}

type olderPageReaderStub struct {
	messages []Message
	hasOlder bool
}

func (r olderPageReaderStub) Older(context.Context, string, string, time.Time, string) ([]Message, bool, error) {
	return r.messages, r.hasOlder, nil
}

func mustNewestCursorCodec(t *testing.T) *sse.CursorCodec {
	t.Helper()
	codec, err := sse.NewCursorCodec([]byte("test-only-chat-cursor-signing-key-32bytes"))
	if err != nil {
		t.Fatal(err)
	}
	return codec
}

type testMeetChecker struct {
	exists bool
}

func (c testMeetChecker) Exists(context.Context, string) (bool, error) {
	return c.exists, nil
}

func TestPostGlobalMessageUsesVerifiedAuthorAndProfile(t *testing.T) {
	writer := &testWriter{}
	endpoint := &Endpoint{
		Auth:       testVerifier{},
		Authorizer: testAuthorizer{allowed: true},
		Profiles:   testProfiles{name: "Caller Name", found: true},
		Writer:     writer,
	}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	request := httptest.NewRequest(http.MethodPost, "/api/chat/global/main/messages", strings.NewReader(`{"text":"hello"}`))
	request.Header.Set("Authorization", "Bearer valid")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	if got := response.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control=%q, want no-store", got)
	}
	want := `{"id":"message-1","author_user_id":"verified-user","text":"hello","display_name":"Caller Name","created_at":"2026-12-01T12:30:00Z"}`
	if got := strings.TrimSpace(response.Body.String()); got != want {
		t.Fatalf("body=%s, want %s", got, want)
	}
	if writer.message.AuthorUserID != "verified-user" {
		t.Fatalf("stored author=%q, want verified principal", writer.message.AuthorUserID)
	}
}

func TestPostMeetMessageMapsToStoredEventScope(t *testing.T) {
	writer := &testWriter{}
	endpoint := &Endpoint{
		Auth:       testVerifier{},
		Authorizer: testAuthorizer{allowed: true},
		Profiles:   testProfiles{name: "Caller Name", found: true},
		Meets:      testMeetChecker{exists: true},
		Writer:     writer,
	}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	request := httptest.NewRequest(http.MethodPost, "/api/chat/meet/meet-1/messages", strings.NewReader(`{"text":"meet hello"}`))
	request.Header.Set("Authorization", "Bearer valid")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	if writer.input.ScopeType != "event" || writer.input.ScopeID != "meet-1" {
		t.Fatalf("stored scope=(%q,%q), want (event,meet-1)", writer.input.ScopeType, writer.input.ScopeID)
	}
}

func TestPostRejectsInvalidScopeTextAndSpoofedIdentity(t *testing.T) {
	endpoint := &Endpoint{
		Auth: testVerifier{}, Authorizer: testAuthorizer{allowed: true},
		Profiles: testProfiles{name: "Caller Name", found: true}, Meets: testMeetChecker{exists: true}, Writer: &testWriter{},
	}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	for _, test := range []struct {
		name   string
		path   string
		body   string
		status int
	}{
		{name: "unsupported scope", path: "/api/chat/team/main/messages", body: `{"text":"hello"}`, status: http.StatusBadRequest},
		{name: "blank text", path: "/api/chat/global/main/messages", body: `{"text":"   "}`, status: http.StatusBadRequest},
		{name: "over utf8 limit", path: "/api/chat/global/main/messages", body: `{"text":"` + strings.Repeat("é", 2049) + `"}`, status: http.StatusBadRequest},
		{name: "identity spoof", path: "/api/chat/global/main/messages", body: `{"text":"hello","author_user_id":"spoofed"}`, status: http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, test.path, strings.NewReader(test.body))
			request.Header.Set("Authorization", "Bearer valid")
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatalf("status=%d body=%s, want %d", response.Code, response.Body, test.status)
			}
			if got := response.Header().Get("Cache-Control"); got != "no-store" {
				t.Fatalf("Cache-Control=%q, want no-store", got)
			}
		})
	}
}

func TestPostMissingMeetAndProfileFallbackAndFailure(t *testing.T) {
	missing := &Endpoint{Auth: testVerifier{}, Authorizer: testAuthorizer{allowed: true}, Profiles: testProfiles{name: "Caller", found: true}, Meets: testMeetChecker{exists: false}, Writer: &testWriter{}}
	missingMux := http.NewServeMux()
	missing.Register(missingMux)
	request := httptest.NewRequest(http.MethodPost, "/api/chat/meet/absent/messages", strings.NewReader(`{"text":"hello"}`))
	request.Header.Set("Authorization", "Bearer valid")
	response := httptest.NewRecorder()
	missingMux.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("missing Meet status=%d body=%s", response.Code, response.Body)
	}

	fallbackWriter := &testWriter{}
	fallback := &Endpoint{Auth: testVerifier{}, Authorizer: testAuthorizer{allowed: true}, Profiles: testProfiles{name: "", found: false}, Writer: fallbackWriter}
	fallbackMux := http.NewServeMux()
	fallback.Register(fallbackMux)
	request = httptest.NewRequest(http.MethodPost, "/api/chat/global/main/messages", strings.NewReader(`{"text":"hello"}`))
	request.Header.Set("Authorization", "Bearer valid")
	response = httptest.NewRecorder()
	fallbackMux.ServeHTTP(response, request)
	if response.Code != http.StatusCreated || fallbackWriter.input.DisplayName != fallbackDisplayName {
		t.Fatalf("fallback status=%d name=%q body=%s", response.Code, fallbackWriter.input.DisplayName, response.Body)
	}

	failing := &Endpoint{Auth: testVerifier{}, Authorizer: testAuthorizer{allowed: true}, Profiles: failingProfiles{}, Writer: &testWriter{}}
	failingMux := http.NewServeMux()
	failing.Register(failingMux)
	request = httptest.NewRequest(http.MethodPost, "/api/chat/global/main/messages", strings.NewReader(`{"text":"hello"}`))
	request.Header.Set("Authorization", "Bearer valid")
	response = httptest.NewRecorder()
	failingMux.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("profile failure status=%d body=%s", response.Code, response.Body)
	}
}

type failingProfiles struct{}

func (failingProfiles) PublicName(context.Context, string) (string, bool, error) {
	return "", false, context.DeadlineExceeded
}

func TestPostRequiresCanChat(t *testing.T) {
	endpoint := &Endpoint{
		Auth: testVerifier{}, Authorizer: testAuthorizer{allowed: false},
		Profiles: testProfiles{name: "Caller", found: true}, Writer: &testWriter{},
	}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	request := httptest.NewRequest(http.MethodPost, "/api/chat/global/main/messages", strings.NewReader(`{"text":"hello"}`))
	request.Header.Set("Authorization", "Bearer valid")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s, want 403", response.Code, response.Body)
	}
	if got := response.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control=%q, want no-store", got)
	}
}

func TestNewestPageUnavailableWithoutCacheService(t *testing.T) {
	endpoint := &Endpoint{
		Auth:        testVerifier{},
		Authorizer:  testAuthorizer{allowed: true},
		Meets:       testMeetChecker{exists: true},
		OlderReader: olderPageReaderStub{},
	}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	request := httptest.NewRequest(http.MethodGet, "/api/chat/global/main/messages", nil)
	request.Header.Set("Authorization", "Bearer valid")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d body=%s, want HTTP %d", response.Code, response.Body, http.StatusServiceUnavailable)
	}
	if strings.Contains(response.Body.String(), "invalid") {
		t.Fatalf("unexpected cache registration error: %s", response.Body.String())
	}
}

func TestNewestPageRequestUsesValidScopeAndNoStore(t *testing.T) {
	endpoint := &Endpoint{Auth: testVerifier{}, Authorizer: testAuthorizer{allowed: true}, Meets: testMeetChecker{exists: true}, PageReader: newestPageReaderStub{}, Cursors: mustNewestCursorCodec(t)}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	request := httptest.NewRequest(http.MethodGet, "/api/chat/meet/meet-1/messages", nil)
	request.Header.Set("Authorization", "Bearer valid")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	if got := response.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control=%q, want no-store", got)
	}
}

func TestNewestPageRejectsInvalidCursorAndMissingMeet(t *testing.T) {
	endpoint := &Endpoint{Auth: testVerifier{}, Authorizer: testAuthorizer{allowed: true}, Meets: testMeetChecker{exists: false}, PageReader: newestPageReaderStub{}}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	missing := httptest.NewRequest(http.MethodGet, "/api/chat/meet/absent/messages", nil)
	missing.Header.Set("Authorization", "Bearer valid")
	missingResponse := httptest.NewRecorder()
	mux.ServeHTTP(missingResponse, missing)
	if missingResponse.Code != http.StatusNotFound {
		t.Fatalf("missing Meet status=%d body=%s", missingResponse.Code, missingResponse.Body)
	}

	endpoint.Meets = testMeetChecker{exists: true}
	invalid := httptest.NewRequest(http.MethodGet, "/api/chat/global/main/messages?cursor=older-token", nil)
	invalid.Header.Set("Authorization", "Bearer valid")
	invalidResponse := httptest.NewRecorder()
	mux.ServeHTTP(invalidResponse, invalid)
	if invalidResponse.Code != http.StatusBadRequest {
		t.Fatalf("cursor status=%d body=%s", invalidResponse.Code, invalidResponse.Body)
	}
	if got := invalidResponse.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control=%q, want no-store", got)
	}
}

func TestOlderPageAcceptsScopedPaginationCursor(t *testing.T) {
	codec := mustNewestCursorCodec(t)
	position, err := json.Marshal(chatPagePosition{Timestamp: time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC), MessageID: "message-50"})
	if err != nil {
		t.Fatal(err)
	}
	cursor, err := codec.Encode(sse.CursorClaims{Stream: chatPageCursorStream, Resource: "global:main", Generation: chatPageCursorGeneration, Sequence: 0, Position: string(position)})
	if err != nil {
		t.Fatal(err)
	}
	endpoint := &Endpoint{
		Auth: testVerifier{}, Authorizer: testAuthorizer{allowed: true},
		Meets: testMeetChecker{exists: true}, PageReader: newestPageReaderStub{}, OlderReader: olderPageReaderStub{}, Cursors: codec,
	}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	request := httptest.NewRequest(http.MethodGet, "/api/chat/global/main/messages?cursor="+url.QueryEscape(cursor), nil)
	request.Header.Set("Authorization", "Bearer valid")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	if got := response.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control=%q, want no-store", got)
	}
}

func TestOlderPageRejectsCrossScopeAndStreamCursors(t *testing.T) {
	codec := mustNewestCursorCodec(t)
	position, err := json.Marshal(chatPagePosition{Timestamp: time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC), MessageID: "message-50"})
	if err != nil {
		t.Fatal(err)
	}
	crossScope, err := codec.Encode(sse.CursorClaims{Stream: chatPageCursorStream, Resource: "meet:meet-1", Generation: chatPageCursorGeneration, Sequence: 0, Position: string(position)})
	if err != nil {
		t.Fatal(err)
	}
	streamCursor, err := codec.Encode(sse.CursorClaims{Stream: "chat-v1", Resource: "global:main", Generation: "generation-1", Sequence: 1})
	if err != nil {
		t.Fatal(err)
	}

	for name, cursor := range map[string]string{"cross scope": crossScope, "stream cursor": streamCursor} {
		t.Run(name, func(t *testing.T) {
			endpoint := &Endpoint{Auth: testVerifier{}, Authorizer: testAuthorizer{allowed: true}, PageReader: newestPageReaderStub{}, OlderReader: olderPageReaderStub{}, Cursors: codec}
			mux := http.NewServeMux()
			endpoint.Register(mux)
			request := httptest.NewRequest(http.MethodGet, "/api/chat/global/main/messages?cursor="+url.QueryEscape(cursor), nil)
			request.Header.Set("Authorization", "Bearer valid")
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s", response.Code, response.Body)
			}
			if got := response.Header().Get("Cache-Control"); got != "no-store" {
				t.Fatalf("Cache-Control=%q, want no-store", got)
			}
		})
	}
}

func TestChatCapacityErrorIsStable(t *testing.T) {
	err := chatcache.ErrCapacity
	if !errors.Is(err, chatcache.ErrCapacity) {
		t.Fatal("chat capacity sentinel should be identifiable")
	}
}

func TestPostAcceptsTextAtUtf8ByteLimit(t *testing.T) {
	writer := &testWriter{}
	endpoint := &Endpoint{
		Auth: testVerifier{}, Authorizer: testAuthorizer{allowed: true},
		Profiles: testProfiles{name: "Caller", found: true}, Writer: writer,
	}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	text := strings.Repeat("é", 2048)
	body := `{"text":"` + text + `"}`
	request := httptest.NewRequest(http.MethodPost, "/api/chat/global/main/messages", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer valid")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s, want 201", response.Code, response.Body)
	}
	if len([]byte(writer.input.Text)) != 4096 {
		t.Fatalf("text bytes=%d, want 4096", len([]byte(writer.input.Text)))
	}
}

type endpointTestVerifier struct{}

func (endpointTestVerifier) Verify(context.Context, string) (firebaseauth.Principal, error) {
	return firebaseauth.Principal{UID: "caller"}, nil
}

type endpointTestAuthorizer struct {
	permissions map[string]bool
	err         error
}

func (a endpointTestAuthorizer) CanWrite(_ context.Context, _, permission string) (bool, error) {
	if a.err != nil {
		return false, a.err
	}
	return a.permissions[permission], nil
}

type endpointTestStore struct {
	author     string
	inspectErr error
	meetExists bool
	meetErr    error
	deleteErr  error
	deleted    bool
}

func (s *endpointTestStore) Inspect(context.Context, string, string, string) (string, error) {
	return s.author, s.inspectErr
}

func (s *endpointTestStore) Delete(context.Context, string, string, string) error {
	if s.deleteErr != nil {
		return s.deleteErr
	}
	s.deleted = true
	return nil
}

func (s *endpointTestStore) MeetExists(context.Context, string) (bool, error) {
	return s.meetExists, s.meetErr
}

func TestDeleteAuthorizationAndResourceCases(t *testing.T) {
	tests := []struct {
		name        string
		path        string
		auth        bool
		permissions map[string]bool
		author      string
		inspectErr  error
		meetExists  bool
		want        int
		wantDelete  bool
	}{
		{name: "authentication", path: "/api/chat/global/main/messages/message-1", want: http.StatusUnauthorized},
		{name: "chat permission", path: "/api/chat/global/main/messages/message-1", auth: true, permissions: map[string]bool{}, want: http.StatusForbidden},
		{name: "missing global message", path: "/api/chat/global/main/messages/missing", auth: true, permissions: map[string]bool{"canChat": true}, inspectErr: ErrMessageNotFound, want: http.StatusNotFound},
		{name: "cross scope message", path: "/api/chat/global/main/messages/meet-message", auth: true, permissions: map[string]bool{"canChat": true}, inspectErr: ErrMessageNotFound, want: http.StatusNotFound},
		{name: "missing Meet", path: "/api/chat/meet/missing/messages/message-1", auth: true, permissions: map[string]bool{"canChat": true}, want: http.StatusNotFound},
		{name: "Meet own message", path: "/api/chat/meet/meet-1/messages/message-1", auth: true, permissions: map[string]bool{"canChat": true}, author: "caller", meetExists: true, want: http.StatusNoContent, wantDelete: true},
		{name: "other message forbidden", path: "/api/chat/meet/meet-1/messages/message-1", auth: true, permissions: map[string]bool{"canChat": true}, author: "other", meetExists: true, want: http.StatusForbidden},
		{name: "moderator deletes other", path: "/api/chat/meet/meet-1/messages/message-1", auth: true, permissions: map[string]bool{"canChat": true, "canDeleteAnyMessage": true}, author: "other", meetExists: true, want: http.StatusNoContent, wantDelete: true},
		{name: "invalid global scope", path: "/api/chat/global/other/messages/message-1", auth: true, permissions: map[string]bool{"canChat": true}, want: http.StatusBadRequest},
		{name: "invalid scope type", path: "/api/chat/group/main/messages/message-1", auth: true, permissions: map[string]bool{"canChat": true}, want: http.StatusBadRequest},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := &endpointTestStore{author: test.author, inspectErr: test.inspectErr, meetExists: test.meetExists}
			endpoint := &Endpoint{
				Authorizer: endpointTestAuthorizer{permissions: test.permissions},
				Store:      store,
			}
			if test.auth {
				endpoint.Auth = endpointTestVerifier{}
			}
			mux := http.NewServeMux()
			endpoint.Register(mux)

			request := httptest.NewRequest(http.MethodDelete, test.path, nil)
			if test.auth {
				request.Header.Set("Authorization", "Bearer valid")
			}
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)

			if response.Code != test.want {
				t.Fatalf("status=%d body=%s, want HTTP %d", response.Code, response.Body, test.want)
			}
			if response.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("Cache-Control=%q, want no-store", response.Header().Get("Cache-Control"))
			}
			if store.deleted != test.wantDelete {
				t.Fatalf("deleted=%t, want %t", store.deleted, test.wantDelete)
			}
		})
	}
}
