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

	"last_orders/internal/lastorders/components/chatcache"
	"last_orders/internal/lastorders/components/deletionguard"
	"last_orders/internal/lastorders/components/firebaseauth"
	"last_orders/internal/lastorders/components/sse"
	"last_orders/internal/lastorders/httpjson"
)

const (
	fallbackDisplayName      = "Name not set"
	chatPageCursorStream     = "chat-page-v1"
	chatPageCursorGeneration = "page-v1"
	chatOlderPageLimit       = 50
)

type chatPagePosition struct {
	Timestamp time.Time `json:"timestamp"`
	MessageID string    `json:"message_id"`
}

var (
	ErrMessageNotFound = errors.New("message not found")
	ErrMeetNotFound    = errors.New("meet not found")
)

type CreateInput struct {
	AuthorUserID string
	Text         string
	DisplayName  string
	ScopeType    string
	ScopeID      string
}

type Message = chatcache.Message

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

type PageReader interface {
	Newest(context.Context, string, string) ([]Message, string, int64, error)
}

type OlderReader interface {
	Older(context.Context, string, string, time.Time, string) ([]Message, bool, error)
}

type StreamAdmissions interface {
	AcceptStream(context.Context, string, string) error
}

type Endpoint struct {
	Auth             firebaseauth.Verifier
	Authorizer       any
	Profiles         Profiles
	Meets            Meets
	Writer           Writer
	Store            Store
	PageReader       PageReader
	OlderReader      OlderReader
	StreamAdmissions StreamAdmissions
	Cursors          *sse.CursorCodec
	Hub              *sse.Hub
	Ready            <-chan struct{}
}

func (e *Endpoint) Register(mux *http.ServeMux) {
	if e.PageReader != nil || e.OlderReader != nil {
		mux.Handle("GET /api/chat/{scope_type}/{scope_id}/messages", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.list)))
	}
	if e.PageReader != nil && e.Cursors != nil && e.Hub != nil && e.Ready != nil {
		mux.Handle("GET /api/chat/{scope_type}/{scope_id}/stream", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.stream)))
	}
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

type chatMessagePageResponse struct {
	ScopeType  string    `json:"scope_type"`
	ScopeID    string    `json:"scope_id"`
	Messages   []Message `json:"messages"`
	NextCursor *string   `json:"next_cursor"`
}

type chatStreamSnapshotResponse struct {
	ScopeType  string    `json:"scope_type"`
	ScopeID    string    `json:"scope_id"`
	Messages   []Message `json:"messages"`
	NextCursor *string   `json:"next_cursor"`
	Cursor     string    `json:"cursor"`
}

func (e *Endpoint) readAuthorised(ctx context.Context, uid string) (bool, int) {
	authorizer, ok := e.Authorizer.(PostAuthorizer)
	if !ok {
		return false, http.StatusServiceUnavailable
	}
	allowed, err := authorizer.CanPost(ctx, uid)
	if err != nil {
		return false, http.StatusServiceUnavailable
	}
	if !allowed {
		return false, http.StatusForbidden
	}
	return true, http.StatusForbidden
}

func currentChatUID(ctx context.Context) string {
	if principal, ok := firebaseauth.FromContext(ctx); ok {
		return principal.UID
	}
	return ""
}

