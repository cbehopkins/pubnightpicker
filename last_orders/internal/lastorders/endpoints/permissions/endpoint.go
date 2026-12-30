// Package permissions serves caller permission snapshots and global role-grant APIs.
package permissions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"last_orders/internal/lastorders/components/deletionguard"
	"last_orders/internal/lastorders/components/firebaseauth"
	"last_orders/internal/lastorders/components/globaladmin"
	"last_orders/internal/lastorders/httpjson"
)

const streamPath = "/api/permissions/stream"
const grantsPath = "/api/admin/roles"

var ErrLastGlobalAdmin = globaladmin.ErrLastAdministrator
var ErrNotGlobalAdmin = errors.New("global administrator authority is required")

type Permissions struct {
	Permissions map[string]bool `json:"permissions"`
}

type Store interface {
	Watch(context.Context, string, func(Permissions) error) error
}

type GrantStore interface {
	ListExplicitGrants(context.Context) (map[string]map[string]bool, error)
	SetExplicitGrant(context.Context, string, string, string, bool) error
}

type AdminChecker interface {
	IsGlobalAdmin(context.Context, string) (bool, error)
}

type Endpoint struct {
	Store  Store
	Grants GrantStore
	Admins AdminChecker
}

func (endpoint *Endpoint) Register(mux *http.ServeMux, auth firebaseauth.Verifier) {
	mux.Handle("GET "+streamPath, firebaseauth.Middleware(auth, http.HandlerFunc(endpoint.stream)))
	mux.Handle("GET "+grantsPath, firebaseauth.Middleware(auth, http.HandlerFunc(endpoint.listGrants)))
	mux.Handle("PUT /api/admin/roles/{role}/members/{user_id}", firebaseauth.Middleware(auth, http.HandlerFunc(endpoint.grantRole)))
	mux.Handle("DELETE /api/admin/roles/{role}/members/{user_id}", firebaseauth.Middleware(auth, http.HandlerFunc(endpoint.revokeRole)))
}

func (endpoint *Endpoint) stream(w http.ResponseWriter, r *http.Request) {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	if endpoint.Store == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "permissions_unavailable", "Permissions are temporarily unavailable.")
		return
	}
	if _, ok := w.(http.Flusher); !ok {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "stream_unsupported", "The server cannot stream permissions.")
		return
	}
	if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return
	}

	updates := make(chan Permissions, 1)
	watchErrors := make(chan error, 1)
	go func() {
		watchErrors <- endpoint.Store.Watch(r.Context(), principal.UID, func(snapshot Permissions) error {
			select {
			case updates <- snapshot:
			default:
				select {
				case <-updates:
				default:
				}
				select {
				case updates <- snapshot:
				default:
				}
			}
			return nil
		})
	}()

	flusher := w.(http.Flusher)
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	sentSnapshot := false
	for {
		select {
		case <-r.Context().Done():
			return
		case err := <-watchErrors:
			if !sentSnapshot {
				select {
				case snapshot := <-updates:
					setStreamHeaders(w)
					if !writeSnapshot(w, flusher, snapshot) {
						return
					}
					sentSnapshot = true
				default:
				}
			}
			if !sentSnapshot && r.Context().Err() == nil && !errors.Is(err, context.Canceled) {
				firebaseauth.WriteError(w, http.StatusServiceUnavailable, "permissions_unavailable", "Permissions are temporarily unavailable.")
			}
			return
		case snapshot := <-updates:
			if !sentSnapshot {
				setStreamHeaders(w)
			}
			if !writeSnapshot(w, flusher, snapshot) {
				return
			}
			sentSnapshot = true
		case <-ticker.C:
			if !sentSnapshot {
				continue
			}
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (endpoint *Endpoint) listGrants(w http.ResponseWriter, r *http.Request) {
	if _, ok := endpoint.authoriseAdmin(w, r); !ok {
		return
	}
	if endpoint.Grants == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "roles_unavailable", "Role grants are temporarily unavailable.")
		return
	}
	grants, err := endpoint.Grants.ListExplicitGrants(r.Context())
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "roles_unavailable", "Role grants are temporarily unavailable.")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	httpjson.WriteJSON(w, http.StatusOK, struct {
		Grants map[string]map[string]bool `json:"grants"`
	}{Grants: grants})
}

func (endpoint *Endpoint) grantRole(w http.ResponseWriter, r *http.Request) {
	endpoint.updateGrant(w, r, true)
}

func (endpoint *Endpoint) revokeRole(w http.ResponseWriter, r *http.Request) {
	endpoint.updateGrant(w, r, false)
}

func (endpoint *Endpoint) updateGrant(w http.ResponseWriter, r *http.Request, granted bool) {
	actorUID, ok := endpoint.authoriseAdmin(w, r)
	if !ok {
		return
	}
	role, uid := r.PathValue("role"), r.PathValue("user_id")
	if role == "" || uid == "" || strings.Contains(role, "/") || strings.Contains(uid, "/") {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_role_grant", "A role and user ID are required.")
		return
	}
	if endpoint.Grants == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "roles_unavailable", "Role grants are temporarily unavailable.")
		return
	}
	if err := endpoint.Grants.SetExplicitGrant(r.Context(), actorUID, role, uid, granted); err != nil {
		switch {
		case errors.Is(err, ErrNotGlobalAdmin):
			firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "Global administrator authority is required.")
		case errors.Is(err, ErrLastGlobalAdmin):
			firebaseauth.WriteError(w, http.StatusConflict, "last_global_administrator", "The last global administrator cannot be removed.")
		case errors.Is(err, deletionguard.ErrDeletionInProgress):
			firebaseauth.WriteError(w, http.StatusConflict, "account_deletion_in_progress", "The account is being deleted.")
		default:
			firebaseauth.WriteError(w, http.StatusServiceUnavailable, "roles_unavailable", "Role grants could not be updated.")
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (endpoint *Endpoint) authoriseAdmin(w http.ResponseWriter, r *http.Request) (string, bool) {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return "", false
	}
	if endpoint.Admins == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Administrator authorization is temporarily unavailable.")
		return "", false
	}
	admin, err := endpoint.Admins.IsGlobalAdmin(r.Context(), principal.UID)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Administrator authorization is temporarily unavailable.")
		return "", false
	}
	if !admin {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "Global administrator authority is required.")
		return "", false
	}
	return principal.UID, true
}

func setStreamHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("X-Accel-Buffering", "no")
}

func writeSnapshot(w http.ResponseWriter, flusher http.Flusher, snapshot Permissions) bool {
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		return false
	}
	if _, err := fmt.Fprintf(w, "event: permissions\ndata: %s\n\n", encoded); err != nil {
		return false
	}
	flusher.Flush()
	return true
}
