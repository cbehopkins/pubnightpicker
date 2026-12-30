package accountdata

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"last_orders/internal/lastorders/components/deletionguard"
	"last_orders/internal/lastorders/components/firebaseauth"

	"cloud.google.com/go/firestore"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var publicProfileFields = map[string]struct{}{
	"name": {}, "photoUrl": {}, "customPhotoUrl": {}, "votesVisible": {},
}

var privateProfileFields = map[string]struct{}{
	"email": {}, "authProvider": {}, "notificationEmail": {}, "notificationEmailEnabled": {},
	"openPollEmailEnabled": {}, "webPushEnabled": {}, "defaultArrivalTime": {}, "pushPreferences": {},
}

var pushPreferenceFields = map[string]struct{}{
	"pollOpens": {}, "pollCompletes": {}, "globalChat": {}, "eventChat": {}, "eventChatMutedPollIds": {},
}

type UserRecord struct {
	UID    string         `json:"uid"`
	Fields map[string]any `json:"-"`
}

type PushEndpointRegistration struct {
	Endpoint   string `json:"endpoint"`
	P256DH     string `json:"p256dh"`
	Auth       string `json:"auth"`
	UserAgent  string `json:"user_agent"`
	Platform   string `json:"platform"`
	AppVersion string `json:"app_version"`
}

type PublicProfileChange struct {
	Kind   string
	Record UserRecord
}

type PublicProfileStream interface {
	Initial() ([]UserRecord, error)
	Next() ([]PublicProfileChange, error)
	Stop()
}

type Repository interface {
	ReadPublic(context.Context, string) (map[string]any, bool, error)
	ReadPrivate(context.Context, string) (map[string]any, bool, error)
	IsGlobalAdmin(context.Context, string) (bool, error)
	EnsureProfiles(context.Context, string, map[string]any, map[string]any) error
	WatchPublicProfiles(context.Context) (PublicProfileStream, error)
	PatchPublic(context.Context, string, map[string]any) error
	PatchPrivate(context.Context, string, map[string]any) error
	ChangeMutedMeet(context.Context, string, string, bool) error
	RegisterPushEndpoint(context.Context, string, PushEndpointRegistration) (string, error)
	DeactivatePushEndpoint(context.Context, string, string) error
	ListUsers(context.Context) ([]UserRecord, error)
}

type firestoreRepository struct{ client *firestore.Client }

func (e *Endpoint) ensureRepository() {
	if e.Repository == nil && e.Client != nil {
		e.Repository = &firestoreRepository{client: e.Client}
	}
}

func (e *Endpoint) Register(mux *http.ServeMux) {
	e.ensureRepository()
	if e.Auth != nil {
		e.registerProfiles(mux, e.Auth)
	}
}

func (e *Endpoint) registerProfiles(mux *http.ServeMux, auth firebaseauth.Verifier) {
	mux.Handle("POST /api/users/{uid}/profile", firebaseauth.Middleware(auth, http.HandlerFunc(e.ensureProfiles)))
	mux.Handle("GET /api/users/public-profiles/stream", firebaseauth.Middleware(auth, http.HandlerFunc(e.streamPublicProfiles)))
	mux.Handle("GET /api/users/{uid}/public-profile", firebaseauth.Middleware(auth, http.HandlerFunc(e.getPublicProfile)))
	mux.Handle("PATCH /api/users/{uid}/public-profile", firebaseauth.Middleware(auth, http.HandlerFunc(e.patchPublicProfile)))
	mux.Handle("GET /api/users/{uid}/private-profile", firebaseauth.Middleware(auth, http.HandlerFunc(e.getPrivateProfile)))
	mux.Handle("PATCH /api/users/{uid}/private-profile", firebaseauth.Middleware(auth, http.HandlerFunc(e.patchPrivateProfile)))
	mux.Handle("PUT /api/users/{uid}/push-preferences/muted-meets/{meet_id}", firebaseauth.Middleware(auth, http.HandlerFunc(e.muteMeet)))
	mux.Handle("DELETE /api/users/{uid}/push-preferences/muted-meets/{meet_id}", firebaseauth.Middleware(auth, http.HandlerFunc(e.unmuteMeet)))
	mux.Handle("PUT /api/users/{uid}/push-endpoints", firebaseauth.Middleware(auth, http.HandlerFunc(e.registerPushEndpoint)))
	mux.Handle("DELETE /api/users/{uid}/push-endpoints/{endpoint_id}", firebaseauth.Middleware(auth, http.HandlerFunc(e.deactivatePushEndpoint)))
	mux.Handle("GET /api/admin/users", firebaseauth.Middleware(auth, http.HandlerFunc(e.listUsers)))
}

