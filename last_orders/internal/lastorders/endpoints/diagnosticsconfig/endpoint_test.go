package diagnosticsconfig

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	configservice "last_orders/internal/lastorders/components/diagnosticsconfig"
	"last_orders/internal/lastorders/components/firebaseauth"
)

type testVerifier struct{}

func (testVerifier) Verify(context.Context, string) (firebaseauth.Principal, error) {
	return firebaseauth.Principal{UID: "verified-admin"}, nil
}

type testAdmins struct {
	allowed bool
	err     error
	uid     string
}

func (admins *testAdmins) IsGlobalAdmin(_ context.Context, uid string) (bool, error) {
	admins.uid = uid
	return admins.allowed, admins.err
}

type testStore struct {
	configuration Configuration
	updates       []map[string]bool
	err           error
	reads         int
	watch         func(context.Context, func(configservice.Configuration)) error
}

func (store *testStore) Read(context.Context) (configservice.Configuration, error) {
	store.reads++
	return configservice.Configuration{
		Settings: configservice.Settings{
			SilenceNotifications:              store.configuration.SilenceNotifications,
			NotifyPollActorWhenSilenced:       store.configuration.NotifyPollActorWhenSilenced,
			KeepChatNotificationsWhenSilenced: store.configuration.KeepChatNotificationsWhenSilenced,
		},
		AdminDeletePaused: store.configuration.AdminDeletePaused,
	}, store.err
}

func (store *testStore) Update(_ context.Context, fields map[string]bool) error {
	store.updates = append(store.updates, fields)
	if store.err != nil {
		return store.err
	}
	if value, exists := fields["silence_notifications"]; exists {
		store.configuration.SilenceNotifications = value
	}
	if value, exists := fields["notify_poll_actor_when_silenced"]; exists {
		store.configuration.NotifyPollActorWhenSilenced = value
	}
	if value, exists := fields["keep_chat_notifications_when_silenced"]; exists {
		store.configuration.KeepChatNotificationsWhenSilenced = value
	}
	if value, exists := fields["admin_delete_paused"]; exists {
		store.configuration.AdminDeletePaused = value
	}
	return nil
}

func (store *testStore) Watch(ctx context.Context, update func(configservice.Configuration)) error {
	if store.watch != nil {
		return store.watch(ctx, update)
	}
	return nil
}

func TestConfigurationRequiresGlobalAdminForReadAndWrite(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPatch} {
		t.Run(method, func(t *testing.T) {
			admins := &testAdmins{}
			store := &testStore{}
			endpoint := &Endpoint{Admins: admins, Store: store}
			mux := http.NewServeMux()
			endpoint.Register(mux, testVerifier{})
			request := httptest.NewRequest(method, "/api/admin/diagnostics-config", strings.NewReader(`{"silence_notifications":true}`))
			request.Header.Set("Authorization", "Bearer verified-token")
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)

			if response.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusForbidden, response.Body.String())
			}
			if admins.uid != "verified-admin" || store.reads != 0 || len(store.updates) != 0 {
				t.Fatalf("unauthorised request reached store or used caller input: uid=%q reads=%d updates=%d", admins.uid, store.reads, len(store.updates))
			}
		})
	}
}

func TestConfigurationRequiresAuthenticationForEveryRoute(t *testing.T) {
	for _, test := range []struct {
		method string
		path   string
	}{
		{method: http.MethodGet, path: "/api/admin/diagnostics-config"},
		{method: http.MethodPatch, path: "/api/admin/diagnostics-config"},
		{method: http.MethodGet, path: "/api/admin/diagnostics-config/stream"},
	} {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			store := &testStore{}
			endpoint := &Endpoint{Admins: &testAdmins{allowed: true}, Store: store}
			mux := http.NewServeMux()
			endpoint.Register(mux, testVerifier{})
			request := httptest.NewRequest(test.method, test.path, strings.NewReader(`{"admin_delete_paused":true}`))
			if test.method == http.MethodPatch {
				request.Header.Set("Content-Type", "application/json")
			}
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			if response.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusUnauthorized, response.Body.String())
			}
			if store.reads != 0 || len(store.updates) != 0 {
				t.Fatalf("unauthenticated request reached store: reads=%d updates=%d", store.reads, len(store.updates))
			}
		})
	}
}

