package testemail

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"cellar/pkg/cellar"
	durableemail "durable_email"
	"last_orders/internal/lastorders/components/notificationprofile"
	"last_orders/internal/lastorders/components/ratelimit"

	"last_orders/internal/lastorders/components/apirequest"
	"last_orders/internal/lastorders/components/firebaseauth"
	"last_orders/internal/lastorders/httpjson"

	"github.com/google/uuid"
)

type Outcome string

const (
	OutcomePending        Outcome = "pending"
	OutcomeAccepted       Outcome = "accepted"
	OutcomeSuppressed     Outcome = "suppressed"
	OutcomeMissingAddress Outcome = "missing_address"
	OutcomeRateLimited    Outcome = "rate_limited"
	OutcomeRefused        Outcome = "refused"
	OutcomeFailed         Outcome = "failed"
	OutcomeUnknown        Outcome = "unknown"
)

type Service interface {
	Admit(context.Context, string, string) (Outcome, error)
	Lookup(context.Context, string, string) (Outcome, error)
}

type Endpoint struct {
	Service Service
}

type ProfileReader interface {
	Preferences(context.Context, string) (notificationprofile.UserPreferences, error)
}

type OutcomeStore interface {
	AdmitTestOutcome(context.Context, durableemail.SendRequest, string) error
	QueryProgress(context.Context, durableemail.ProgressFilter) ([]durableemail.ProgressRow, error)
}

type ServiceImpl struct {
	Runtime  *cellar.Cellar
	Profiles ProfileReader
	Store    OutcomeStore
	Tokens   ratelimit.TokenSource
}

const (
	testEmailSenderEmail = "ampubnight@contable.co.uk"
	testEmailSenderName  = "ampubnight notification emails"
	testEmailSubject     = "Pub Night Picker test email"
	testEmailBody        = "This is a test email from Pub Night Picker, requested from the Diagnostics page.\nIf you are reading this, notification emails are reaching you.\n"
)

func (service *ServiceImpl) Admit(ctx context.Context, userID, requestID string) (Outcome, error) {
	preferences, err := service.Profiles.Preferences(ctx, userID)
	if err != nil {
		return "", err
	}
	address := strings.TrimSpace(preferences.NotificationEmail)
	if address == "" {
		address = strings.TrimSpace(preferences.Email)
	}
	token := "test-email:" + userID + ":" + requestID
	request := durableemail.SendRequest{
		IdempotencyToken: token,
		SenderEmail:      testEmailSenderEmail,
		SenderName:       testEmailSenderName,
		Subject:          testEmailSubject,
		Text:             testEmailBody,
		Recipients:       []durableemail.SendRecipient{{UserID: userID, Email: address}},
	}
	if address == "" {
		if err := service.Store.AdmitTestOutcome(ctx, request, durableemail.StateMissingAddress); err != nil {
			return "", err
		}
		return OutcomeMissingAddress, nil
	}
	if service.Tokens != nil {
		if wait := service.Tokens.Acquire(); wait != 0 {
			if err := service.Store.AdmitTestOutcome(ctx, request, durableemail.StateRateLimited); err != nil {
				return "", err
			}
			return OutcomeRateLimited, nil
		}
	}
	if service.Runtime == nil {
		return "", fmt.Errorf("test email runtime is unavailable")
	}
	if _, err := service.Runtime.AddSequence(durableemail.NewSendSequence(request)...); err != nil {
		return "", err
	}
	return OutcomePending, nil
}

func (service *ServiceImpl) Lookup(ctx context.Context, userID, requestID string) (Outcome, error) {
	token := "test-email:" + userID + ":" + requestID
	rows, err := service.Store.QueryProgress(ctx, durableemail.ProgressFilter{
		UserID: userID, IdempotencyToken: token, Limit: 1,
	})
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return OutcomeUnknown, nil
	}
	switch rows[0].State {
	case durableemail.StatePending:
		return OutcomePending, nil
	case durableemail.StateAccepted:
		if strings.HasPrefix(rows[0].PMUID, "suppressed:") {
			return OutcomeSuppressed, nil
		}
		return OutcomeAccepted, nil
	case durableemail.StateMissingAddress:
		return OutcomeMissingAddress, nil
	case durableemail.StateRateLimited:
		return OutcomeRateLimited, nil
	case durableemail.StateRefused:
		return OutcomeRefused, nil
	case durableemail.StateHardBounced:
		return OutcomeFailed, nil
	case durableemail.StateRecovery, durableemail.StateRecoveryWaiting, durableemail.StateUnknown:
		return OutcomeUnknown, nil
	default:
		return OutcomeUnknown, nil
	}
}

func (endpoint *Endpoint) Register(mux *http.ServeMux, auth firebaseauth.Verifier) {
	authenticated := func(handler http.Handler) http.Handler {
		return firebaseauth.Middleware(auth, handler)
	}
	mux.Handle("POST /api/diagnostics/email", authenticated(endpoint))
	mux.Handle("GET /api/diagnostics/email/{request_id}", authenticated(endpoint))
}

func (endpoint *Endpoint) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok || principal.UID == "" {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	if endpoint.Service == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "test_email_unavailable", "Test email diagnostics are temporarily unavailable.")
		return
	}

	switch r.Method {
	case http.MethodPost:
		requestID, valid := apirequest.ReadRequestID(w, r)
		if !valid {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		outcome, err := endpoint.Service.Admit(ctx, principal.UID, requestID)
		if err != nil {
			firebaseauth.WriteError(w, http.StatusServiceUnavailable, "test_email_unavailable", "Test email diagnostics are temporarily unavailable.")
			return
		}
		writeOutcome(w, http.StatusAccepted, requestID, outcome)
	case http.MethodGet:
		requestID := strings.TrimPrefix(r.URL.Path, "/api/diagnostics/email/")
		parsed, err := uuid.Parse(requestID)
		if err != nil || parsed.String() != requestID {
			firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "request_id must be a canonical UUID.")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		outcome, err := endpoint.Service.Lookup(ctx, principal.UID, requestID)
		if err != nil {
			firebaseauth.WriteError(w, http.StatusServiceUnavailable, "test_email_unavailable", "Test email diagnostics are temporarily unavailable.")
			return
		}
		writeOutcome(w, http.StatusOK, requestID, outcome)
	default:
		w.Header().Set("Allow", "POST, GET")
		firebaseauth.WriteError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST or GET is required.")
	}
}

func writeOutcome(w http.ResponseWriter, status int, requestID string, outcome Outcome) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	httpjson.WriteJSON(w, http.StatusOK, struct {
		Status    Outcome `json:"status"`
		RequestID string  `json:"request_id"`
	}{outcome, requestID})
}