func (e *Endpoint) registerPushEndpoint(w http.ResponseWriter, r *http.Request) {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	uid := r.PathValue("uid")
	if uid == "" || principal.UID != uid {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "Only the signed-in user may manage this browser's push subscription.")
		return
	}
	if e.Repository == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "profile_unavailable", "Push subscriptions are temporarily unavailable.")
		return
	}
	registration, err := decodePushEndpointRegistration(r)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusBadRequest, "malformed_write", err.Error())
		return
	}
	endpointID, err := e.Repository.RegisterPushEndpoint(r.Context(), uid, registration)
	if err != nil {
		e.writePushEndpointError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"endpoint_id": endpointID})
}

func (e *Endpoint) deactivatePushEndpoint(w http.ResponseWriter, r *http.Request) {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	uid := r.PathValue("uid")
	endpointID := r.PathValue("endpoint_id")
	if uid == "" || principal.UID != uid {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "Only the signed-in user may manage this browser's push subscription.")
		return
	}
	if !validPushEndpointID(endpointID) {
		firebaseauth.WriteError(w, http.StatusBadRequest, "malformed_write", "A valid push endpoint ID is required.")
		return
	}
	if e.Repository == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "profile_unavailable", "Push subscriptions are temporarily unavailable.")
		return
	}
	if err := e.Repository.DeactivatePushEndpoint(r.Context(), uid, endpointID); err != nil {
		e.writePushEndpointError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (e *Endpoint) writePushEndpointError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, deletionguard.ErrDeletionInProgress):
		firebaseauth.WriteError(w, http.StatusConflict, "account_deletion_in_progress", "Push subscriptions cannot be changed while account deletion is in progress.")
	case errors.Is(err, errDocumentMissing):
		firebaseauth.WriteError(w, http.StatusNotFound, "private_profile_not_found", "The private profile was not found.")
	case errors.Is(err, errPushEndpointIDConflict):
		firebaseauth.WriteError(w, http.StatusConflict, "push_endpoint_conflict", "The push endpoint ID is already associated with another subscription.")
	default:
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "profile_unavailable", "The push subscription could not be updated.")
	}
}

func decodePushEndpointRegistration(r *http.Request) (PushEndpointRegistration, error) {
	input, err := decodeObject(r)
	if err != nil || input == nil {
		return PushEndpointRegistration{}, errors.New("request body must be a JSON object")
	}
	for field := range input {
		switch field {
		case "endpoint", "p256dh", "auth", "user_agent", "platform", "app_version":
		default:
			return PushEndpointRegistration{}, errors.New("request contains an unsupported push-endpoint field")
		}
	}
	var registration PushEndpointRegistration
	if err := json.Unmarshal(rawObject(input), &registration); err != nil {
		return PushEndpointRegistration{}, errors.New("push-endpoint fields have invalid types")
	}
	if !validPushEndpointRegistration(registration) {
		return PushEndpointRegistration{}, errors.New("push endpoint or subscription keys are invalid")
	}
	return registration, nil
}

func rawObject(input map[string]json.RawMessage) []byte {
	encoded, _ := json.Marshal(input)
	return encoded
}

func validPushEndpointRegistration(registration PushEndpointRegistration) bool {
	if len(registration.Endpoint) > 2048 || len(registration.UserAgent) > 1024 || len(registration.Platform) > 256 || len(registration.AppVersion) > 128 {
		return false
	}
	parsed, err := url.ParseRequestURI(registration.Endpoint)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil || parsed.Fragment != "" {
		return false
	}
	publicKey, publicKeyErr := base64.RawURLEncoding.DecodeString(registration.P256DH)
	authSecret, authErr := base64.RawURLEncoding.DecodeString(registration.Auth)
	if publicKeyErr != nil || authErr != nil || len(authSecret) != 16 {
		return false
	}
	_, publicKeyErr = ecdh.P256().NewPublicKey(publicKey)
	return publicKeyErr == nil
}

func pushEndpointID(endpoint string) string {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(endpoint))
	return fmt.Sprintf("ep_%x", hash.Sum32())
}

func validPushEndpointID(endpointID string) bool {
	if !strings.HasPrefix(endpointID, "ep_") {
		return false
	}
	encoded := strings.TrimPrefix(endpointID, "ep_")
	if len(encoded) == 0 || len(encoded) > 8 {
		return false
	}
	_, err := strconv.ParseUint(encoded, 16, 32)
	return err == nil
}

