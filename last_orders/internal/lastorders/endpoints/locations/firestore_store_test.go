package locations

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
)

func TestNormalizeLocationNameUsesUnicodeCaseFolding(t *testing.T) {
	if got := normalizeLocationName("  Straße  "); got != "strasse" {
		t.Fatalf("normalized name=%q, want %q", got, "strasse")
	}
	if got := normalizeLocationName(" ALL "); got != "all" {
		t.Fatalf("reserved name normalized to %q, want %q", got, "all")
	}
}

func TestLocationAPIAuditsCommittedChanges(t *testing.T) {
	host := os.Getenv("FIRESTORE_EMULATOR_HOST")
	if host == "" {
		t.Skip("FIRESTORE_EMULATOR_HOST is not set")
	}
	hostname, _, err := net.SplitHostPort(host)
	if err != nil || (hostname != "localhost" && (net.ParseIP(hostname) == nil || !net.ParseIP(hostname).IsLoopback())) {
		t.Fatalf("unsafe Firestore emulator host %q", host)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "")
	ctx := t.Context()
	client, err := firestore.NewClient(ctx, fmt.Sprintf("demo-location-audit-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := client.Collection("roles").Doc("admin").Set(ctx, map[string]any{"user-1": true}); err != nil {
		t.Fatal(err)
	}
	store, err := NewFirestoreStore(client)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&Endpoint{Store: store, Auth: testVerifier{}}).Register(mux)
	send := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer valid")
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, req)
		return response
	}
	created := send(http.MethodPost, "/api/locations", `{"name":"Cambridge"}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", created.Code, created.Body)
	}
	path := created.Header().Get("Location")
	if response := send(http.MethodPatch, path, `{"name":"Histon"}`); response.Code != http.StatusOK {
		t.Fatalf("update status=%d body=%s", response.Code, response.Body)
	}
	if response := send(http.MethodPatch, path, `{"name":"Histon"}`); response.Code != http.StatusOK {
		t.Fatalf("repeat update status=%d body=%s", response.Code, response.Body)
	}
	if response := send(http.MethodDelete, path, ""); response.Code != http.StatusNoContent {
		t.Fatalf("delete status=%d body=%s", response.Code, response.Body)
	}
	if response := send(http.MethodDelete, path, ""); response.Code != http.StatusNoContent {
		t.Fatalf("repeat delete status=%d body=%s", response.Code, response.Body)
	}
	documents, err := client.Collection("catalogue_action_audit").Documents(ctx).GetAll()
	if err != nil {
		t.Fatal(err)
	}
	actions := map[string]int{}
	for _, document := range documents {
		data := document.Data()
		if data["actorUid"] != "user-1" || data["resourceType"] != "location" || data["resourceId"] != strings.TrimPrefix(path, "/api/locations/") {
			t.Fatalf("unexpected audit record: %v", data)
		}
		action, _ := data["actionType"].(string)
		actions[action]++
	}
	if len(documents) != 3 || actions["create"] != 1 || actions["update"] != 1 || actions["delete"] != 1 {
		t.Fatalf("audit actions=%v, want one per committed change", actions)
	}
}

func TestFirestoreStoreLocationLifecycleAndPermissions(t *testing.T) {
	host := os.Getenv("FIRESTORE_EMULATOR_HOST")
	if host == "" {
		t.Skip("FIRESTORE_EMULATOR_HOST is not set")
	}
	hostname, _, err := net.SplitHostPort(host)
	if err != nil {
		t.Fatal(err)
	}
	address := net.ParseIP(hostname)
	if hostname != "localhost" && (address == nil || !address.IsLoopback()) {
		t.Fatalf("Firestore emulator host %q is not loopback", host)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	client, err := firestore.NewClient(ctx, fmt.Sprintf("demo-locations-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	store, err := NewFirestoreStore(client)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := client.Collection("roles").Doc("admin").Set(ctx, map[string]any{"administrator": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Collection("roles").Doc("canEditLocations").Set(ctx, map[string]any{"editor": true, "false-grant": false}); err != nil {
		t.Fatal(err)
	}
	for uid, want := range map[string]bool{"administrator": true, "editor": true, "false-grant": false, "ordinary": false} {
		allowed, err := store.CanEdit(ctx, uid)
		if err != nil || allowed != want {
			t.Fatalf("CanEdit(%q)=(%v,%v), want (%v,nil)", uid, allowed, err, want)
		}
	}

	mapURL := "https://maps.example/cambridge"
	created, err := store.Create(ctx, Write{Name: "  Straße  ", MapURL: &mapURL})
	if err != nil {
		t.Fatal(err)
	}
	if created.Name != "Straße" || created.MapURL == nil || *created.MapURL != mapURL {
		t.Fatalf("created Location=%+v", created)
	}
	if _, err := store.Create(ctx, Write{Name: "STRASSE"}); err != ErrDuplicateName {
		t.Fatalf("case-fold duplicate error=%v, want %v", err, ErrDuplicateName)
	}
	if _, err := store.Create(ctx, Write{Name: " all "}); err != ErrReservedName {
		t.Fatalf("reserved name error=%v, want %v", err, ErrReservedName)
	}
	unchangedName := "  Straße "
	updated, err := store.Update(ctx, created.ID, Patch{Name: &unchangedName, ClearMapURL: true})
	if err != nil {
		t.Fatalf("update with unchanged normalized name: %v", err)
	}
	if updated.Name != "Straße" || updated.MapURL != nil {
		t.Fatalf("updated Location=%+v, want trimmed name and no map URL", updated)
	}
	if err := store.Delete(ctx, created.ID); err != nil {
		t.Fatal(err)
	}
	historical, err := store.Get(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if historical.DeletedAt == nil || historical.Name != "Straße" {
		t.Fatalf("historical Location=%+v, want retained name and tombstone", historical)
	}
	listed, err := store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 0 {
		t.Fatalf("public locations after tombstone=%+v, want none", listed)
	}
	if _, err := store.Create(ctx, Write{Name: "strasse"}); err != ErrDuplicateName {
		t.Fatalf("tombstoned name reuse error=%v, want %v", err, ErrDuplicateName)
	}
}