func TestConfigurationReadDefaultsMissingSettingsAndUpdateChangesOnlyRequestedField(t *testing.T) {
	admins := &testAdmins{allowed: true}
	store := &testStore{}
	endpoint := &Endpoint{Admins: admins, Store: store}
	mux := http.NewServeMux()
	endpoint.Register(mux, testVerifier{})

	get := httptest.NewRequest(http.MethodGet, "/api/admin/diagnostics-config", nil)
	get.Header.Set("Authorization", "Bearer verified-token")
	getResponse := httptest.NewRecorder()
	mux.ServeHTTP(getResponse, get)
	if getResponse.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want %d: %s", getResponse.Code, http.StatusOK, getResponse.Body.String())
	}
	var got Configuration
	if err := json.Unmarshal(getResponse.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got != (Configuration{}) {
		t.Fatalf("missing config = %+v, want zero-value defaults", got)
	}

	patch := httptest.NewRequest(http.MethodPatch, "/api/admin/diagnostics-config", strings.NewReader(`{"admin_delete_paused":true}`))
	patch.Header.Set("Authorization", "Bearer verified-token")
	patch.Header.Set("Content-Type", "application/json")
	patchResponse := httptest.NewRecorder()
	mux.ServeHTTP(patchResponse, patch)
	if patchResponse.Code != http.StatusNoContent {
		t.Fatalf("PATCH status = %d, want %d: %s", patchResponse.Code, http.StatusNoContent, patchResponse.Body.String())
	}
	if len(store.updates) != 1 || len(store.updates[0]) != 1 || store.updates[0]["admin_delete_paused"] != true {
		t.Fatalf("updates = %#v, want only admin_delete_paused=true", store.updates)
	}
}

func TestConfigurationAuthorizationAndStoreFailuresAreUnavailable(t *testing.T) {
	for _, test := range []struct {
		name   string
		admins *testAdmins
		store  *testStore
		want   int
	}{
		{name: "authorization lookup", admins: &testAdmins{err: errors.New("roles unavailable")}, store: &testStore{}, want: http.StatusServiceUnavailable},
		{name: "configuration read", admins: &testAdmins{allowed: true}, store: &testStore{err: errors.New("Firestore unavailable")}, want: http.StatusServiceUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			endpoint := &Endpoint{Admins: test.admins, Store: test.store}
			mux := http.NewServeMux()
			endpoint.Register(mux, testVerifier{})
			request := httptest.NewRequest(http.MethodGet, "/api/admin/diagnostics-config", nil)
			request.Header.Set("Authorization", "Bearer verified-token")
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			if response.Code != test.want {
				t.Fatalf("status = %d, want %d: %s", response.Code, test.want, response.Body.String())
			}
		})
	}
}

func TestConfigurationStreamSendsInitialFullSnapshot(t *testing.T) {
	store := &testStore{watch: func(_ context.Context, update func(configservice.Configuration)) error {
		update(configservice.Configuration{
			Settings: configservice.Settings{
				SilenceNotifications:              true,
				NotifyPollActorWhenSilenced:       true,
				KeepChatNotificationsWhenSilenced: false,
			},
			AdminDeletePaused: true,
		})
		return context.Canceled
	}}
	endpoint := &Endpoint{Admins: &testAdmins{allowed: true}, Store: store}
	mux := http.NewServeMux()
	endpoint.Register(mux, testVerifier{})
	request := httptest.NewRequest(http.MethodGet, "/api/admin/diagnostics-config/stream", nil)
	request.Header.Set("Authorization", "Bearer verified-token")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("stream status = %d, want %d: %s", response.Code, http.StatusOK, response.Body.String())
	}
	if response.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("Content-Type = %q, want text/event-stream", response.Header().Get("Content-Type"))
	}
	for _, expected := range []string{
		"event: diagnostics-config",
		`"silence_notifications":true`,
		`"notify_poll_actor_when_silenced":true`,
		`"keep_chat_notifications_when_silenced":false`,
		`"admin_delete_paused":true`,
	} {
		if !strings.Contains(response.Body.String(), expected) {
			t.Errorf("stream body %q does not contain %q", response.Body.String(), expected)
		}
	}
}