func (e *Endpoint) muteMeet(w http.ResponseWriter, r *http.Request) {
	e.changeMeetMute(w, r, true)
}

func (e *Endpoint) unmuteMeet(w http.ResponseWriter, r *http.Request) {
	e.changeMeetMute(w, r, false)
}

func (e *Endpoint) changeMeetMute(w http.ResponseWriter, r *http.Request, muted bool) {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	uid := r.PathValue("uid")
	meetID := r.PathValue("meet_id")
	if uid == "" || meetID == "" {
		firebaseauth.WriteError(w, http.StatusBadRequest, "malformed_write", "A user and Meet ID are required.")
		return
	}
	allowed, err := e.ownerOrGlobalAdmin(r.Context(), principal.UID, uid)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "User authorization is temporarily unavailable.")
		return
	}
	if !allowed {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "Only the profile owner or a global administrator may update notification preferences.")
		return
	}
	if e.Repository == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "profile_unavailable", "User profiles are temporarily unavailable.")
		return
	}
	if err := e.Repository.ChangeMutedMeet(r.Context(), uid, meetID, muted); err != nil {
		switch {
		case errors.Is(err, deletionguard.ErrDeletionInProgress):
			firebaseauth.WriteError(w, http.StatusConflict, "account_deletion_in_progress", "Notification preferences cannot be updated while account deletion is in progress.")
		case errors.Is(err, errDocumentMissing):
			firebaseauth.WriteError(w, http.StatusNotFound, "private_profile_not_found", "The private profile was not found.")
		default:
			firebaseauth.WriteError(w, http.StatusServiceUnavailable, "profile_unavailable", "The notification preference could not be updated.")
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (e *Endpoint) streamPublicProfiles(w http.ResponseWriter, r *http.Request) {
	if _, ok := firebaseauth.FromContext(r.Context()); !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	if e.Repository == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "profile_unavailable", "User profiles are temporarily unavailable.")
		return
	}
	stream, err := e.Repository.WatchPublicProfiles(r.Context())
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "profile_unavailable", "The public user directory is temporarily unavailable.")
		return
	}
	defer stream.Stop()
	initial, err := stream.Initial()
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "profile_unavailable", "The public user directory is temporarily unavailable.")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		firebaseauth.WriteError(w, http.StatusInternalServerError, "stream_unsupported", "The server cannot stream this response.")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	users := make([]map[string]any, 0, len(initial))
	for _, record := range initial {
		users = append(users, publicProfileResponse(record))
	}
	sort.Slice(users, func(left, right int) bool { return users[left]["uid"].(string) < users[right]["uid"].(string) })
	if !writeProfileEvent(w, flusher, "snapshot", map[string]any{"users": users}) {
		return
	}

	type result struct {
		changes []PublicProfileChange
		err     error
	}
	changes := make(chan result, 1)
	go func() {
		for {
			batch, err := stream.Next()
			select {
			case changes <- result{changes: batch, err: err}:
			case <-r.Context().Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case result := <-changes:
			if result.err != nil {
				return
			}
			for _, change := range result.changes {
				switch change.Kind {
				case "added", "modified":
					if !writeProfileEvent(w, flusher, "upsert", publicProfileResponse(change.Record)) {
						return
					}
				case "removed":
					if !writeProfileEvent(w, flusher, "remove", map[string]string{"uid": change.Record.UID}) {
						return
					}
				}
			}
		}
	}
}

func publicProfileResponse(record UserRecord) map[string]any {
	response := projectPublicProfile(record.Fields)
	response["uid"] = record.UID
	return response
}

func writeProfileEvent(w http.ResponseWriter, flusher http.Flusher, event string, data any) bool {
	encoded, err := json.Marshal(data)
	if err != nil {
		return false
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, encoded); err != nil {
		return false
	}
	flusher.Flush()
	return true
}

func (e *Endpoint) ensureProfiles(w http.ResponseWriter, r *http.Request) {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	uid := r.PathValue("uid")
	if principal.UID != uid {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "Only the account owner may initialise user profiles.")
		return
	}
	if e.Repository == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "profile_unavailable", "User profiles are temporarily unavailable.")
		return
	}
	defaults, err := decodeProfileInitialisation(r)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusBadRequest, "malformed_write", err.Error())
		return
	}
	private := map[string]any{"email": defaults.email, "authProvider": defaults.authProvider}
	public := map[string]any{"name": defaults.name, "photoUrl": defaults.photoURL, "customPhotoUrl": "", "votesVisible": true}
	if err := e.Repository.EnsureProfiles(r.Context(), uid, private, public); err != nil {
		if errors.Is(err, deletionguard.ErrDeletionInProgress) {
			firebaseauth.WriteError(w, http.StatusConflict, "account_deletion_in_progress", "Profiles cannot be created while account deletion is in progress.")
			return
		}
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "profile_unavailable", "User profiles could not be initialised.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type profileInitialisation struct {
	name         string
	email        any
	authProvider string
	photoURL     any
}

