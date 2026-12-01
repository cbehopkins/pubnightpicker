package chat

import (
	"context"
	"errors"
	"net/http"

	"last_orders/internal/lastorders/components/firebaseauth"
)

var (
	ErrMessageNotFound = errors.New("message not found")
	ErrMeetNotFound = errors.New("Meet not found")
)

type Authorizer interface {
	CanWrite(context.Context, string, string) (bool, error)
}

type Store interface {
	Inspect(context.Context, string, string, string) (string, error)
	Delete(context.Context, string, string, string) error
	MeetExists(context.Context, string) (bool, error)
}

type Endpoint struct {
	Auth       firebaseauth.Verifier
	Authorizer Authorizer
	Store      Store
}

func (e *Endpoint) Register(mux *http.ServeMux) {
	mux.Handle("DELETE /api/chat/{scope_type}/{scope_id}/messages/{message_id}", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.delete)))
}

func (e *Endpoint) delete(w http.ResponseWriter, r *http.Request) {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	if e.Authorizer == nil || e.Store == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "chat_unavailable", "Chat is temporarily unavailable.")
		return
	}

	publicScopeType := r.PathValue("scope_type")
	scopeID := r.PathValue("scope_id")
	storedScopeType, ok := storedScope(publicScopeType, scopeID)
	if !ok {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_scope", "The chat scope is invalid.")
		return
	}
	if publicScopeType == "meet" {
		exists, err := e.Store.MeetExists(r.Context(), scopeID)
		if err != nil {
			firebaseauth.WriteError(w, http.StatusServiceUnavailable, "chat_unavailable", "Chat is temporarily unavailable.")
			return
		}
		if !exists {
			firebaseauth.WriteError(w, http.StatusNotFound, "not_found", "The requested Meet was not found.")
			return
		}
	}

	allowed, err := e.Authorizer.CanWrite(r.Context(), principal.UID, "canChat")
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Chat access could not be verified.")
		return
	}
	if !allowed {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "Chat access is required.")
		return
	}

	messageID := r.PathValue("message_id")
	if messageID == "" {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_message", "The message ID is invalid.")
		return
	}
	authorUID, err := e.Store.Inspect(r.Context(), storedScopeType, scopeID, messageID)
	if errors.Is(err, ErrMessageNotFound) {
		firebaseauth.WriteError(w, http.StatusNotFound, "not_found", "The requested message was not found.")
		return
	}
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "chat_unavailable", "Chat is temporarily unavailable.")
		return
	}

	if authorUID != principal.UID {
		allowed, err = e.Authorizer.CanWrite(r.Context(), principal.UID, "canDeleteAnyMessage")
		if err != nil {
			firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Message deletion access could not be verified.")
			return
		}
		if !allowed {
			firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "You are not allowed to delete this message.")
			return
		}
	}

	if err := e.Store.Delete(r.Context(), storedScopeType, scopeID, messageID); err != nil {
		if errors.Is(err, ErrMessageNotFound) {
			firebaseauth.WriteError(w, http.StatusNotFound, "not_found", "The requested message was not found.")
			return
		}
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "chat_unavailable", "Chat is temporarily unavailable.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func storedScope(publicScopeType, scopeID string) (string, bool) {
	switch publicScopeType {
	case "global":
		if scopeID == "main" {
			return "global", true
		}
	case "meet":
		if scopeID != "" {
			return "event", true
		}
	}
	return "", false
}
