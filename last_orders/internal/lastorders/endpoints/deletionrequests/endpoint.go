package deletionrequests

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"last_orders/internal/lastorders/components/firebaseauth"
	"last_orders/internal/lastorders/httpjson"
)

const recentAuthenticationWindow = 5 * time.Minute

var (
	// ErrNotAuthorised identifies a caller without authority to delete another account.
	ErrNotAuthorised = errors.New("deletion request is not authorised")
	// ErrLastGlobalAdmin identifies a request that would remove the last global administrator.
	ErrLastGlobalAdmin = errors.New("cannot delete the last global administrator")
)

// Request is the safe application projection of one durable deletion request.
type Request struct {
	ID             string    `json:"request_id"`
	TargetUID      string    `json:"target_uid"`
	RequestedByUID string    `json:"requested_by_uid"`
	Status         string    `json:"status"`
	CreatedAt      time.Time `json:"created_at,omitempty"`
	UpdatedAt      time.Time `json:"updated_at,omitempty"`
	AuthDeletedAt  time.Time `json:"auth_deleted_at,omitempty"`
	LastError      string    `json:"-"`
}

// Store persists requests and reads the current global-administrator grant.
type Store interface {
	CreateRequest(context.Context, string, string) (Request, error)
	GetRequest(context.Context, string) (Request, bool, error)
	IsGlobalAdmin(context.Context, string) (bool, error)
}

// Endpoint serves authenticated deletion request creation and status reads.
type Endpoint struct {
	Store Store
	Auth  firebaseauth.Verifier
	Now   func() time.Time
}

func (e *Endpoint) Register(mux *http.ServeMux) {
	mux.Handle("POST /api/deletion-requests", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.create)))
	mux.Handle("GET /api/deletion-requests/{request_id}", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.get)))
}

func (e *Endpoint) create(w http.ResponseWriter, r *http.Request) {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	if e.Store == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "deletion_unavailable", "Account deletion is temporarily unavailable.")
		return
	}
	var input struct {
		TargetUID string `json:"target_uid"`
	}
	decoder := json.NewDecoder(io.LimitReader(r.Body, 4097))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		firebaseauth.WriteError(w, http.StatusBadRequest, "malformed_request", "A target_uid is required.")
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		firebaseauth.WriteError(w, http.StatusBadRequest, "malformed_request", "The request body must contain one JSON object.")
		return
	}
	input.TargetUID = strings.TrimSpace(input.TargetUID)
	if input.TargetUID == "" {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_target", "A target_uid is required.")
		return
	}
	if input.TargetUID == principal.UID {
		now := time.Now().UTC()
		if e.Now != nil {
			now = e.Now().UTC()
		}
		age := now.Sub(principal.AuthTime)
		if principal.AuthTime.IsZero() || age < 0 || age > recentAuthenticationWindow {
			firebaseauth.WriteError(w, http.StatusForbidden, "recent_auth_required", "Reauthenticate before requesting account deletion.")
			return
		}
	}
	request, err := e.Store.CreateRequest(r.Context(), principal.UID, input.TargetUID)
	if errors.Is(err, ErrNotAuthorised) {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "Global administrator authority is required to delete another account.")
		return
	}
	if errors.Is(err, ErrLastGlobalAdmin) {
		firebaseauth.WriteError(w, http.StatusConflict, "last_global_admin", "The last global administrator cannot be deleted.")
		return
	}
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "deletion_unavailable", "The deletion request could not be accepted.")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"request_id": request.ID, "status": "pending"})
}

func (e *Endpoint) get(w http.ResponseWriter, r *http.Request) {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	if e.Store == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "deletion_unavailable", "Account deletion status is temporarily unavailable.")
		return
	}
	request, exists, err := e.Store.GetRequest(r.Context(), r.PathValue("request_id"))
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "deletion_unavailable", "Account deletion status is temporarily unavailable.")
		return
	}
	if !exists {
		firebaseauth.WriteError(w, http.StatusNotFound, "deletion_request_not_found", "The deletion request was not found.")
		return
	}
	isTarget := principal.UID == request.TargetUID
	isRequester := principal.UID == request.RequestedByUID
	admin := false
	if !isTarget {
		admin, err = e.Store.IsGlobalAdmin(r.Context(), principal.UID)
		if err != nil {
			if !isRequester {
				firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Request authorization is temporarily unavailable.")
				return
			}
			admin = false
		}
		if !isRequester && !admin {
			firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "Only the requester, target account, or a global administrator may view this request.")
			return
		}
	}
	response := map[string]any{
		"request_id": request.ID,
		"target_uid": request.TargetUID,
		"status":     request.Status,
	}
	if !request.CreatedAt.IsZero() {
		response["created_at"] = request.CreatedAt.UTC()
	}
	if !request.UpdatedAt.IsZero() {
		response["updated_at"] = request.UpdatedAt.UTC()
	}
	if !request.AuthDeletedAt.IsZero() {
		response["auth_deleted_at"] = request.AuthDeletedAt.UTC()
	}
	if admin && request.LastError != "" {
		response["last_error"] = request.LastError
	}
	writeJSON(w, http.StatusOK, response)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	httpjson.WriteJSON(w, status, value)
}