func decodeProfileInitialisation(r *http.Request) (profileInitialisation, error) {
	input, err := decodeObject(r)
	if err != nil {
		return profileInitialisation{}, errors.New("request body must be a non-empty JSON object")
	}
	for field := range input {
		if field != "name" && field != "email" && field != "authProvider" && field != "photoUrl" {
			return profileInitialisation{}, errors.New("request contains an unsupported profile field")
		}
	}
	var result profileInitialisation
	if raw, ok := input["name"]; !ok || json.Unmarshal(raw, &result.name) != nil {
		return profileInitialisation{}, errors.New("name must contain a string")
	}
	if raw, ok := input["authProvider"]; !ok || json.Unmarshal(raw, &result.authProvider) != nil || (result.authProvider != "local" && result.authProvider != "google") {
		return profileInitialisation{}, errors.New("authProvider must be local or google")
	}
	for field, target := range map[string]*any{"email": &result.email, "photoUrl": &result.photoURL} {
		raw, ok := input[field]
		if !ok {
			return profileInitialisation{}, errors.New(field + " is required")
		}
		var value any
		if err := json.Unmarshal(raw, &value); err != nil {
			return profileInitialisation{}, errors.New(field + " must contain a string or null")
		}
		if value != nil {
			if _, ok := value.(string); !ok {
				return profileInitialisation{}, errors.New(field + " must contain a string or null")
			}
		}
		*target = value
	}
	return result, nil
}

func (e *Endpoint) getPublicProfile(w http.ResponseWriter, r *http.Request) {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	_ = principal
	if e.Repository == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "profile_unavailable", "User profiles are temporarily unavailable.")
		return
	}
	uid := r.PathValue("uid")
	data, exists, err := e.Repository.ReadPublic(r.Context(), uid)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "profile_unavailable", "User profiles are temporarily unavailable.")
		return
	}
	if !exists {
		firebaseauth.WriteError(w, http.StatusNotFound, "public_profile_not_found", "The public profile was not found.")
		return
	}
	response := make(map[string]any)
	for field := range publicProfileFields {
		if value, ok := data[field]; ok {
			response[field] = value
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func (e *Endpoint) getPrivateProfile(w http.ResponseWriter, r *http.Request) {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	uid := r.PathValue("uid")
	allowed, err := e.ownerOrGlobalAdmin(r.Context(), principal.UID, uid)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "User authorization is temporarily unavailable.")
		return
	}
	if !allowed {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "Only the profile owner or a global administrator may access private user data.")
		return
	}
	if e.Repository == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "profile_unavailable", "User profiles are temporarily unavailable.")
		return
	}
	data, exists, err := e.Repository.ReadPrivate(r.Context(), uid)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "profile_unavailable", "User profiles are temporarily unavailable.")
		return
	}
	if !exists {
		firebaseauth.WriteError(w, http.StatusNotFound, "private_profile_not_found", "The private profile was not found.")
		return
	}
	writeJSON(w, http.StatusOK, projectPrivateProfile(data))
}

func (e *Endpoint) ownerOrGlobalAdmin(ctx context.Context, callerUID, targetUID string) (bool, error) {
	if callerUID == targetUID {
		return true, nil
	}
	if e.Repository == nil {
		return false, nil
	}
	return e.Repository.IsGlobalAdmin(ctx, callerUID)
}

