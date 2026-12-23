package locations

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"last_orders/internal/lastorders/components/firebaseauth"
)

type testStore struct {
	locations []Location
	canEdit   bool
	writes    int
}

func (store *testStore) List(context.Context) ([]Location, error) {
	return store.locations, nil
}

func (store *testStore) Get(_ context.Context, id string) (Location, error) {
	for _, location := range store.locations {
		if location.ID == id {
			return location, nil
		}
	}
	return Location{}, ErrNotFound
}

func (store *testStore) CanEdit(context.Context, string) (bool, error) {
	return store.canEdit, nil
}

func (store *testStore) Create(_ context.Context, write Write) (Location, error) {
	store.writes++
	location := Location{ID: "created", Name: write.Name, MapURL: write.MapURL}
	store.locations = append(store.locations, location)
	return location, nil
}

func (store *testStore) Update(_ context.Context, id string, patch Patch) (Location, error) {
	store.writes++
	for index, location := range store.locations {
		if location.ID != id {
			continue
		}
		if patch.Name != nil {
			location.Name = *patch.Name
		}
		if patch.MapURL != nil {
			location.MapURL = patch.MapURL
		}
		if patch.ClearMapURL {
			location.MapURL = nil
		}
		store.locations[index] = location
		return location, nil
	}
	return Location{}, ErrNotFound
}

func (store *testStore) Delete(_ context.Context, id string) error {
	store.writes++
	for index, location := range store.locations {
		if location.ID == id {
			now := time.Now().UTC()
			location.DeletedAt = &now
			store.locations[index] = location
			return nil
		}
	}
	return ErrNotFound
}

type testVerifier struct{}

func (testVerifier) Verify(_ context.Context, token string) (firebaseauth.Principal, error) {
	if token != "valid" {
		return firebaseauth.Principal{}, firebaseauth.ErrUnauthenticated
	}
	return firebaseauth.Principal{UID: "user-1"}, nil
}

func TestPublicReadsHideTombstonesFromListButResolveByID(t *testing.T) {
	deletedAt := time.Date(2026, time.December, 22, 12, 0, 0, 0, time.UTC)
	store := &testStore{locations: []Location{
		{ID: "active", Name: "Cambridge", MapURL: stringPointer("https://maps.example/cambridge")},
		{ID: "retired", Name: "Histon", DeletedAt: &deletedAt},
	}}
	endpoint := &Endpoint{Store: store, Auth: testVerifier{}}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	list := httptest.NewRecorder()
	mux.ServeHTTP(list, httptest.NewRequest(http.MethodGet, "/api/locations", nil))
	if list.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", list.Code, list.Body)
	}
	var page listResponse
	if err := json.Unmarshal(list.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Locations) != 1 || page.Locations[0].ID != "active" {
		t.Fatalf("listed locations=%+v, want only the active location", page.Locations)
	}

	get := httptest.NewRecorder()
	mux.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/api/locations/retired", nil))
	if get.Code != http.StatusOK {
		t.Fatalf("historical get status=%d body=%s", get.Code, get.Body)
	}
	var historical Location
	if err := json.Unmarshal(get.Body.Bytes(), &historical); err != nil {
		t.Fatal(err)
	}
	if historical.ID != "retired" || historical.Name != "Histon" || historical.DeletedAt == nil || !historical.DeletedAt.Equal(deletedAt) {
		t.Fatalf("historical location=%+v, want retained identity, name, and deletion time", historical)
	}
}

func stringPointer(value string) *string {
	return &value
}

func TestInvalidOptionalCredentialsDoNotFallBackToAnonymous(t *testing.T) {
	endpoint := &Endpoint{Store: &testStore{}, Auth: testVerifier{}}
	mux := http.NewServeMux()
	endpoint.Register(mux)

	request := httptest.NewRequest(http.MethodGet, "/api/locations", nil)
	request.Header.Set("Authorization", "Bearer invalid")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized || !strings.Contains(response.Body.String(), "unauthenticated") {
		t.Fatalf("invalid credential status=%d body=%s, want 401", response.Code, response.Body)
	}
}

func TestCreateRequiresCanEditLocations(t *testing.T) {
	store := &testStore{}
	endpoint := &Endpoint{Store: store, Auth: testVerifier{}}
	mux := http.NewServeMux()
	endpoint.Register(mux)
	request := func() *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/api/locations", strings.NewReader(`{"name":"Cambridge"}`))
		req.Header.Set("Authorization", "Bearer valid")
		req.Header.Set("Content-Type", "application/json")
		return req
	}

	denied := httptest.NewRecorder()
	mux.ServeHTTP(denied, request())
	if denied.Code != http.StatusForbidden || store.writes != 0 {
		t.Fatalf("ungranted create status=%d writes=%d body=%s, want 403 without a write", denied.Code, store.writes, denied.Body)
	}

	store.canEdit = true
	created := httptest.NewRecorder()
	mux.ServeHTTP(created, request())
	if created.Code != http.StatusCreated || store.writes != 1 {
		t.Fatalf("granted create status=%d writes=%d body=%s, want 201", created.Code, store.writes, created.Body)
	}
	var location Location
	if err := json.Unmarshal(created.Body.Bytes(), &location); err != nil {
		t.Fatal(err)
	}
	if location.ID != "created" || location.Name != "Cambridge" {
		t.Fatalf("created location=%+v", location)
	}
}

func TestUpdateClearsMapURLAndDeleteRetainsHistoricalLocation(t *testing.T) {
	mapURL := "https://maps.example/cambridge"
	store := &testStore{canEdit: true, locations: []Location{{ID: "cambridge", Name: "Cambridge", MapURL: &mapURL}}}
	endpoint := &Endpoint{Store: store, Auth: testVerifier{}}
	mux := http.NewServeMux()
	endpoint.Register(mux)
	request := func(method, path, body string) *http.Request {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer valid")
		req.Header.Set("Content-Type", "application/merge-patch+json")
		return req
	}

	updated := httptest.NewRecorder()
	mux.ServeHTTP(updated, request(http.MethodPatch, "/api/locations/cambridge", `{"name":" Cambridge ","map_url":null}`))
	if updated.Code != http.StatusOK {
		t.Fatalf("update status=%d body=%s", updated.Code, updated.Body)
	}
	var location Location
	if err := json.Unmarshal(updated.Body.Bytes(), &location); err != nil {
		t.Fatal(err)
	}
	if location.Name != "Cambridge" || location.MapURL != nil {
		t.Fatalf("updated location=%+v, want trimmed name and cleared map_url", location)
	}

	deleted := httptest.NewRecorder()
	mux.ServeHTTP(deleted, request(http.MethodDelete, "/api/locations/cambridge", ""))
	if deleted.Code != http.StatusNoContent {
		t.Fatalf("delete status=%d body=%s", deleted.Code, deleted.Body)
	}
	historical := httptest.NewRecorder()
	mux.ServeHTTP(historical, httptest.NewRequest(http.MethodGet, "/api/locations/cambridge", nil))
	if historical.Code != http.StatusOK {
		t.Fatalf("historical get status=%d body=%s", historical.Code, historical.Body)
	}
	if err := json.Unmarshal(historical.Body.Bytes(), &location); err != nil {
		t.Fatal(err)
	}
	if location.DeletedAt == nil || location.Name != "Cambridge" {
		t.Fatalf("historical location=%+v, want tombstone and retained name", location)
	}
}
