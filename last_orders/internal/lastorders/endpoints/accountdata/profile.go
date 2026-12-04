package accountdata

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"cloud.google.com/go/firestore"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"last_orders/internal/lastorders/components/deletionguard"
	"last_orders/internal/lastorders/components/firebaseauth"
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

type Repository interface {
	ReadPublic(context.Context, string) (map[string]any, bool, error)
	ReadPrivate(context.Context, string) (map[string]any, bool, error)
	IsGlobalAdmin(context.Context, string) (bool, error)
	PatchPublic(context.Context, string, map[string]any) error
	PatchPrivate(context.Context, string, map[string]any) error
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
	mux.Handle("GET /api/users/{uid}/public-profile", firebaseauth.Middleware(auth, http.HandlerFunc(e.getPublicProfile)))
	mux.Handle("PATCH /api/users/{uid}/public-profile", firebaseauth.Middleware(auth, http.HandlerFunc(e.patchPublicProfile)))
	mux.Handle("GET /api/users/{uid}/private-profile", firebaseauth.Middleware(auth, http.HandlerFunc(e.getPrivateProfile)))
	mux.Handle("PATCH /api/users/{uid}/private-profile", firebaseauth.Middleware(auth, http.HandlerFunc(e.patchPrivateProfile)))
	mux.Handle("GET /api/admin/users", firebaseauth.Middleware(auth, http.HandlerFunc(e.listUsers)))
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
	response := make(map[string]any)
	for field := range privateProfileFields {
		if value, ok := data[field]; ok {
			response[field] = value
		}
	}
	writeJSON(w, http.StatusOK, response)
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
	data, _, _ := e.Repository.ReadPublic(r.Context(), uid)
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
	data, _, _ := e.Repository.ReadPrivate(r.Context(), uid)
	response := projectPrivateProfile(data)
	writeJSON(w, http.StatusOK, response)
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
			response[field] = value
		}
	}
	return response
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func decodeObject(r *http.Request) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	var input map[string]json.RawMessage
	if err := decoder.Decode(&input); err != nil || input == nil {
		return nil, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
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

var errDocumentMissing = errors.New("document missing")