func (e *Endpoint) patchPublicProfile(w http.ResponseWriter, r *http.Request) {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	uid := r.PathValue("uid")
	allowed, err := e.ownerOrGlobalAdmin(r.Context(), principal.UID, uid)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "User authorization is temporarily unavailable.")
		return
	}
	if !allowed {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "Only the profile owner or a global administrator may update public profiles.")
		return
	}
	if e.Repository == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "profile_unavailable", "User profiles are temporarily unavailable.")
		return
	}
	_, exists, err := e.Repository.ReadPublic(r.Context(), uid)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "profile_unavailable", "User profiles are temporarily unavailable.")
		return
	}
	if !exists {
		firebaseauth.WriteError(w, http.StatusNotFound, "public_profile_not_found", "The public profile was not found.")
		return
	}
	fields, err := decodePublicPatch(r)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusBadRequest, "malformed_write", err.Error())
		return
	}
	if err := e.Repository.PatchPublic(r.Context(), uid, fields); err != nil {
		if errors.Is(err, deletionguard.ErrDeletionInProgress) {
			firebaseauth.WriteError(w, http.StatusConflict, "account_deletion_in_progress", "The profile cannot be updated while account deletion is in progress.")
			return
		}
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "profile_unavailable", "The public profile could not be updated.")
		return
	}
	data, exists, err := e.Repository.ReadPublic(r.Context(), uid)
	if e.writeProfileReadBackFallback(w, r, exists, err, "public profile read-back failed", "public profile missing after update") {
		return
	}
	response := projectPublicProfile(data)
	writeJSON(w, http.StatusOK, response)
}

func (e *Endpoint) patchPrivateProfile(w http.ResponseWriter, r *http.Request) {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	uid := r.PathValue("uid")
	allowed, err := e.ownerOrGlobalAdmin(r.Context(), principal.UID, uid)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "User authorization is temporarily unavailable.")
		return
	}
	if !allowed {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "Only the profile owner or a global administrator may update private user data.")
		return
	}
	if e.Repository == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "profile_unavailable", "User profiles are temporarily unavailable.")
		return
	}
	_, exists, err := e.Repository.ReadPrivate(r.Context(), uid)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "profile_unavailable", "User profiles are temporarily unavailable.")
		return
	}
	if !exists {
		firebaseauth.WriteError(w, http.StatusNotFound, "private_profile_not_found", "The private profile was not found.")
		return
	}
	fields, err := decodePrivatePatch(r)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusBadRequest, "malformed_write", err.Error())
		return
	}
	if err := e.Repository.PatchPrivate(r.Context(), uid, fields); err != nil {
		if errors.Is(err, deletionguard.ErrDeletionInProgress) {
			firebaseauth.WriteError(w, http.StatusConflict, "account_deletion_in_progress", "The profile cannot be updated while account deletion is in progress.")
			return
		}
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "profile_unavailable", "The private profile could not be updated.")
		return
	}
	data, exists, err := e.Repository.ReadPrivate(r.Context(), uid)
	if e.writeProfileReadBackFallback(w, r, exists, err, "private profile read-back failed", "private profile missing after update") {
		return
	}
	response := projectPrivateProfile(data)
	writeJSON(w, http.StatusOK, response)
}

func (e *Endpoint) writeProfileReadBackFallback(w http.ResponseWriter, r *http.Request, exists bool, err error, readFailureMessage, missingMessage string) bool {
	if err == nil && exists {
		return false
	}
	logger := e.Logger
	if logger == nil {
		logger = slog.Default()
	}
	if err != nil {
		logger.ErrorContext(r.Context(), readFailureMessage, "err", err)
	} else {
		logger.WarnContext(r.Context(), missingMessage)
	}
	w.WriteHeader(http.StatusNoContent)
	return true
}

func (e *Endpoint) listUsers(w http.ResponseWriter, r *http.Request) {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	if e.Repository == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "profile_unavailable", "User profiles are temporarily unavailable.")
		return
	}
	allowed, err := e.Repository.IsGlobalAdmin(r.Context(), principal.UID)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "User authorization is temporarily unavailable.")
		return
	}
	if !allowed {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "Global administrator authority is required.")
		return
	}
	records, err := e.Repository.ListUsers(r.Context())
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "profile_unavailable", "User profiles are temporarily unavailable.")
		return
	}
	users := make([]map[string]any, 0, len(records))
	for _, record := range records {
		user := make(map[string]any)
		user["uid"] = record.UID
		for field, value := range projectPublicProfile(record.Fields) {
			user[field] = value
		}
		for field, value := range projectPrivateProfile(record.Fields) {
			user[field] = value
		}
		users = append(users, user)
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func decodePublicPatch(r *http.Request) (map[string]any, error) {
	input, err := decodeObject(r)
	if err != nil {
		return nil, errors.New("request body must be a JSON object")
	}
	fields := make(map[string]any, len(input))
	for field, raw := range input {
		if _, ok := publicProfileFields[field]; !ok {
			return nil, errors.New("request contains an unsupported public-profile field")
		}
		switch field {
		case "name", "photoUrl", "customPhotoUrl":
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				return nil, errors.New("public-profile string fields must contain strings")
			}
			fields[field] = value
		case "votesVisible":
			var value bool
			if err := json.Unmarshal(raw, &value); err != nil {
				return nil, errors.New("votesVisible must contain a boolean")
			}
			fields[field] = value
		}
	}
	return fields, nil
}

