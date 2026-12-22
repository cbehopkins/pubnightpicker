package groups

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"last_orders/internal/lastorders/components/deletionguard"
	"last_orders/internal/lastorders/components/firebaseauth"
	"last_orders/internal/lastorders/components/groupcache"
)

type reader interface {
	ListPublic(context.Context, *string) ([]groupcache.Group, error)
}

type membershipWriter interface {
	EnsureMember(context.Context, string, string) error
}

type Settings struct {
	MeetCompleteTemplate *string `json:"meet_complete_template,omitempty"`
	DefaultLocationID    *string `json:"default_location_id,omitempty"`
}

var ErrSettingsNotFound = errors.New("group settings not found")
var ErrInvalidLocationReference = errors.New("default Location reference is unknown or tombstoned")
var ErrInvalidSettingsPatch = errors.New("Group settings patch must contain a supported field")

type SettingsPatch struct {
	MeetCompleteTemplate      *string
	ClearMeetCompleteTemplate bool
	DefaultLocationID         *string
	ClearDefaultLocation      bool
}

type settingsStore interface {
	CanManage(context.Context, string, string) (bool, error)
	Get(context.Context, string) (Settings, error)
	Patch(context.Context, string, SettingsPatch) (Settings, error)
	GetDefaultLocation(context.Context, string) (*string, error)
}

type Endpoint struct {
	Reader     reader
	Auth       firebaseauth.Verifier
	Membership membershipWriter
	Settings   settingsStore
}

type group struct {
	ID         groupcache.GroupID    `json:"id"`
	Name       string                `json:"name"`
	Visibility groupcache.Visibility `json:"visibility"`
}

func (e *Endpoint) Register(mux *http.ServeMux) {
	mux.Handle("GET /api/groups", firebaseauth.OptionalMiddleware(e.Auth, http.HandlerFunc(e.list)))
	mux.Handle("PUT /api/groups/{group_id}/members/{user_id}", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.join)))
	mux.Handle("GET /api/groups/{group_id}/default-location", http.HandlerFunc(e.getDefaultLocation))
	mux.Handle("GET /api/groups/{group_id}/settings", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.getSettings)))
	mux.Handle("PATCH /api/groups/{group_id}/settings", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.patchSettings)))
}

func (e *Endpoint) join(w http.ResponseWriter, r *http.Request) {
	groupID := r.PathValue("group_id")
	if strings.Contains(groupID, "/") || groupID == "." || groupID == ".." {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The Group ID is invalid.")
		return
	}
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok || principal.UID != r.PathValue("user_id") {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "You can only join a Group as yourself.")
		return
	}
	if e.Membership == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "membership_unavailable", "Group membership is temporarily unavailable.")
		return
	}
	err := e.Membership.EnsureMember(r.Context(), groupID, principal.UID)
	switch {
	case errors.Is(err, errGroupNotFound):
		firebaseauth.WriteError(w, http.StatusNotFound, "not_found", "Group not found.")
	case errors.Is(err, errPrivateGroup):
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "You do not have permission to join this Group.")
	case errors.Is(err, deletionguard.ErrDeletionInProgress):
		firebaseauth.WriteError(w, http.StatusConflict, "account_deletion_in_progress", "Group membership is unavailable while account deletion is in progress.")
	case err != nil:
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "membership_unavailable", "Group membership is temporarily unavailable.")
	default:
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	}
}

func (e *Endpoint) authoriseSettings(w http.ResponseWriter, r *http.Request) (string, bool) {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return "", false
	}
	if e.Settings == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "settings_unavailable", "Group settings are temporarily unavailable.")
		return "", false
	}
	groupID := r.PathValue("group_id")
	allowed, err := e.Settings.CanManage(r.Context(), principal.UID, groupID)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusInternalServerError, "permission_unavailable", "Unable to verify Group settings permission.")
		return "", false
	}
	if !allowed {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "Group administrator authority is required.")
		return "", false
	}
	return groupID, true
}

