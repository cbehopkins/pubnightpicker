package groups

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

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

type AutomaticMeetCompletionSchedule struct {
	Frequency string `json:"frequency"`
	Interval  int    `json:"interval"`
	Time      string `json:"time"`
	Timezone  string `json:"timezone"`
	Weekdays  []int  `json:"weekdays,omitempty"`
	MonthDay  *int   `json:"month_day,omitempty"`
	Weekday   *int   `json:"weekday,omitempty"`
	Nth       *int   `json:"nth,omitempty"`
	Month     *int   `json:"month,omitempty"`
}

type Settings struct {
	MeetCompleteTemplate            *string                          `json:"meet_complete_template,omitempty"`
	DefaultLocationID               *string                          `json:"default_location_id,omitempty"`
	AutomaticMeetCompletionSchedule *AutomaticMeetCompletionSchedule `json:"automatic_meet_completion_schedule,omitempty"`
}

var ErrSettingsNotFound = errors.New("group settings not found")
var ErrInvalidLocationReference = errors.New("default Location reference is unknown or tombstoned")
var ErrInvalidSettingsPatch = errors.New("group settings patch must contain a supported field")

type SettingsPatch struct {
	MeetCompleteTemplate                 *string
	ClearMeetCompleteTemplate            bool
	DefaultLocationID                    *string
	ClearDefaultLocation                 bool
	AutomaticMeetCompletionSchedule      *AutomaticMeetCompletionSchedule
	ClearAutomaticMeetCompletionSchedule bool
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
	writeJSON(w, http.StatusOK, struct {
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
		if field != "meet_complete_template" && field != "default_location_id" && field != "automatic_meet_completion_schedule" {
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
	if raw, exists := input["automatic_meet_completion_schedule"]; exists {
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			patch.ClearAutomaticMeetCompletionSchedule = true
		} else {
			schedule, err := decodeAutomaticMeetCompletionSchedule(raw)
			if err != nil {
				return SettingsPatch{}, err
			}
			patch.AutomaticMeetCompletionSchedule = &schedule
		}
	}
	return patch, nil
}

func decodeAutomaticMeetCompletionSchedule(raw json.RawMessage) (AutomaticMeetCompletionSchedule, error) {
	var input map[string]json.RawMessage
	if err := json.Unmarshal(raw, &input); err != nil || input == nil {
		return AutomaticMeetCompletionSchedule{}, errors.New("automatic_meet_completion_schedule must be an object or null")
	}
	allowed := map[string]bool{
		"frequency": true, "interval": true, "time": true, "timezone": true,
		"weekdays": true, "month_day": true, "weekday": true, "nth": true, "month": true,
	}
	for field := range input {
		if !allowed[field] {
			return AutomaticMeetCompletionSchedule{}, errors.New("automatic_meet_completion_schedule contains unknown field " + field)
		}
	}

	var schedule AutomaticMeetCompletionSchedule
	if err := json.Unmarshal(input["frequency"], &schedule.Frequency); err != nil || schedule.Frequency == "" {
		return AutomaticMeetCompletionSchedule{}, errors.New("automatic_meet_completion_schedule.frequency is required")
	}
	schedule.Interval = 1
	if rawInterval, exists := input["interval"]; exists {
		if err := json.Unmarshal(rawInterval, &schedule.Interval); err != nil || schedule.Interval < 1 {
			return AutomaticMeetCompletionSchedule{}, errors.New("automatic_meet_completion_schedule.interval must be an integer at least 1")
		}
	}
	if err := json.Unmarshal(input["time"], &schedule.Time); err != nil || !validWallClockTime(schedule.Time) {
		return AutomaticMeetCompletionSchedule{}, errors.New("automatic_meet_completion_schedule.time must be a 24-hour HH:MM value")
	}
	if err := json.Unmarshal(input["timezone"], &schedule.Timezone); err != nil || !validIANATimezone(schedule.Timezone) {
		return AutomaticMeetCompletionSchedule{}, errors.New("automatic_meet_completion_schedule.timezone must be a valid IANA timezone")
	}

	_, hasWeekdays := input["weekdays"]
	if rawWeekdays, exists := input["weekdays"]; exists {
		if bytes.Equal(bytes.TrimSpace(rawWeekdays), []byte("null")) {
			return AutomaticMeetCompletionSchedule{}, errors.New("automatic_meet_completion_schedule.weekdays must be an integer array")
		}
		if err := json.Unmarshal(rawWeekdays, &schedule.Weekdays); err != nil {
			return AutomaticMeetCompletionSchedule{}, errors.New("automatic_meet_completion_schedule.weekdays must be an integer array")
		}
	}
	_, hasMonthDay := input["month_day"]
	if rawMonthDay, exists := input["month_day"]; exists {
		value, err := decodeScheduleInt(rawMonthDay)
		if err != nil {
			return AutomaticMeetCompletionSchedule{}, errors.New("automatic_meet_completion_schedule.month_day must be an integer")
		}
		schedule.MonthDay = &value
	}
	_, hasWeekday := input["weekday"]
	if rawWeekday, exists := input["weekday"]; exists {
		value, err := decodeScheduleInt(rawWeekday)
		if err != nil {
			return AutomaticMeetCompletionSchedule{}, errors.New("automatic_meet_completion_schedule.weekday must be an integer")
		}
		schedule.Weekday = &value
	}
	_, hasNth := input["nth"]
	if rawNth, exists := input["nth"]; exists {
		value, err := decodeScheduleInt(rawNth)
		if err != nil {
			return AutomaticMeetCompletionSchedule{}, errors.New("automatic_meet_completion_schedule.nth must be an integer")
		}
		schedule.Nth = &value
	}
	_, hasMonth := input["month"]
	if rawMonth, exists := input["month"]; exists {
		value, err := decodeScheduleInt(rawMonth)
		if err != nil {
			return AutomaticMeetCompletionSchedule{}, errors.New("automatic_meet_completion_schedule.month must be an integer")
		}
		schedule.Month = &value
	}

	switch schedule.Frequency {
	case "daily":
		if hasWeekdays || hasMonthDay || hasWeekday || hasNth || hasMonth {
			return AutomaticMeetCompletionSchedule{}, errors.New("daily schedule cannot contain weekday or month fields")
		}
	case "weekly":
		if len(schedule.Weekdays) == 0 {
			return AutomaticMeetCompletionSchedule{}, errors.New("weekly schedule requires weekdays")
		}
		seen := map[int]bool{}
		for _, weekday := range schedule.Weekdays {
			if weekday < 0 || weekday > 6 || seen[weekday] {
				return AutomaticMeetCompletionSchedule{}, errors.New("weekdays must contain unique integers from 0 through 6")
			}
			seen[weekday] = true
		}
		if hasMonthDay || hasWeekday || hasNth || hasMonth {
			return AutomaticMeetCompletionSchedule{}, errors.New("weekly schedule has invalid month or weekday fields")
		}
	case "monthly":
		if schedule.MonthDay != nil {
			if *schedule.MonthDay < 1 || *schedule.MonthDay > 31 || schedule.Weekday != nil || schedule.Nth != nil || schedule.Month != nil {
				return AutomaticMeetCompletionSchedule{}, errors.New("monthly schedule requires month_day or weekday plus nth")
			}
		} else {
			if schedule.Weekday == nil || schedule.Nth == nil || *schedule.Weekday < 0 || *schedule.Weekday > 6 || (*schedule.Nth != -1 && (*schedule.Nth < 1 || *schedule.Nth > 5)) || schedule.Month != nil {
				return AutomaticMeetCompletionSchedule{}, errors.New("monthly schedule requires month_day or weekday plus nth")
			}
		}
		if hasWeekdays {
			return AutomaticMeetCompletionSchedule{}, errors.New("monthly schedule cannot contain weekdays")
		}
	case "yearly":
		if schedule.Month == nil || *schedule.Month < 1 || *schedule.Month > 12 {
			return AutomaticMeetCompletionSchedule{}, errors.New("yearly schedule requires month from 1 through 12")
		}
		if hasWeekdays {
			return AutomaticMeetCompletionSchedule{}, errors.New("yearly schedule cannot contain weekdays")
		}
		if schedule.MonthDay != nil {
			if *schedule.MonthDay < 1 || *schedule.MonthDay > 31 || schedule.Weekday != nil || schedule.Nth != nil {
				return AutomaticMeetCompletionSchedule{}, errors.New("yearly schedule requires month_day or weekday plus nth")
			}
		} else if schedule.Weekday == nil || schedule.Nth == nil || *schedule.Weekday < 0 || *schedule.Weekday > 6 || (*schedule.Nth != -1 && (*schedule.Nth < 1 || *schedule.Nth > 5)) {
			return AutomaticMeetCompletionSchedule{}, errors.New("yearly schedule requires month_day or weekday plus nth")
		}
	default:
		return AutomaticMeetCompletionSchedule{}, errors.New("automatic_meet_completion_schedule.frequency must be daily, weekly, monthly or yearly")
	}
	return schedule, nil
}

func decodeScheduleInt(raw json.RawMessage) (int, error) {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return 0, errors.New("schedule integer cannot be null")
	}
	var value int
	if err := json.Unmarshal(raw, &value); err != nil {
		return 0, err
	}
	return value, nil
}

func validWallClockTime(value string) bool {
	if len(value) != 5 || value[2] != ':' {
		return false
	}
	parsed, err := time.Parse("15:04", value)
	return err == nil && parsed.Format("15:04") == value
}

func validIANATimezone(value string) bool {
	if value == "" || value == "Local" || strings.Contains(value, "\\") {
		return false
	}
	_, err := time.LoadLocation(value)
	return err == nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	encoded, err := json.Marshal(value)
	if err != nil {
		slog.Default().Error("group JSON response encoding failed", "error", err)
		firebaseauth.WriteError(w, http.StatusInternalServerError, "internal_error", "Unable to encode the response.")
		return
	}
	encoded = append(encoded, '\n')
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if _, err := w.Write(encoded); err != nil {
		slog.Default().Error("group JSON response write failed", "error", err)
	}
}

func writeSettingsJSON(w http.ResponseWriter, status int, settings Settings) {
	writeJSON(w, status, settings)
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
	writeJSON(w, http.StatusOK, response)
}