func decodePrivatePatch(r *http.Request) (map[string]any, error) {
	input, err := decodeObject(r)
	if err != nil {
		return nil, errors.New("request body must be a JSON object")
	}
	fields := make(map[string]any, len(input))
	for field, raw := range input {
		if _, ok := privateProfileFields[field]; !ok {
			return nil, errors.New("request contains an unsupported private-profile field")
		}
		switch field {
		case "email", "authProvider", "notificationEmail", "defaultArrivalTime":
			var value any
			if string(field) == "defaultArrivalTime" {
				if string(raw) == "null" {
					fields[field] = nil
					continue
				}
			}
			if err := json.Unmarshal(raw, &value); err != nil {
				return nil, errors.New("private-profile string fields must contain strings or null")
			}
			text, ok := value.(string)
			if !ok {
				return nil, errors.New("private-profile string fields must contain strings or null")
			}
			fields[field] = text
		case "notificationEmailEnabled", "openPollEmailEnabled", "webPushEnabled":
			var value bool
			if err := json.Unmarshal(raw, &value); err != nil {
				return nil, errors.New("private-profile boolean fields must contain booleans")
			}
			fields[field] = value
		case "pushPreferences":
			var preferences map[string]json.RawMessage
			if err := json.Unmarshal(raw, &preferences); err != nil || preferences == nil {
				return nil, errors.New("pushPreferences must contain an object")
			}
			for preference, preferenceRaw := range preferences {
				if _, ok := pushPreferenceFields[preference]; !ok {
					return nil, errors.New("request contains an unsupported push-preference field")
				}
				if preference == "eventChatMutedPollIds" {
					var value []string
					if err := json.Unmarshal(preferenceRaw, &value); err != nil {
						return nil, errors.New("eventChatMutedPollIds must contain an array of strings")
					}
					fields["pushPreferences."+preference] = value
					continue
				}
				var value bool
				if err := json.Unmarshal(preferenceRaw, &value); err != nil {
					return nil, errors.New("push-preference fields must contain booleans")
				}
				fields["pushPreferences."+preference] = value
			}
		}
	}
	return fields, nil
}

func projectPublicProfile(data map[string]any) map[string]any {
	response := make(map[string]any)
	for field := range publicProfileFields {
		if value, ok := data[field]; ok {
			response[field] = value
		}
	}
	return response
}

func projectPrivateProfile(data map[string]any) map[string]any {
	response := make(map[string]any)
	for field := range privateProfileFields {
		if value, ok := data[field]; ok {
			if field == "pushPreferences" {
				preferences, valid := value.(map[string]any)
				if !valid {
					continue
				}
				allowed := make(map[string]any, len(preferences))
				for preference := range pushPreferenceFields {
					if setting, exists := preferences[preference]; exists {
						allowed[preference] = setting
					}
				}
				response[field] = allowed
				continue
			}
			response[field] = value
		}
	}
	return response
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	encoded, err := json.Marshal(value)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusInternalServerError, "internal_error", "Unable to encode the response.")
		return
	}
	encoded = append(encoded, '\n')
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if _, err := w.Write(encoded); err != nil {
		slog.Default().Error("account data JSON response write failed", "error", err)
	}
}

func decodeObject(r *http.Request) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	var input map[string]json.RawMessage
	if err := decoder.Decode(&input); err != nil {
		return nil, err
	}
	if input == nil {
		return nil, errors.New("request body must be a JSON object")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, errors.New("request body must contain a single JSON value")
		}
		return nil, err
	}
	if len(input) == 0 {
		return nil, errors.New("request body must not be empty")
	}
	return input, nil
}

