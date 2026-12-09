package testemail

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"last_orders/internal/lastorders/components/firebaseauth"
)

type fakeService struct {
	admittedOutcome Outcome
	lookupOutcome   Outcome
	admitUID        string
	admitRequestID  string
	lookupUID       string
	lookupRequestID string
}

func (s *fakeService) Admit(_ context.Context, userID, requestID string) (Outcome, error) {
	s.admitUID = userID
	s.admitRequestID = requestID
	return s.admittedOutcome, nil
}

func (s *fakeService) Lookup(_ context.Context, userID, requestID string) (Outcome, error) {
	s.lookupUID = userID
	s.lookupRequestID = requestID
	return s.lookupOutcome, nil
}

type fakeVerifier struct {
	uid string
}

func (v fakeVerifier) Verify(context.Context, string) (firebaseauth.Principal, error) {
	return firebaseauth.Principal{UID: v.uid}, nil
}

func serveAuthenticated(endpoint http.Handler, method, path, body, uid string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer test-token")
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	response := httptest.NewRecorder()
	firebaseauth.Middleware(fakeVerifier{uid: uid}, endpoint).ServeHTTP(response, request)
	return response
}

func TestEndpointAdmitsStableRequestAndReportsOwnership(t *testing.T) {
	service := &fakeService{admittedOutcome: OutcomePending, lookupOutcome: OutcomeAccepted}
	endpoint := &Endpoint{Service: service}

	response := serveAuthenticated(endpoint, http.MethodPost, "/api/diagnostics/email", `{"request_id":"bca1207e-0519-4512-b9b5-c1b8a1d6fd00"}`, "u1")

	if response.Code != http.StatusAccepted {
		t.Fatalf("admission status = %d, want %d", response.Code, http.StatusAccepted)
	}
	if service.admitUID != "u1" || service.admitRequestID != "bca1207e-0519-4512-b9b5-c1b8a1d6fd00" {
		t.Fatalf("admission = uid %q request %q", service.admitUID, service.admitRequestID)
	}
	if !strings.Contains(response.Body.String(), `"status":"pending"`) {
		t.Fatalf("admission body = %s", response.Body.String())
	}

	lookupResponse := serveAuthenticated(endpoint, http.MethodGet, "/api/diagnostics/email/bca1207e-0519-4512-b9b5-c1b8a1d6fd00", "", "u1")

	if lookupResponse.Code != http.StatusOK {
		t.Fatalf("lookup status = %d, want %d", lookupResponse.Code, http.StatusOK)
	}
	if service.lookupUID != "u1" || service.lookupRequestID != "bca1207e-0519-4512-b9b5-c1b8a1d6fd00" {
		t.Fatalf("lookup = uid %q request %q", service.lookupUID, service.lookupRequestID)
	}
	if !strings.Contains(lookupResponse.Body.String(), `"status":"accepted"`) {
		t.Fatalf("lookup body = %s", lookupResponse.Body.String())
	}
}

func TestEndpointRejectsMalformedAdmissionID(t *testing.T) {
	endpoint := &Endpoint{Service: &fakeService{admittedOutcome: OutcomePending}}
	response := serveAuthenticated(endpoint, http.MethodPost, "/api/diagnostics/email", `{"request_id":"not-a-uuid"}`, "u1")

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}
