package groups

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"last_orders/internal/lastorders/components/firebaseauth"
)

type settingsTestStore struct {
	allowed  bool
	settings Settings
}

func (store *settingsTestStore) CanManage(context.Context, string, string) (bool, error) {
	return store.allowed, nil
}

func (store *settingsTestStore) Get(context.Context, string) (Settings, error) {
	return store.settings, nil
}

func (store *settingsTestStore) GetDefaultLocation(context.Context, string) (*string, error) {
	return store.settings.DefaultLocationID, nil
}

func (store *settingsTestStore) Patch(_ context.Context, _ string, patch SettingsPatch) (Settings, error) {
	if patch.MeetCompleteTemplate != nil {
		store.settings.MeetCompleteTemplate = patch.MeetCompleteTemplate
	}
	if patch.AutomaticMeetCompletionSchedule != nil {
		store.settings.AutomaticMeetCompletionSchedule = patch.AutomaticMeetCompletionSchedule
	}
	if patch.ClearAutomaticMeetCompletionSchedule {
		store.settings.AutomaticMeetCompletionSchedule = nil
	}
	if patch.DefaultLocationID != nil {
		store.settings.DefaultLocationID = patch.DefaultLocationID
	}
	if patch.ClearMeetCompleteTemplate {
		store.settings.MeetCompleteTemplate = nil
	}
	if patch.ClearDefaultLocation {
		store.settings.DefaultLocationID = nil
	}
	return store.settings, nil
}

type settingsTestVerifier struct{}

func (settingsTestVerifier) Verify(context.Context, string) (firebaseauth.Principal, error) {
	return firebaseauth.Principal{UID: "group-admin"}, nil
}