func (e *Endpoint) list(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	publicType, scopeID, storedType, ok := publicChatScope(r.PathValue("scope_type"), r.PathValue("scope_id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_scope", "A valid chat scope is required.")
		return
	}
	allowed, status := e.readAuthorised(r.Context(), principal.UID)
	if !allowed {
		writeError(w, status, "forbidden", "The canChat permission is required.")
		return
	}
	if publicType == "meet" {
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
	cursorValues, cursorSupplied := r.URL.Query()["cursor"]
	var messages []Message
	var nextCursor *string
	if cursorSupplied {
		if len(cursorValues) != 1 || cursorValues[0] == "" {
			writeError(w, http.StatusBadRequest, "invalid_cursor", "The chat pagination cursor is invalid.")
			return
		}
		position, err := e.decodeChatPageCursor(cursorValues[0], publicType, scopeID)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_cursor", "The chat pagination cursor is invalid.")
			return
		}
		if e.OlderReader == nil {
			writeChatUnavailable(w, chatcache.ErrUnavailable)
			return
		}
		var hasOlder bool
		messages, hasOlder, err = e.OlderReader.Older(r.Context(), storedType, scopeID, position.Timestamp, position.MessageID)
		if err != nil {
			writeChatUnavailable(w, err)
			return
		}
		if hasOlder && len(messages) > 0 {
			boundary := chatPagePosition{Timestamp: messages[0].CreatedAt, MessageID: messages[0].ID}
			if token, encodeErr := e.encodeChatPageCursor(boundary, publicType, scopeID); encodeErr == nil {
				nextCursor = &token
			} else {
				writeChatUnavailable(w, encodeErr)
				return
			}
		}
	} else {
		if e.PageReader == nil {
			writeChatUnavailable(w, chatcache.ErrUnavailable)
			return
		}
		messages, _, _, err := e.PageReader.Newest(r.Context(), storedType, scopeID)
		if err != nil {
			writeChatUnavailable(w, err)
			return
		}
		if messages == nil {
			messages = make([]Message, 0)
		}
		if len(messages) > 0 && e.OlderReader != nil {
			oldest := messages[0]
			if oldest.CreatedAt.IsZero() || oldest.ID == "" {
				// The newest projection has no usable history boundary.
			} else {
				_, hasOlder, err := e.OlderReader.Older(r.Context(), storedType, scopeID, oldest.CreatedAt, oldest.ID)
				if err != nil {
					writeChatUnavailable(w, err)
					return
				}
				if hasOlder {
					boundary := chatPagePosition{Timestamp: oldest.CreatedAt, MessageID: oldest.ID}
					if token, encodeErr := e.encodeChatPageCursor(boundary, publicType, scopeID); encodeErr == nil {
						nextCursor = &token
					} else {
						writeChatUnavailable(w, encodeErr)
						return
					}
				}
			}
		}
	}
	if messages == nil {
		messages = make([]Message, 0)
	}
	response := chatMessagePageResponse{ScopeType: publicType, ScopeID: scopeID, Messages: messages, NextCursor: nextCursor}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	httpjson.WriteJSON(w, http.StatusOK, response)
}

func (e *Endpoint) stream(w http.ResponseWriter, r *http.Request) {
	if e.PageReader == nil || e.StreamAdmissions == nil {
		writeChatUnavailable(w, chatcache.ErrUnavailable)
		return
	}
	publicType, scopeID, storedType, ok := publicChatScope(r.PathValue("scope_type"), r.PathValue("scope_id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_scope", "A valid chat scope is required.")
		return
	}
	viewKey := "chat:" + storedType + ":" + scopeID
	handler := &sse.Handler{
		Hub: e.Hub, Ready: e.Ready, ViewKey: viewKey,
		AuthorizationScope: "chat:" + publicType + ":" + scopeID,
		UID:                currentChatUID(r.Context()), EventName: "chat_messages",
		SnapshotFailureStatus: http.StatusServiceUnavailable,
		Authorize: func(ctx context.Context) (bool, int) {
			principal, principalOK := firebaseauth.FromContext(ctx)
			if !principalOK {
				return false, http.StatusUnauthorized
			}
			allowed, status := e.readAuthorised(ctx, principal.UID)
			if !allowed && status == http.StatusForbidden {
				return false, http.StatusForbidden
			}
			if publicType == "meet" && e.Meets != nil {
				exists, err := e.Meets.Exists(ctx, scopeID)
				if err != nil {
					return false, http.StatusServiceUnavailable
				}
				if !exists {
					return false, http.StatusNotFound
				}
			}
			return allowed, status
		},
		SnapshotError: func(err error) (int, string, string) {
			if errors.Is(err, chatcache.ErrCapacity) {
				return http.StatusServiceUnavailable, "chat_capacity_exhausted", "Chat is temporarily at capacity."
			}
			return http.StatusServiceUnavailable, "chat_unavailable", "Chat is temporarily unavailable."
		},
		Snapshot: func(ctx context.Context, cursor sse.CursorInput) (sse.ViewSnapshot, error) {
			if e.PageReader == nil {
				return sse.ViewSnapshot{}, chatcache.ErrUnavailable
			}
			messages, generation, sequence, err := e.PageReader.Newest(ctx, storedType, scopeID)
			if err != nil {
				return sse.ViewSnapshot{}, err
			}
			if messages == nil {
				messages = make([]Message, 0)
			}
			claimsResource := publicType + ":" + scopeID
			if cursor.Supplied {
				_, _ = e.Cursors.Validate(cursor.Value, sse.CursorExpectation{
					Stream: "chat-v1", Resource: claimsResource, Generation: generation, HighWater: sequence,
				})
			}
			cursorToken, err := e.Cursors.Encode(sse.CursorClaims{
				Stream: "chat-v1", Resource: claimsResource, Generation: generation, Sequence: sequence,
			})
			if err != nil {
				return sse.ViewSnapshot{}, err
			}
			response := chatStreamSnapshotResponse{ScopeType: publicType, ScopeID: scopeID, Messages: messages, NextCursor: nil, Cursor: cursorToken}
			encoded, err := json.Marshal(response)
			if err != nil {
				return sse.ViewSnapshot{}, err
			}
			return sse.ViewSnapshot{Data: encoded, Cursor: cursorToken, Sequence: sequence}, nil
		},
		AcceptedError: func(err error) (int, string, string) {
			if errors.Is(err, chatcache.ErrCapacity) {
				return http.StatusServiceUnavailable, "chat_capacity_exhausted", "Chat is temporarily at capacity."
			}
			return http.StatusServiceUnavailable, "chat_unavailable", "Chat is temporarily unavailable."
		},
		Accepted: func(ctx context.Context) error {
			if e.StreamAdmissions == nil {
				return nil
			}
			return e.StreamAdmissions.AcceptStream(ctx, storedType, scopeID)
		},
	}
	handler.ServeHTTP(w, r)
}

