package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"last_orders/internal/lastorders/components/firebaseauth"
)

type endpointTestVerifier struct{}

func (endpointTestVerifier) Verify(context.Context, string) (firebaseauth.Principal, error) {
	return firebaseauth.Principal{UID: "caller"}, nil
}

type endpointTestAuthorizer struct{}

func (endpointTestAuthorizer) CanWrite(context.Context, string, string) (bool, error) {
	return true, nil
}

type endpointTestStore struct {
	deleted bool
}

func (s *endpointTestStore) Inspect(context.Context, string, string, string) (string, error) {
	return "caller", nil
}

func (s *endpointTestStore) Delete(context.Context, string, string, string) error {
	s.deleted = true
	return nil
}

func (s *endpointTestStore) MeetExists(context.Context, string) (bool, error) {
	return true, nil
}

func TestDeleteOwnGlobalMessage(t *testing.T) {
	store := &endpointTestStore{}
	endpoint := &Endpoint{Auth: endpointTestVerifier{}, Authorizer: endpointTestAuthorizer{}, Store: store}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	request := httptest.NewRequest(http.MethodDelete, "/api/chat/global/main/messages/message-1", nil)
	request.Header.Set("Authorization", "Bearer valid")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusNoContent {
		t.Fatalf("status=%d body=%s, want HTTP 204", response.Code, response.Body)
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control=%q, want no-store", response.Header().Get("Cache-Control"))
	}
	if !store.deleted {
		t.Fatal("own message was not deleted")
	}
}

type endpointTableAuthorizer struct {
	permissions map[string]bool
	err         error
}

func (a endpointTableAuthorizer) CanWrite(_ context.Context, _, permission string) (bool, error) {
	if a.err != nil {
		return false, a.err
	}
	return a.permissions[permission], nil
}

type endpointTableStore struct {
	author      string
	inspectErr  error
	meetExists  bool
	meetErr     error
	deleteErr   error
	deleted     bool
	deletedScope string
}

func (s *endpointTableStore) Inspect(context.Context, string, string, string) (string, error) {
	return s.author, s.inspectErr
}

func (s *endpointTableStore) Delete(_ context.Context, scopeType, scopeID, _ string) error {
	if s.deleteErr != nil {
		return s.deleteErr
	}
	s.deleted = true
	s.deletedScope = scopeType + "/" + scopeID
	return nil
}

func (s *endpointTableStore) MeetExists(context.Context, string) (bool, error) {
	return s.meetExists, s.meetErr
}

func TestDeleteAuthorizationAndResourceCases(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		auth       bool
		permissions map[string]bool
		author     string
		inspectErr error
		meetExists bool
		want       int
		wantDelete bool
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
			store := &endpointTableStore{author: test.author, inspectErr: test.inspectErr, meetExists: test.meetExists}
			authorizer := endpointTableAuthorizer{permissions: test.permissions}
			endpoint := &Endpoint{Authorizer: authorizer, Store: store}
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
