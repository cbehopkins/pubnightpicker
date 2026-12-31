package pushdiagnostic

import (
	"context"
	"errors"
	"net/http"

	"cloud.google.com/go/firestore"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"last_orders/internal/lastorders/components/apirequest"
	"last_orders/internal/lastorders/components/firebaseauth"
	"last_orders/internal/lastorders/httpjson"
)

type Outcome string

const (
	OutcomeAccepted    Outcome = "accepted"
	OutcomeSuppressed  Outcome = "suppressed"
	OutcomeNoEndpoints Outcome = "no_endpoints"
)

type AdminChecker interface {
	IsGlobalAdmin(context.Context, string) (bool, error)
}

type DiagnosticSender interface {
	SendDiagnostic(context.Context, string, string) (Outcome, error)
}

type Endpoint struct {
	Admins AdminChecker
	Sender DiagnosticSender
}

func (endpoint *Endpoint) Register(mux *http.ServeMux, auth firebaseauth.Verifier) {
	mux.Handle("POST /api/diagnostics/push", firebaseauth.Middleware(auth, endpoint))
}

func (endpoint *Endpoint) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	requestID, ok := apirequest.ReadRequestID(w, r)
	if !ok {
		return
	}
	if endpoint.Admins == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Administrator authorization is temporarily unavailable.")
		return
	}
	admin, err := endpoint.Admins.IsGlobalAdmin(r.Context(), principal.UID)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Administrator authorization is temporarily unavailable.")
		return
	}
	if !admin {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "Global administrator authority is required.")
		return
	}
	if endpoint.Sender == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "push_unavailable", "Push diagnostics are temporarily unavailable.")
		return
	}
	outcome, err := endpoint.Sender.SendDiagnostic(r.Context(), principal.UID, requestID)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "push_unavailable", "Push diagnostics could not confirm a service outcome. Please try again.")
		return
	}
	switch outcome {
	case OutcomeAccepted, OutcomeSuppressed, OutcomeNoEndpoints:
		writeOutcome(w, outcome)
	default:
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "push_unavailable", "Push diagnostics could not confirm a service outcome. Please try again.")
	}
}

type FirestoreAdmins struct {
	Client *firestore.Client
}

func (admins FirestoreAdmins) IsGlobalAdmin(ctx context.Context, userID string) (bool, error) {
	if admins.Client == nil || userID == "" {
		return false, errors.New("global administrator lookup is unavailable")
	}
	document, err := admins.Client.Collection("roles").Doc("admin").Get(ctx)
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return false, nil
		}
		return false, err
	}
	value, ok := document.Data()[userID].(bool)
	return ok && value, nil
}

func writeOutcome(w http.ResponseWriter, outcome Outcome) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	httpjson.WriteJSON(w, http.StatusOK, struct {
		Status Outcome `json:"status"`
	}{Status: outcome})
}