func (r *firestoreRepository) ReadPublic(ctx context.Context, uid string) (map[string]any, bool, error) {
	doc, err := r.client.Collection("user-public").Doc(uid).Get(ctx)
	if status.Code(err) == codes.NotFound {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return doc.Data(), true, nil
}

func (r *firestoreRepository) ReadPrivate(ctx context.Context, uid string) (map[string]any, bool, error) {
	doc, err := r.client.Collection("users").Doc(uid).Get(ctx)
	if status.Code(err) == codes.NotFound {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return doc.Data(), true, nil
}

func (r *firestoreRepository) IsGlobalAdmin(ctx context.Context, uid string) (bool, error) {
	doc, err := r.client.Collection("roles").Doc("admin").Get(ctx)
	if status.Code(err) == codes.NotFound {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return doc.Data()[uid] == true, nil
}

func (r *firestoreRepository) PatchPublic(ctx context.Context, uid string, fields map[string]any) error {
	ref := r.client.Collection("user-public").Doc(uid)
	updates := make([]firestore.Update, 0, len(fields))
	for field, value := range fields {
		updates = append(updates, firestore.Update{Path: field, Value: value})
	}
	return r.client.RunTransaction(ctx, func(ctx context.Context, transaction *firestore.Transaction) error {
		if err := deletionguard.Check(ctx, transaction, r.client, uid, time.Now().UTC()); err != nil {
			return err
		}
		if _, err := transaction.Get(ref); status.Code(err) == codes.NotFound {
			return errDocumentMissing
		} else if err != nil {
			return err
		}
		return transaction.Update(ref, updates)
	})
}

func (r *firestoreRepository) PatchPrivate(ctx context.Context, uid string, fields map[string]any) error {
	ref := r.client.Collection("users").Doc(uid)
	updates := make([]firestore.Update, 0, len(fields))
	for field, value := range fields {
		updates = append(updates, firestore.Update{Path: field, Value: value})
	}
	return r.client.RunTransaction(ctx, func(ctx context.Context, transaction *firestore.Transaction) error {
		if err := deletionguard.Check(ctx, transaction, r.client, uid, time.Now().UTC()); err != nil {
			return err
		}
		if _, err := transaction.Get(ref); status.Code(err) == codes.NotFound {
			return errDocumentMissing
		} else if err != nil {
			return err
		}
		return transaction.Update(ref, updates)
	})
}

func (r *firestoreRepository) ChangeMutedMeet(ctx context.Context, uid, meetID string, muted bool) error {
	ref := r.client.Collection("users").Doc(uid)
	value := any(firestore.ArrayRemove(meetID))
	if muted {
		value = firestore.ArrayUnion(meetID)
	}
	return r.client.RunTransaction(ctx, func(ctx context.Context, transaction *firestore.Transaction) error {
		if err := deletionguard.Check(ctx, transaction, r.client, uid, time.Now().UTC()); err != nil {
			return err
		}
		if _, err := transaction.Get(ref); status.Code(err) == codes.NotFound {
			return errDocumentMissing
		} else if err != nil {
			return err
		}
		return transaction.Update(ref, []firestore.Update{{Path: "pushPreferences.eventChatMutedPollIds", Value: value}})
	})
}

func (r *firestoreRepository) RegisterPushEndpoint(ctx context.Context, uid string, registration PushEndpointRegistration) (string, error) {
	endpointID := pushEndpointID(registration.Endpoint)
	profileRef := r.client.Collection("users").Doc(uid)
	endpointRef := profileRef.Collection("push_endpoints").Doc(endpointID)
	err := r.client.RunTransaction(ctx, func(ctx context.Context, transaction *firestore.Transaction) error {
		if _, err := transaction.Get(profileRef); status.Code(err) == codes.NotFound {
			return errDocumentMissing
		} else if err != nil {
			return err
		}
		createdAt := any(firestore.ServerTimestamp)
		current, err := transaction.Get(endpointRef)
		if err == nil {
			currentData := current.Data()
			if existingEndpoint, _ := currentData["endpoint"].(string); existingEndpoint != "" && existingEndpoint != registration.Endpoint {
				return errPushEndpointIDConflict
			}
			if value, exists := currentData["createdAt"]; exists {
				createdAt = value
			}
		} else if status.Code(err) != codes.NotFound {
			return err
		}
		return transaction.Set(endpointRef, map[string]any{
			"endpoint": registration.Endpoint, "p256dh": registration.P256DH, "auth": registration.Auth,
			"active": true, "createdAt": createdAt, "lastSeenAt": firestore.ServerTimestamp, "disabledAt": nil,
			"userAgent": registration.UserAgent, "platform": registration.Platform, "appVersion": registration.AppVersion,
		}, firestore.MergeAll)
	})
	return endpointID, err
}

func (r *firestoreRepository) DeactivatePushEndpoint(ctx context.Context, uid, endpointID string) error {
	profileRef := r.client.Collection("users").Doc(uid)
	endpointRef := profileRef.Collection("push_endpoints").Doc(endpointID)
	return r.client.RunTransaction(ctx, func(ctx context.Context, transaction *firestore.Transaction) error {
		if err := deletionguard.Check(ctx, transaction, r.client, uid, time.Now().UTC()); err != nil {
			return err
		}
		if _, err := transaction.Get(profileRef); status.Code(err) == codes.NotFound {
			return errDocumentMissing
		} else if err != nil {
			return err
		}
		if _, err := transaction.Get(endpointRef); status.Code(err) == codes.NotFound {
			return nil
		} else if err != nil {
			return err
		}
		return transaction.Update(endpointRef, []firestore.Update{
			{Path: "active", Value: false},
			{Path: "disabledAt", Value: firestore.ServerTimestamp},
			{Path: "lastSeenAt", Value: firestore.ServerTimestamp},
		})
	})
}

func (r *firestoreRepository) EnsureProfiles(ctx context.Context, uid string, private, public map[string]any) error {
	privateRef := r.client.Collection("users").Doc(uid)
	publicRef := r.client.Collection("user-public").Doc(uid)
	return r.client.RunTransaction(ctx, func(ctx context.Context, transaction *firestore.Transaction) error {
		if err := deletionguard.Check(ctx, transaction, r.client, uid, time.Now().UTC()); err != nil {
			return err
		}
		_, privateErr := transaction.Get(privateRef)
		privateExists := privateErr == nil
		if privateErr != nil && status.Code(privateErr) != codes.NotFound {
			return privateErr
		}
		_, publicErr := transaction.Get(publicRef)
		publicExists := publicErr == nil
		if publicErr != nil && status.Code(publicErr) != codes.NotFound {
			return publicErr
		}
		if !privateExists {
			if err := transaction.Create(privateRef, private); err != nil {
				return err
			}
		}
		if !publicExists {
			if err := transaction.Create(publicRef, public); err != nil {
				return err
			}
		}
		return nil
	})
}

type firestorePublicProfileStream struct {
	iterator *firestore.QuerySnapshotIterator
}

func (r *firestoreRepository) WatchPublicProfiles(ctx context.Context) (PublicProfileStream, error) {
	return &firestorePublicProfileStream{iterator: r.client.Collection("user-public").Snapshots(ctx)}, nil
}

func (s *firestorePublicProfileStream) Initial() ([]UserRecord, error) {
	snapshot, err := s.iterator.Next()
	if err != nil {
		return nil, err
	}
	users := make([]UserRecord, 0, len(snapshot.Changes))
	for _, change := range snapshot.Changes {
		if change.Kind != firestore.DocumentRemoved {
			users = append(users, UserRecord{UID: change.Doc.Ref.ID, Fields: change.Doc.Data()})
		}
	}
	return users, nil
}

func (s *firestorePublicProfileStream) Next() ([]PublicProfileChange, error) {
	snapshot, err := s.iterator.Next()
	if err != nil {
		return nil, err
	}
	changes := make([]PublicProfileChange, 0, len(snapshot.Changes))
	for _, change := range snapshot.Changes {
		kind := ""
		switch change.Kind {
		case firestore.DocumentAdded:
			kind = "added"
		case firestore.DocumentModified:
			kind = "modified"
		case firestore.DocumentRemoved:
			kind = "removed"
		}
		changes = append(changes, PublicProfileChange{Kind: kind, Record: UserRecord{UID: change.Doc.Ref.ID, Fields: change.Doc.Data()}})
	}
	return changes, nil
}

func (s *firestorePublicProfileStream) Stop() {
	s.iterator.Stop()
}

func (r *firestoreRepository) ListUsers(ctx context.Context) ([]UserRecord, error) {
	users := make(map[string]map[string]any)
	privateSnapshots, err := r.client.Collection("users").Documents(ctx).GetAll()
	if err != nil {
		return nil, err
	}
	for _, snapshot := range privateSnapshots {
		users[snapshot.Ref.ID] = snapshot.Data()
	}
	publicSnapshots, err := r.client.Collection("user-public").Documents(ctx).GetAll()
	if err != nil {
		return nil, err
	}
	for _, snapshot := range publicSnapshots {
		data := users[snapshot.Ref.ID]
		if data == nil {
			data = make(map[string]any)
		}
		for field, value := range snapshot.Data() {
			data[field] = value
		}
		users[snapshot.Ref.ID] = data
	}
	result := make([]UserRecord, 0, len(users))
	for uid, fields := range users {
		result = append(result, UserRecord{UID: uid, Fields: fields})
	}
	return result, nil
}

var (
	errDocumentMissing        = errors.New("document missing")
	errPushEndpointIDConflict = errors.New("push endpoint ID conflict")
)
