package diagnosticsconfig

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	configservice "last_orders/internal/lastorders/components/diagnosticsconfig"
	"last_orders/internal/lastorders/components/firebaseauth"
	"last_orders/internal/lastorders/httpjson"
)

const endpointPath = "/api/admin/diagnostics-config"

type Configuration struct {
	SilenceNotifications              bool `json:"silence_notifications"`
	NotifyPollActorWhenSilenced       bool `json:"notify_poll_actor_when_silenced"`
	KeepChatNotificationsWhenSilenced bool `json:"keep_chat_notifications_when_silenced"`
	AdminDeletePaused                 bool `json:"admin_delete_paused"`
}

type AdminChecker interface {
	IsGlobalAdmin(context.Context, string) (bool, error)
}

type Store interface {
	Read(context.Context) (configservice.Configuration, error)
	Update(context.Context, map[string]bool) error
	Watch(context.Context, func(configservice.Configuration)) error
}

type Endpoint struct {
	Admins AdminChecker
	Store  Store
}

func (endpoint *Endpoint) Register(mux *http.ServeMux, auth firebaseauth.Verifier) {
	mux.Handle("GET "+endpointPath, firebaseauth.Middleware(auth, http.HandlerFunc(endpoint.read)))
	mux.Handle("PATCH "+endpointPath, firebaseauth.Middleware(auth, http.HandlerFunc(endpoint.update)))
	mux.Handle("GET "+endpointPath+"/stream", firebaseauth.Middleware(auth, http.HandlerFunc(endpoint.stream)))
}

func (endpoint *Endpoint) authorised(w http.ResponseWriter, r *http.Request) bool {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return false
	}
	if endpoint.Admins == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Administrator authorization is temporarily unavailable.")
		return false
	}
	admin, err := endpoint.Admins.IsGlobalAdmin(r.Context(), principal.UID)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Administrator authorization is temporarily unavailable.")
		return false
	}
	if !admin {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "Global administrator authority is required.")
		return false
	}
	if endpoint.Store == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "diagnostics_config_unavailable", "Administrator configuration is temporarily unavailable.")
		return false
	}
	return true
}

func (endpoint *Endpoint) read(w http.ResponseWriter, r *http.Request) {
	if !endpoint.authorised(w, r) {
		return
	}
	configuration, err := endpoint.Store.Read(r.Context())
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "diagnostics_config_unavailable", "Administrator configuration is temporarily unavailable.")
		return
	}
	writeJSON(w, http.StatusOK, apiConfiguration(configuration))
}

func (endpoint *Endpoint) update(w http.ResponseWriter, r *http.Request) {
	if !endpoint.authorised(w, r) {
		return
	}
	fields, err := decodeUpdate(r)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusBadRequest, "malformed_write", err.Error())
		return
	}
	if err := endpoint.Store.Update(r.Context(), fields); err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "diagnostics_config_unavailable", "Administrator configuration could not be updated.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (endpoint *Endpoint) stream(w http.ResponseWriter, r *http.Request) {
	if !endpoint.authorised(w, r) {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "diagnostics_config_unavailable", "Live administrator configuration is unavailable.")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	err := endpoint.Store.Watch(r.Context(), func(configuration configservice.Configuration) {
		encoded, err := json.Marshal(apiConfiguration(configuration))
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(w, "event: diagnostics-config\ndata: %s\n\n", encoded)
		flusher.Flush()
	})
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, r.Context().Err()) {
		return
	}
}

func apiConfiguration(configuration configservice.Configuration) Configuration {
	return Configuration{
		SilenceNotifications:              configuration.Settings.SilenceNotifications,
		NotifyPollActorWhenSilenced:       configuration.Settings.NotifyPollActorWhenSilenced,
		KeepChatNotificationsWhenSilenced: configuration.Settings.KeepChatNotificationsWhenSilenced,
		AdminDeletePaused:                 configuration.AdminDeletePaused,
	}
}

func decodeUpdate(r *http.Request) (map[string]bool, error) {
	if contentType := strings.Split(r.Header.Get("Content-Type"), ";")[0]; contentType != "application/json" {
		return nil, errors.New("Content-Type must be application/json")
	}
	decoder := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1024))
	var raw map[string]json.RawMessage
	if err := decoder.Decode(&raw); err != nil {
		return nil, fmt.Errorf("request body must be a JSON object: %w", err)
	}
	if raw == nil {
		return nil, errors.New("request body must be a non-empty JSON object")
	}
	fields := make(map[string]bool, len(raw))
	for field, value := range raw {
		switch field {
		case "silence_notifications", "notify_poll_actor_when_silenced", "keep_chat_notifications_when_silenced", "admin_delete_paused":
		default:
			return nil, fmt.Errorf("unknown configuration field %q", field)
		}
		var boolean bool
		if err := json.Unmarshal(value, &boolean); err != nil {
			return nil, fmt.Errorf("%s must be a boolean", field)
		}
		fields[field] = boolean
	}
	if len(fields) == 0 {
		return nil, errors.New("request body must include at least one configuration field")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, errors.New("request body must contain exactly one JSON object")
	}
	return fields, nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	httpjson.WriteJSON(w, status, value)
}
