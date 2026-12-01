package accountcleanup

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"last_orders/internal/lastorders/components/firebaseauth"
)

type cleanerStub struct {
	uid    string
	result Result
	err    error
}

func (c *cleanerStub) RemoveUser(_ context.Context, uid string) (Result, error) {
	c.uid = uid
	return c.result, c.err
}

type verifierStub struct{}

func (verifierStub) Verify(context.Context, string) (firebaseauth.Principal, error) {
	return firebaseauth.Principal{UID: "current-user"}, nil
}

type rejectingVerifierStub struct{}

func (rejectingVerifierStub) Verify(context.Context, string) (firebaseauth.Principal, error) {
	return firebaseauth.Principal{}, firebaseauth.ErrUnauthenticated
}

func TestCleanupUsesVerifiedPrincipalAndReturnsCountOnly(t *testing.T) {
	cleaner := &cleanerStub{result: Result{UpdatedDocuments: 2}}
	endpoint := &Endpoint{Cleaner: cleaner, Auth: verifierStub{}}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	request := httptest.NewRequest(http.MethodPost, "/api/account/votes/cleanup", nil)
	request.Header.Set("Authorization", "Bearer valid")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if cleaner.uid != "current-user" {
		t.Fatalf("cleaned uid=%q, want verified principal", cleaner.uid)
	}
	if response.Body.String() != "{\"updatedDocuments\":2}\n" {
		t.Fatalf("body=%s, want count-only response", response.Body.String())
	}
}

func TestAttendanceCleanupUsesVerifiedPrincipal(t *testing.T) {
	cleaner := &cleanerStub{result: Result{UpdatedDocuments: 3}}
	endpoint := &Endpoint{AttendanceCleaner: cleaner, Auth: verifierStub{}}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	request := httptest.NewRequest(http.MethodPost, "/api/account/attendance/cleanup", nil)
	request.Header.Set("Authorization", "Bearer valid")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusOK || cleaner.uid != "current-user" || response.Body.String() != "{\"updatedDocuments\":3}\n" {
		t.Fatalf("status=%d uid=%q body=%s", response.Code, cleaner.uid, response.Body.String())
	}
}

func TestMessageCleanupUsesVerifiedPrincipalWithoutChatPermission(t *testing.T) {
	cleaner := &cleanerStub{result: Result{UpdatedDocuments: 2}}
	endpoint := &Endpoint{MessageCleaner: cleaner, Auth: verifierStub{}}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	request := httptest.NewRequest(http.MethodPost, "/api/account/messages/cleanup?target_uid=other-user", nil)
	request.Header.Set("Authorization", "Bearer valid")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if cleaner.uid != "current-user" {
		t.Fatalf("cleaned uid=%q, want verified principal", cleaner.uid)
	}
	if response.Body.String() != "{\"updatedDocuments\":2}\n" {
		t.Fatalf("body=%s, want count-only response", response.Body.String())
	}
	if got := response.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control=%q, want no-store", got)
	}
}

func TestMessageCleanupFailureIsReportedWithoutSuccess(t *testing.T) {
	cleaner := &cleanerStub{result: Result{UpdatedDocuments: 1}, err: context.DeadlineExceeded}
	endpoint := &Endpoint{MessageCleaner: cleaner, Auth: verifierStub{}}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	request := httptest.NewRequest(http.MethodPost, "/api/account/messages/cleanup", nil)
	request.Header.Set("Authorization", "Bearer valid")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if got := response.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control=%q, want no-store", got)
	}
	if !strings.Contains(response.Body.String(), "cleanup_failed") {
		t.Fatalf("body=%s, want cleanup_failed", response.Body.String())
	}
	if strings.Contains(response.Body.String(), "updatedDocuments") {
		t.Fatalf("body=%s, partial count must not be reported as success", response.Body.String())
	}
}

func TestMessageCleanupRequiresAuthentication(t *testing.T) {
	cleaner := &cleanerStub{}
	endpoint := &Endpoint{MessageCleaner: cleaner, Auth: rejectingVerifierStub{}}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	request := httptest.NewRequest(http.MethodPost, "/api/account/messages/cleanup", nil)
	request.Header.Set("Authorization", "Bearer invalid")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if cleaner.uid != "" {
		t.Fatalf("cleaner uid=%q, cleanup ran without authentication", cleaner.uid)
	}
}

func TestMessageCleanupUnavailableIsReported(t *testing.T) {
	endpoint := &Endpoint{Auth: verifierStub{}}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	request := httptest.NewRequest(http.MethodPost, "/api/account/messages/cleanup", nil)
	request.Header.Set("Authorization", "Bearer valid")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), "cleanup_unavailable") {
		t.Fatalf("body=%s, want cleanup_unavailable", response.Body.String())
	}
}