func TestPublicDefaultLocationReadReturnsPurposeLimitedData(t *testing.T) {
	store := &settingsTestStore{allowed: false, settings: Settings{DefaultLocationID: ptr("location-a")}}
	mux := http.NewServeMux()
	(&Endpoint{Settings: store, Auth: settingsTestVerifier{}}).Register(mux)

	request := httptest.NewRequest(http.MethodGet, "/api/groups/group-a/default-location", nil)
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", response.Code, response.Body.String())
	}
	var got struct {
		LocationID *string `json:"location_id"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.LocationID == nil || *got.LocationID != "location-a" {
		t.Fatalf("location_id = %#v, want location-a", got.LocationID)
	}
}

func TestGroupSettingsPatchPreservesTemplateWhenFieldIsOmitted(t *testing.T) {
	store := &settingsTestStore{allowed: true, settings: Settings{MeetCompleteTemplate: ptr("Existing template")}}
	mux := http.NewServeMux()
	(&Endpoint{Settings: store, Auth: settingsTestVerifier{}}).Register(mux)

	request := httptest.NewRequest(http.MethodPatch, "/api/groups/group-a/settings", strings.NewReader(`{"meet_complete_template":"Updated template"}`))
	request.Header.Set("Authorization", "Bearer test-token")
	request.Header.Set("Content-Type", "application/merge-patch+json")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", response.Code, response.Body.String())
	}
	var got Settings
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.MeetCompleteTemplate == nil || *got.MeetCompleteTemplate != "Updated template" {
		t.Fatalf("template = %#v, want updated template", got.MeetCompleteTemplate)
	}
}

func TestGroupSettingsPatchSetsDefaultLocationAndPreservesTemplate(t *testing.T) {
	store := &settingsTestStore{allowed: true, settings: Settings{MeetCompleteTemplate: ptr("Existing template")}}
	mux := http.NewServeMux()
	(&Endpoint{Settings: store, Auth: settingsTestVerifier{}}).Register(mux)

	request := httptest.NewRequest(http.MethodPatch, "/api/groups/group-a/settings", strings.NewReader(`{"default_location_id":"location-a"}`))
	request.Header.Set("Authorization", "Bearer test-token")
	request.Header.Set("Content-Type", "application/merge-patch+json")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", response.Code, response.Body.String())
	}
	var got Settings
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.DefaultLocationID == nil || *got.DefaultLocationID != "location-a" {
		t.Fatalf("default location = %#v, want location-a", got.DefaultLocationID)
	}
	if got.MeetCompleteTemplate == nil || *got.MeetCompleteTemplate != "Existing template" {
		t.Fatalf("template = %#v, want preserved template", got.MeetCompleteTemplate)
	}
}

func TestGroupSettingsPatchSetsWeeklyAutomaticCompletionSchedule(t *testing.T) {
	store := &settingsTestStore{allowed: true}
	mux := http.NewServeMux()
	(&Endpoint{Settings: store, Auth: settingsTestVerifier{}}).Register(mux)

	request := httptest.NewRequest(http.MethodPatch, "/api/groups/group-a/settings", strings.NewReader(`{"automatic_meet_completion_schedule":{"frequency":"weekly","interval":2,"weekdays":[0,2],"time":"16:30","timezone":"Europe/London"}}`))
	request.Header.Set("Authorization", "Bearer test-token")
	request.Header.Set("Content-Type", "application/merge-patch+json")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", response.Code, response.Body.String())
	}
	var got Settings
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.AutomaticMeetCompletionSchedule == nil {
		t.Fatal("automatic_meet_completion_schedule = nil, want schedule")
	}
	schedule := got.AutomaticMeetCompletionSchedule
	if schedule.Frequency != "weekly" || schedule.Interval != 2 || schedule.Time != "16:30" || schedule.Timezone != "Europe/London" {
		t.Fatalf("schedule = %#v", schedule)
	}
	if len(schedule.Weekdays) != 2 || schedule.Weekdays[0] != 0 || schedule.Weekdays[1] != 2 {
		t.Fatalf("weekdays = %#v, want [0 2]", schedule.Weekdays)
	}
}

func TestGroupSettingsPatchRemovesScheduleAndPreservesTemplate(t *testing.T) {
	store := &settingsTestStore{
		allowed: true,
		settings: Settings{
			MeetCompleteTemplate: ptr("Existing template"),
			AutomaticMeetCompletionSchedule: &AutomaticMeetCompletionSchedule{
				Frequency: "daily", Interval: 1, Time: "16:00", Timezone: "Europe/London",
			},
		},
	}
	mux := http.NewServeMux()
	(&Endpoint{Settings: store, Auth: settingsTestVerifier{}}).Register(mux)

	request := httptest.NewRequest(http.MethodPatch, "/api/groups/group-a/settings", strings.NewReader(`{"automatic_meet_completion_schedule":null}`))
	request.Header.Set("Authorization", "Bearer test-token")
	request.Header.Set("Content-Type", "application/merge-patch+json")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", response.Code, response.Body.String())
	}
	var got Settings
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.AutomaticMeetCompletionSchedule != nil {
		t.Fatalf("automatic_meet_completion_schedule = %#v, want omitted", got.AutomaticMeetCompletionSchedule)
	}
	if got.MeetCompleteTemplate == nil || *got.MeetCompleteTemplate != "Existing template" {
		t.Fatalf("template = %#v, want preserved", got.MeetCompleteTemplate)
	}
}

func TestGroupSettingsPatchRejectsInvalidAutomaticCompletionSchedules(t *testing.T) {
	cases := map[string]string{
		"unknown field":                 `{"automatic_meet_completion_schedule":{"frequency":"daily","time":"16:00","timezone":"UTC","start_date":"2026-01-01"}}`,
		"invalid frequency":             `{"automatic_meet_completion_schedule":{"frequency":"hourly","time":"16:00","timezone":"UTC"}}`,
		"invalid time":                  `{"automatic_meet_completion_schedule":{"frequency":"daily","time":"24:00","timezone":"UTC"}}`,
		"invalid timezone":              `{"automatic_meet_completion_schedule":{"frequency":"daily","time":"16:00","timezone":"Mars/Olympus"}}`,
		"weekly missing weekdays":       `{"automatic_meet_completion_schedule":{"frequency":"weekly","time":"16:00","timezone":"UTC"}}`,
		"daily extra weekday":           `{"automatic_meet_completion_schedule":{"frequency":"daily","time":"16:00","timezone":"UTC","weekdays":[0]}}`,
		"monthly missing selector":      `{"automatic_meet_completion_schedule":{"frequency":"monthly","time":"16:00","timezone":"UTC"}}`,
		"monthly conflicting selectors": `{"automatic_meet_completion_schedule":{"frequency":"monthly","time":"16:00","timezone":"UTC","month_day":15,"weekday":0,"nth":1}}`,
		"yearly missing month":          `{"automatic_meet_completion_schedule":{"frequency":"yearly","time":"16:00","timezone":"UTC","month_day":15}}`,
	}

	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			store := &settingsTestStore{allowed: true}
			mux := http.NewServeMux()
			(&Endpoint{Settings: store, Auth: settingsTestVerifier{}}).Register(mux)
			request := httptest.NewRequest(http.MethodPatch, "/api/groups/group-a/settings", strings.NewReader(body))
			request.Header.Set("Authorization", "Bearer test-token")
			request.Header.Set("Content-Type", "application/merge-patch+json")
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", response.Code, response.Body.String())
			}
			if !strings.Contains(response.Body.String(), `"code":"invalid_settings"`) {
				t.Fatalf("body = %s, want invalid_settings", response.Body.String())
			}
		})
	}
}

func ptr(value string) *string {
	return &value
}