func (e *Endpoint) getDefaultLocation(w http.ResponseWriter, r *http.Request) {
	if e.Settings == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "settings_unavailable", "Group settings are temporarily unavailable.")
		return
	}
	locationID, err := e.Settings.GetDefaultLocation(r.Context(), r.PathValue("group_id"))
	if errors.Is(err, ErrSettingsNotFound) {
		firebaseauth.WriteError(w, http.StatusNotFound, "group_not_found", "Group not found.")
		return
	}
	if err != nil {
		firebaseauth.WriteError(w, http.StatusInternalServerError, "internal_error", "Unable to read the default Location.")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(struct {
		LocationID *string `json:"location_id"`
	}{LocationID: locationID})
}

func (e *Endpoint) getSettings(w http.ResponseWriter, r *http.Request) {
	groupID, ok := e.authoriseSettings(w, r)
	if !ok {
		return
	}
	settings, err := e.Settings.Get(r.Context(), groupID)
	if errors.Is(err, ErrSettingsNotFound) {
		firebaseauth.WriteError(w, http.StatusNotFound, "group_not_found", "Group not found.")
		return
	}
	if err != nil {
		firebaseauth.WriteError(w, http.StatusInternalServerError, "internal_error", "Unable to read Group settings.")
		return
	}
	writeSettingsJSON(w, http.StatusOK, settings)
}

func (e *Endpoint) patchSettings(w http.ResponseWriter, r *http.Request) {
	groupID, ok := e.authoriseSettings(w, r)
	if !ok {
		return
	}
	patch, err := decodeSettingsPatch(r)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_settings", err.Error())
		return
	}
	settings, err := e.Settings.Patch(r.Context(), groupID, patch)
	if errors.Is(err, ErrInvalidLocationReference) {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_location_reference", "The default Location must identify an active Location.")
		return
	}
	if errors.Is(err, ErrSettingsNotFound) {
		firebaseauth.WriteError(w, http.StatusNotFound, "group_not_found", "Group not found.")
		return
	}
	if err != nil {
		firebaseauth.WriteError(w, http.StatusInternalServerError, "internal_error", "Unable to update Group settings.")
		return
	}
	writeSettingsJSON(w, http.StatusOK, settings)
}

func decodeSettingsPatch(r *http.Request) (SettingsPatch, error) {
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	var input map[string]json.RawMessage
	if err := decoder.Decode(&input); err != nil || input == nil {
		return SettingsPatch{}, errors.New("request body must be a JSON object")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return SettingsPatch{}, errors.New("request body must contain one JSON value")
	}
	if len(input) == 0 {
		return SettingsPatch{}, ErrInvalidSettingsPatch
	}
	for field := range input {
		if field != "meet_complete_template" && field != "default_location_id" {
			return SettingsPatch{}, ErrInvalidSettingsPatch
		}
	}
	var patch SettingsPatch
	if raw, exists := input["meet_complete_template"]; exists {
		if string(raw) == "null" {
			patch.ClearMeetCompleteTemplate = true
		} else {
			var template string
			if err := json.Unmarshal(raw, &template); err != nil {
				return SettingsPatch{}, errors.New("meet_complete_template must be a string or null")
			}
			patch.MeetCompleteTemplate = &template
		}
	}
	if raw, exists := input["default_location_id"]; exists {
		if string(raw) == "null" {
			patch.ClearDefaultLocation = true
		} else {
			var locationID string
			if err := json.Unmarshal(raw, &locationID); err != nil || strings.TrimSpace(locationID) == "" {
				return SettingsPatch{}, errors.New("default_location_id must be a non-empty string or null")
			}
			locationID = strings.TrimSpace(locationID)
			patch.DefaultLocationID = &locationID
		}
	}
	return patch, nil
}

func writeSettingsJSON(w http.ResponseWriter, status int, settings Settings) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(settings)
}

func (e *Endpoint) list(w http.ResponseWriter, r *http.Request) {
	var exactName *string
	if names, exists := r.URL.Query()["name"]; exists {
		name := ""
		if len(names) > 0 {
			name = names[0]
		}
		exactName = &name
	}
	groups, err := e.Reader.ListPublic(r.Context(), exactName)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusInternalServerError, "internal_error", "Unable to list Groups.")
		return
	}
	response := struct {
		Groups []group `json:"groups"`
	}{Groups: make([]group, 0, len(groups))}
	for _, item := range groups {
		response.Groups = append(response.Groups, group{ID: item.ID, Name: item.Name, Visibility: item.Visibility})
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(response)
}