func writeChatUnavailable(w http.ResponseWriter, err error) {
	if errors.Is(err, chatcache.ErrCapacity) {
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusServiceUnavailable, "chat_capacity_exhausted", "Chat is temporarily at capacity.")
		return
	}
	writeError(w, http.StatusServiceUnavailable, "chat_unavailable", "Chat is temporarily unavailable.")
}

func (e *Endpoint) encodeChatPageCursor(position chatPagePosition, publicType, scopeID string) (string, error) {
	if e.Cursors == nil {
		return "", sse.ErrInvalidCursor
	}
	encodedPosition, err := json.Marshal(position)
	if err != nil {
		return "", err
	}
	return e.Cursors.Encode(sse.CursorClaims{
		Stream:     chatPageCursorStream,
		Resource:   publicType + ":" + scopeID,
		Generation: chatPageCursorGeneration,
		Sequence:   0,
		Position:   string(encodedPosition),
	})
}

func (e *Endpoint) decodeChatPageCursor(token, publicType, scopeID string) (chatPagePosition, error) {
	if e.Cursors == nil {
		return chatPagePosition{}, sse.ErrInvalidCursor
	}
	claims, err := e.Cursors.Decode(token)
	if err != nil || claims.Stream != chatPageCursorStream || claims.Resource != publicType+":"+scopeID || claims.Generation != chatPageCursorGeneration || claims.Sequence != 0 || claims.Position == "" {
		return chatPagePosition{}, sse.ErrInvalidCursor
	}
	decoder := json.NewDecoder(strings.NewReader(claims.Position))
	decoder.DisallowUnknownFields()
	var position chatPagePosition
	if err := decoder.Decode(&position); err != nil {
		return chatPagePosition{}, sse.ErrInvalidCursor
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return chatPagePosition{}, sse.ErrInvalidCursor
	}
	if position.MessageID == "" || position.Timestamp.IsZero() {
		return chatPagePosition{}, sse.ErrInvalidCursor
	}
	return position, nil
}

func publicChatScope(publicType, scopeID string) (string, string, string, bool) {
	switch publicType {
	case "global":
		if scopeID == "main" {
			return "global", scopeID, "global", true
		}
	case "meet":
		if scopeID != "" {
			return "meet", scopeID, "event", true
		}
	}
	return "", "", "", false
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
		if errors.Is(err, deletionguard.ErrDeletionInProgress) {
			writeError(w, http.StatusConflict, "account_deletion_in_progress", "Chat is unavailable while account deletion is in progress.")
			return
		}
		writeError(w, http.StatusInternalServerError, "post_failed", "Unable to post the chat message.")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	httpjson.WriteJSON(w, http.StatusOK, message)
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
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The message ID is invalid.")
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
