package landlordinternal

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"last_orders/internal/lastorders/endpoints/pushdiagnostic"
	"last_orders/internal/lastorders/httpjson"

	"github.com/google/uuid"
)

const PushDiagnosticPath = "/internal/v1/push-diagnostic"

type PushDiagnosticSender interface {
	SendDiagnostic(context.Context, string, string) (pushdiagnostic.Outcome, error)
}

type PushDiagnosticHandler struct {
	Sender PushDiagnosticSender
	Token  string
}

type PushDiagnosticClient struct {
	BaseURL string
	Token   string
	Client  *http.Client
}

type pushDiagnosticRequest struct {
	UserID    string `json:"user_id"`
	RequestID string `json:"request_id"`
}

type pushDiagnosticResponse struct {
	Status pushdiagnostic.Outcome `json:"status"`
}

func (handler PushDiagnosticHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	authorization := strings.TrimSpace(r.Header.Get("Authorization"))
	if handler.Token == "" || !strings.HasPrefix(authorization, "Bearer ") || subtle.ConstantTimeCompare([]byte(strings.TrimPrefix(authorization, "Bearer ")), []byte(handler.Token)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request pushDiagnosticRequest
	if err := decoder.Decode(&request); err != nil || strings.TrimSpace(request.UserID) == "" || !validRequestID(request.RequestID) {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	if handler.Sender == nil {
		http.Error(w, "push diagnostic unavailable", http.StatusServiceUnavailable)
		return
	}
	outcome, err := handler.Sender.SendDiagnostic(r.Context(), request.UserID, request.RequestID)
	if err != nil {
		http.Error(w, "push diagnostic unavailable", http.StatusServiceUnavailable)
		return
	}
	switch outcome {
	case pushdiagnostic.OutcomeAccepted, pushdiagnostic.OutcomeSuppressed, pushdiagnostic.OutcomeNoEndpoints:
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		httpjson.WriteJSON(w, http.StatusOK, pushDiagnosticResponse{Status: outcome})
	default:
		http.Error(w, "push diagnostic unavailable", http.StatusServiceUnavailable)
	}
}

func (client *PushDiagnosticClient) SendDiagnostic(ctx context.Context, userID, requestID string) (pushdiagnostic.Outcome, error) {
	if strings.TrimSpace(userID) == "" || !validRequestID(requestID) {
		return "", fmt.Errorf("push diagnostic request identity is invalid")
	}
	if client.Token == "" {
		return "", fmt.Errorf("landlord internal API token is required")
	}
	body, err := json.Marshal(pushDiagnosticRequest{UserID: userID, RequestID: requestID})
	if err != nil {
		return "", fmt.Errorf("encode Landlord push diagnostic request: %w", err)
	}
	base := strings.TrimRight(client.BaseURL, "/")
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, base+PushDiagnosticPath, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("build Landlord push diagnostic request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+client.Token)
	httpClient := client.Client
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 65 * time.Second}
	}
	response, err := httpClient.Do(request)
	if err != nil {
		return "", fmt.Errorf("call Landlord push diagnostic: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return "", fmt.Errorf("landlord push diagnostic returned %s", response.Status)
	}
	var result pushDiagnosticResponse
	if err := json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&result); err != nil {
		return "", fmt.Errorf("decode Landlord push diagnostic response: %w", err)
	}
	switch result.Status {
	case pushdiagnostic.OutcomeAccepted, pushdiagnostic.OutcomeSuppressed, pushdiagnostic.OutcomeNoEndpoints:
		return result.Status, nil
	default:
		return "", fmt.Errorf("landlord returned an unknown push diagnostic outcome")
	}
}

func validRequestID(value string) bool {
	parsed, err := uuid.Parse(value)
	return err == nil && parsed.String() == value
}
