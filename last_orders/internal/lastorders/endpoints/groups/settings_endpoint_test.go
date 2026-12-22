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

func ptr(value string) *string {
	return &value
}
