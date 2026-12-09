package pushdiagnostic

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"last_orders/internal/lastorders/components/firebaseauth"
)

type testVerifier struct{}

func (testVerifier) Verify(context.Context, string) (firebaseauth.Principal, error) {
	return firebaseauth.Principal{UID: "verified-admin"}, nil
}

type testAdmins bool

func (admins testAdmins) IsGlobalAdmin(context.Context, string) (bool, error) {
	return bool(admins), nil
}

type testSender struct {
	userID    string
	requestID string
	calls     int
	outcome   Outcome
	err       error
}

func (sender *testSender) SendDiagnostic(_ context.Context, userID, requestID string) (Outcome, error) {
	sender.userID = userID
	sender.requestID = requestID
	sender.calls++
	outcome := sender.outcome
	if outcome == "" {
		outcome = OutcomeAccepted
	}
	return outcome, sender.err
}

func TestPushDiagnosticReportsDistinctOutcomesAndUnavailableFailures(t *testing.T) {
	for _, test := range []struct {
		name       string
		outcome    Outcome
		err        error
		wantStatus int
		wantBody   string
	}{
		{name: "accepted", outcome: OutcomeAccepted, wantStatus: http.StatusOK, wantBody: `{"status":"accepted"}`},
		{name: "suppressed", outcome: OutcomeSuppressed, wantStatus: http.StatusOK, wantBody: `{"status":"suppressed"}`},
		{name: "no eligible endpoint", outcome: OutcomeNoEndpoints, wantStatus: http.StatusOK, wantBody: `{"status":"no_endpoints"}`},
		{name: "provider failure", err: context.DeadlineExceeded, wantStatus: http.StatusServiceUnavailable, wantBody: `"code":"push_unavailable"`},
		{name: "unknown outcome", outcome: "displayed", wantStatus: http.StatusServiceUnavailable, wantBody: `"code":"push_unavailable"`},
	} {
		t.Run(test.name, func(t *testing.T) {
			sender := &testSender{outcome: test.outcome, err: test.err}
			endpoint := &Endpoint{Admins: testAdmins(true), Sender: sender}
			mux := http.NewServeMux()
			endpoint.Register(mux, testVerifier{})
			request := httptest.NewRequest(http.MethodPost, "/api/diagnostics/push", strings.NewReader(`{"request_id":"f64af2e4-659e-4e51-95ec-55b327d1f87b"}`))
			request.Header.Set("Authorization", "Bearer verified-token")
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d: %s", response.Code, test.wantStatus, response.Body.String())
			}
			if !strings.Contains(response.Body.String(), test.wantBody) {
				t.Fatalf("body = %q, want it to contain %q", response.Body.String(), test.wantBody)
			}
			if test.wantStatus == http.StatusOK && strings.Contains(response.Body.String(), "displayed") {
				t.Fatal("response claims browser display")
			}
		})
	}
}

func TestPushDiagnosticRequiresAdminAndTargetsVerifiedCaller(t *testing.T) {
	for _, test := range []struct {
		name       string
		admin      bool
		wantStatus int
		wantCalls  int
	}{
		{name: "non-admin", admin: false, wantStatus: http.StatusForbidden},
		{name: "global administrator", admin: true, wantStatus: http.StatusOK, wantCalls: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			sender := &testSender{}
			endpoint := &Endpoint{Admins: testAdmins(test.admin), Sender: sender}
			mux := http.NewServeMux()
			endpoint.Register(mux, testVerifier{})

			requestID := "f64af2e4-659e-4e51-95ec-55b327d1f87b"
			request := httptest.NewRequest(http.MethodPost, "/api/diagnostics/push", strings.NewReader(`{"request_id":"`+requestID+`"}`))
			request.Header.Set("Authorization", "Bearer verified-token")
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d: %s", response.Code, test.wantStatus, response.Body.String())
			}
			if sender.calls != test.wantCalls {
				t.Fatalf("sender calls = %d, want %d", sender.calls, test.wantCalls)
			}
			if test.admin {
				if sender.userID != "verified-admin" || sender.requestID != requestID {
					t.Fatalf("send identity = (%q, %q), want verified caller and request ID", sender.userID, sender.requestID)
				}
				var result struct {
					Status Outcome `json:"status"`
				}
				if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
					t.Fatal(err)
				}
				if result.Status != OutcomeAccepted {
					t.Fatalf("status result = %q, want %q", result.Status, OutcomeAccepted)
				}
				for _, secretField := range []string{"endpoint", "p256dh", "auth"} {
					if strings.Contains(response.Body.String(), `"`+secretField+`"`) {
						t.Fatalf("response exposes subscription field %q: %s", secretField, response.Body.String())
					}
				}
			}
		})
	}
}

func TestPushDiagnosticRejectsCallerSuppliedTarget(t *testing.T) {
	sender := &testSender{}
	endpoint := &Endpoint{Admins: testAdmins(true), Sender: sender}
	mux := http.NewServeMux()
	endpoint.Register(mux, testVerifier{})
	request := httptest.NewRequest(http.MethodPost, "/api/diagnostics/push", strings.NewReader(`{"request_id":"f64af2e4-659e-4e51-95ec-55b327d1f87b","user_id":"victim"}`))
	request.Header.Set("Authorization", "Bearer verified-token")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusBadRequest, response.Body.String())
	}
	if sender.calls != 0 {
		t.Fatalf("sender calls = %d, want 0", sender.calls)
	}
}

func TestPushDiagnosticRequiresAuthentication(t *testing.T) {
	sender := &testSender{}
	endpoint := &Endpoint{Admins: testAdmins(true), Sender: sender}
	mux := http.NewServeMux()
	endpoint.Register(mux, testVerifier{})
	request := httptest.NewRequest(http.MethodPost, "/api/diagnostics/push", strings.NewReader(`{"request_id":"f64af2e4-659e-4e51-95ec-55b327d1f87b"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusUnauthorized, response.Body.String())
	}
	if sender.calls != 0 {
		t.Fatalf("sender calls = %d, want 0", sender.calls)
	}
}
