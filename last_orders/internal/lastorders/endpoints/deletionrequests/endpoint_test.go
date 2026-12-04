package deletionrequests

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"last_orders/internal/lastorders/components/firebaseauth"
)

type testVerifier struct {
	uid      string
	authTime time.Time
}

func (v testVerifier) Verify(context.Context, string) (firebaseauth.Principal, error) {
	uid := v.uid
	if uid == "" {
		uid = "owner"
	}
	return firebaseauth.Principal{UID: uid, AuthTime: v.authTime}, nil
}

type testStore struct {
	created   Request
	request   Request
	createErr error
	admin     bool
}

func (s *testStore) CreateRequest(_ context.Context, requesterUID, targetUID string) (Request, error) {
	if s.createErr != nil {
		return Request{}, s.createErr
	}
	s.created = Request{ID: "request-1", TargetUID: targetUID, RequestedByUID: requesterUID, Status: "pending"}
	return s.created, nil
}

func (s *testStore) GetRequest(context.Context, string) (Request, bool, error) {
	return s.request, s.request.ID != "", nil
}

func (s *testStore) IsGlobalAdmin(context.Context, string) (bool, error) { return s.admin, nil }

func TestSelfDeletionRequestRequiresFreshVerifiedAuthentication(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	store := &testStore{}
	endpoint := &Endpoint{Store: store, Auth: testVerifier{authTime: now.Add(-time.Minute)}, Now: func() time.Time { return now }}
	mux := http.NewServeMux()
	endpoint.Register(mux)
	request := httptest.NewRequest(http.MethodPost, "/api/deletion-requests", strings.NewReader(`{"target_uid":"owner"}`))
	request.Header.Set("Authorization", "Bearer verified")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusAccepted {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	if store.created.TargetUID != "owner" || store.created.RequestedByUID != "owner" || store.created.Status != "pending" {
		t.Fatalf("created request=%+v", store.created)
	}
	if !strings.Contains(response.Body.String(), `"request_id":"request-1"`) || !strings.Contains(response.Body.String(), `"status":"pending"`) {
		t.Fatalf("unexpected response: %s", response.Body)
	}
}

func TestSelfDeletionRequestRejectsStaleAuthentication(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	store := &testStore{}
	endpoint := &Endpoint{Store: store, Auth: testVerifier{authTime: now.Add(-6 * time.Minute)}, Now: func() time.Time { return now }}
	mux := http.NewServeMux()
	endpoint.Register(mux)
	request := httptest.NewRequest(http.MethodPost, "/api/deletion-requests", strings.NewReader(`{"target_uid":"owner"}`))
	request.Header.Set("Authorization", "Bearer verified")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden || !strings.Contains(response.Body.String(), `"recent_auth_required"`) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	if store.created.ID != "" {
		t.Fatalf("stale authentication created a request: %+v", store.created)
	}
}

func TestDeletionStatusAuthorisesOwnerAndRestrictsFailureDetail(t *testing.T) {
	request := Request{
		ID: "request-1", TargetUID: "owner", RequestedByUID: "requester", Status: "auth_delete_failed",
		CreatedAt: time.Date(2026, 12, 4, 11, 0, 0, 0, time.UTC), LastError: "private provider detail",
	}
	for _, test := range []struct {
		name       string
		uid        string
		admin      bool
		wantStatus int
		wantDetail bool
	}{
		{name: "target can observe terminal status", uid: "owner", wantStatus: http.StatusOK},
		{name: "requester cannot see internal detail", uid: "requester", wantStatus: http.StatusOK},
		{name: "administrator requester can inspect failure", uid: "admin", admin: true, wantStatus: http.StatusOK, wantDetail: true},
		{name: "global administrator can inspect failure", uid: "reviewer", admin: true, wantStatus: http.StatusOK, wantDetail: true},
		{name: "unrelated user is denied", uid: "outsider", wantStatus: http.StatusForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := &testStore{request: request, admin: test.admin}
			endpoint := &Endpoint{Store: store, Auth: testVerifier{uid: test.uid}}
			mux := http.NewServeMux()
			endpoint.Register(mux)
			httpRequest := httptest.NewRequest(http.MethodGet, "/api/deletion-requests/request-1", nil)
			httpRequest.Header.Set("Authorization", "Bearer verified")
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, httpRequest)
			if response.Code != test.wantStatus {
				t.Fatalf("status=%d body=%s, want %d", response.Code, response.Body, test.wantStatus)
			}
			containsDetail := strings.Contains(response.Body.String(), "private provider detail")
			if containsDetail != test.wantDetail {
				t.Fatalf("failure detail visible=%t, want %t: %s", containsDetail, test.wantDetail, response.Body)
			}
		})
	}
}
