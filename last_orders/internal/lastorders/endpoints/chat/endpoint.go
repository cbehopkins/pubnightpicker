package chat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"last_orders/internal/lastorders/components/firebaseauth"
)

const fallbackDisplayName = "Name not set"

var (
	ErrMessageNotFound = errors.New("message not found")
	ErrMeetNotFound    = errors.New("Meet not found")
)

type CreateInput struct {
	AuthorUserID string
	Text         string
	DisplayName  string
	ScopeType    string
	ScopeID      string
}

type Message struct {
	ID           string    `json:"id"`
	AuthorUserID string    `json:"author_user_id"`
	Text         string    `json:"text"`
	DisplayName  string    `json:"display_name"`
	CreatedAt    time.Time `json:"created_at"`
}

type PostAuthorizer interface {
	CanPost(context.Context, string) (bool, error)
}

type WriteAuthorizer interface {
	CanWrite(context.Context, string, string) (bool, error)
}

type Profiles interface {
	PublicName(context.Context, string) (string, bool, error)
}

type Meets interface {
	Exists(context.Context, string) (bool, error)
}

type Writer interface {
	Create(context.Context, CreateInput) (Message, error)
}

type Store interface {
	Inspect(context.Context, string, string, string) (string, error)
	Delete(context.Context, string, string, string) error
	MeetExists(context.Context, string) (bool, error)
}

type Endpoint struct {
	Auth       firebaseauth.Verifier
	Authorizer any
	Profiles   Profiles
	Meets      Meets
	Writer     Writer
	Store      Store
}

func (e *Endpoint) Register(mux *http.ServeMux) {
	if e.Profiles != nil || e.Meets != nil || e.Writer != nil {
		mux.Handle("POST /api/chat/{scope_type}/{scope_id}/messages", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.post)))
	}
	if e.Store != nil {
		mux.Handle("DELETE /api/chat/{scope_type}/{scope_id}/messages/{message_id}", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.delete)))
	}
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	firebaseauth.WriteError(w, status, code, message)
}

func (e *Endpoint) post(w http.ResponseWriter, r *http.Request) {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}

	scopeType := r.PathValue("scope_type")
	scopeID := r.PathValue("scope_id")
	storedScopeType := ""
	if scopeType == "global" {
		if scopeID != "main" {
			writeError(w, http.StatusBadRequest, "invalid_scope", "Global chat scope ID must be main.")
			return
		}
		storedScopeType = "global"
	} else if scopeType == "meet" {
		if scopeID == "" {
			writeError(w, http.StatusBadRequest, "invalid_scope", "A valid Meet chat scope is required.")
			return
		}
		storedScopeType = "event"
	} else {
		writeError(w, http.StatusBadRequest, "invalid_scope", "A valid chat scope is required.")
		return
	}

	if e.Authorizer == nil {
		writeError(w, http.StatusInternalServerError, "permission_unavailable", "Unable to verify chat permission.")
		return
	}
	authorizer, ok := e.Authorizer.(PostAuthorizer)
	if !ok {
		writeError(w, http.StatusInternalServerError, "permission_unavailable", "Unable to verify chat permission.")
		return
	}
	allowed, err := authorizer.CanPost(r.Context(), principal.UID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "permission_unavailable", "Unable to verify chat permission.")
		return
	}
	if !allowed {
		writeError(w, http.StatusForbidden, "forbidden", "The canChat permission is required.")
		return
	}

	if scopeType == "meet" {
		if e.Meets == nil {
			writeError(w, http.StatusServiceUnavailable, "meet_unavailable", "Meet chat is temporarily unavailable.")
			return
		}
		exists, err := e.Meets.Exists(r.Context(), scopeID)
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "meet_unavailable", "Meet chat is temporarily unavailable.")
			return
		}
		if !exists {
			writeError(w, http.StatusNotFound, "not_found", "The requested Meet chat was not found.")
			return
		}
	}

	decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	var fields map[string]json.RawMessage
	if err := decoder.Decode(&fields); err != nil || fields == nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "The request body must contain text.")
		return
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid_request", "The request body must contain one JSON value.")
		return
	}
	if len(fields) != 1 {
		writeError(w, http.StatusBadRequest, "invalid_request", "The request contains unsupported fields.")
		return
	}
	rawText, ok := fields["text"]
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request", "The request body must contain text.")
		return
	}
	var textValue string
	if err := json.Unmarshal(rawText, &textValue); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Text must be a JSON string.")
		return
	}
	text := textValue
	if strings.TrimSpace(text) == "" {
		writeError(w, http.StatusBadRequest, "invalid_text", "Message text must not be blank.")
		return
	}
	if !utf8.ValidString(text) || len([]byte(text)) > 4096 {
		writeError(w, http.StatusBadRequest, "invalid_text", "Message text must be at most 4096 UTF-8 bytes.")
		return
	}

	if e.Profiles == nil {
		writeError(w, http.StatusServiceUnavailable, "profile_unavailable", "The public profile is temporarily unavailable.")
		return
	}
	displayName, found, err := e.Profiles.PublicName(r.Context(), principal.UID)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "profile_unavailable", "The public profile is temporarily unavailable.")
		return
	}
	if !found || strings.TrimSpace(displayName) == "" {
		displayName = fallbackDisplayName
	}

	if e.Writer == nil {
		writeError(w, http.StatusInternalServerError, "post_failed", "Unable to post the chat message.")
		return
	}
	message, err := e.Writer.Create(r.Context(), CreateInput{
		AuthorUserID: principal.UID,
		Text:         text,
		DisplayName:  displayName,
		ScopeType:    storedScopeType,
		ScopeID:      scopeID,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "post_failed", "Unable to post the chat message.")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(message)
}

func (e *Endpoint) delete(w http.ResponseWriter, r *http.Request) {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	if e.Authorizer == nil || e.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "chat_unavailable", "Chat is temporarily unavailable.")
		return
	}

	publicScopeType := r.PathValue("scope_type")
	scopeID := r.PathValue("scope_id")
	storedScopeType, ok := storedScope(publicScopeType, scopeID)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_scope", "The chat scope is invalid.")
		return
	}
	if publicScopeType == "meet" {
		exists, err := e.Store.MeetExists(r.Context(), scopeID)
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "chat_unavailable", "Chat is temporarily unavailable.")
			return
		}
		if !exists {
			writeError(w, http.StatusNotFound, "not_found", "The requested Meet was not found.")
			return
		}
	}

	authorizer, ok := e.Authorizer.(WriteAuthorizer)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Chat access could not be verified.")
		return
	}
	allowed, err := authorizer.CanWrite(r.Context(), principal.UID, "canChat")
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
		allowed, err = authorizer.CanWrite(r.Context(), principal.UID, "canDeleteAnyMessage")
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
