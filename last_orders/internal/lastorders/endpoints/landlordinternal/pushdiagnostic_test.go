package landlordinternal

import (
	"context"
	"net/http/httptest"
	"testing"

	"last_orders/internal/lastorders/endpoints/pushdiagnostic"
)

type diagnosticService struct {
	userID    string
	requestID string
}

func (service *diagnosticService) SendDiagnostic(_ context.Context, userID, requestID string) (pushdiagnostic.Outcome, error) {
	service.userID = userID
	service.requestID = requestID
	return pushdiagnostic.OutcomeSuppressed, nil
}

func TestPushDiagnosticInternalCallRequiresServiceTokenAndPreservesOutcome(t *testing.T) {
	service := &diagnosticService{}
	server := httptest.NewServer(PushDiagnosticHandler{Sender: service, Token: "internal-service-secret"})
	defer server.Close()
	client := &PushDiagnosticClient{BaseURL: server.URL, Token: "internal-service-secret"}
	requestID := "f64af2e4-659e-4e51-95ec-55b327d1f87b"

	outcome, err := client.SendDiagnostic(context.Background(), "verified-admin", requestID)
	if err != nil {
		t.Fatal(err)
	}
	if outcome != pushdiagnostic.OutcomeSuppressed {
		t.Fatalf("outcome = %q, want %q", outcome, pushdiagnostic.OutcomeSuppressed)
	}
	if service.userID != "verified-admin" || service.requestID != requestID {
		t.Fatalf("service identity = (%q, %q), want verified caller and request ID", service.userID, service.requestID)
	}
}

func TestPushDiagnosticInternalCallRejectsInvalidServiceToken(t *testing.T) {
	service := &diagnosticService{}
	server := httptest.NewServer(PushDiagnosticHandler{Sender: service, Token: "expected-secret"})
	defer server.Close()
	client := &PushDiagnosticClient{BaseURL: server.URL, Token: "wrong-secret"}
	if _, err := client.SendDiagnostic(context.Background(), "verified-admin", "f64af2e4-659e-4e51-95ec-55b327d1f87b"); err == nil {
		t.Fatal("internal call with an invalid service token succeeded")
	}
	if service.userID != "" {
		t.Fatal("invalid service token reached the diagnostic service")
	}
}
