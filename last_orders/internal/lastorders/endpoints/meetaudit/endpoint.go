package meetaudit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"last_orders/internal/lastorders/components/firebaseauth"
)

const endpointPath = "/api/admin/meet-action-audit/stream"
const eventName = "meet_action_audit"

type Entry struct {
	ID              string    `json:"id"`
	At              time.Time `json:"at"`
	ActionType      string    `json:"action_type"`
	MeetID          string    `json:"meet_id"`
	ActorUID        string    `json:"actor_uid"`
	MeetDate        string    `json:"meet_date"`
	SelectedVenueID string    `json:"selected_venue_id,omitempty"`
	VenueName       string    `json:"venue_name,omitempty"`
	RestaurantID    string    `json:"restaurant_id,omitempty"`
	RestaurantTime  string    `json:"restaurant_time,omitempty"`
	ResourceType    string    `json:"resource_type,omitempty"`
	ResourceID      string    `json:"resource_id,omitempty"`
	ResourceName    string    `json:"resource_name,omitempty"`
	ChangedFields   []string  `json:"changed_fields,omitempty"`
}

type Filter struct {
	Since *time.Time
	Limit int
}

type AdminChecker interface {
	IsGlobalAdmin(context.Context, string) (bool, error)
}

type Store interface {
	Watch(context.Context, Filter, func([]Entry)) error
}

type Endpoint struct {
	Admins            AdminChecker
	Store             Store
	Now               func() time.Time
	HeartbeatInterval time.Duration
	Catalogue         bool
}

func (endpoint *Endpoint) Register(mux *http.ServeMux, auth firebaseauth.Verifier) {
	path := endpointPath
	if endpoint.Catalogue {
		path = "/api/admin/catalogue-action-audit/stream"
	}
	mux.Handle("GET "+path, firebaseauth.Middleware(auth, endpoint))
}

func (endpoint *Endpoint) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	unavailableCode, auditName := "meet_audit_unavailable", "Meet"
	if endpoint.Catalogue {
		unavailableCode, auditName = "catalogue_audit_unavailable", "Venue and Location"
	}
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	if !endpoint.authorize(w, r.Context(), principal.UID) {
		return
	}
	if endpoint.Store == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, unavailableCode, auditName+" audit records are temporarily unavailable.")
		return
	}
	filter, err := parseFilter(r.URL.Query(), endpoint.now())
	if err != nil {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_query", err.Error())
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, unavailableCode, "Live "+auditName+" audit records are unavailable.")
		return
	}

	updates := make(chan []Entry, 1)
	watchContext, cancel := context.WithCancel(r.Context())
	defer cancel()
	watchDone := make(chan error, 1)
	go func() {
		watchDone <- endpoint.Store.Watch(watchContext, filter, func(entries []Entry) {
			snapshot := append([]Entry{}, entries...)
			select {
			case updates <- snapshot:
			default:
				select {
				case <-updates:
				default:
				}
				select {
				case updates <- snapshot:
				default:
				}
			}
		})
	}()

	select {
	case entries := <-updates:
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Accel-Buffering", "no")
		if !endpoint.writeSnapshot(w, flusher, entries) {
			return
		}
	case err := <-watchDone:
		if err != nil && errors.Is(err, r.Context().Err()) {
			return
		}
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, unavailableCode, auditName+" audit records are temporarily unavailable.")
		return
	case <-r.Context().Done():
		return
	}

	interval := endpoint.HeartbeatInterval
	if interval <= 0 {
		interval = 15 * time.Second
	}
	heartbeat := time.NewTicker(interval)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-watchDone:
			return
		case entries := <-updates:
			if !endpoint.authorize(nil, r.Context(), principal.UID) || !endpoint.writeSnapshot(w, flusher, entries) {
				return
			}
		case <-heartbeat.C:
			if !endpoint.authorize(nil, r.Context(), principal.UID) {
				return
			}
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (endpoint *Endpoint) authorize(w http.ResponseWriter, ctx context.Context, uid string) bool {
	if endpoint.Admins == nil {
		if w != nil {
			firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Administrator authorization is temporarily unavailable.")
		}
		return false
	}
	admin, err := endpoint.Admins.IsGlobalAdmin(ctx, uid)
	if err != nil {
		if w != nil {
			firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Administrator authorization is temporarily unavailable.")
		}
		return false
	}
	if !admin {
		if w != nil {
			firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "Global administrator authority is required.")
		}
		return false
	}
	return true
}

func (endpoint *Endpoint) now() time.Time {
	if endpoint.Now != nil {
		return endpoint.Now().UTC()
	}
	return time.Now().UTC()
}

func parseFilter(values url.Values, now time.Time) (Filter, error) {
	windows := values["window"]
	if len(windows) > 1 {
		return Filter{}, errors.New("window must be specified once")
	}
	window := "days:7"
	if len(windows) == 1 {
		window = windows[0]
	}
	switch window {
	case "days:1", "days:7", "days:30", "days:90":
		var days int
		_, _ = fmt.Sscanf(window, "days:%d", &days)
		cutoff := now.UTC().Add(-time.Duration(days) * 24 * time.Hour)
		return Filter{Since: &cutoff, Limit: 50}, nil
	case "entries:10":
		return Filter{Limit: 10}, nil
	case "entries:50":
		return Filter{Limit: 50}, nil
	case "entries:100":
		return Filter{Limit: 100}, nil
	default:
		return Filter{}, errors.New("window must be one of days:1, days:7, days:30, days:90, entries:10, entries:50 or entries:100")
	}
}

func (endpoint *Endpoint) writeSnapshot(w http.ResponseWriter, flusher http.Flusher, entries []Entry) bool {
	if entries == nil {
		entries = []Entry{}
	}
	data, err := json.Marshal(struct {
		Entries []Entry `json:"entries"`
	}{Entries: entries})
	if err != nil {
		return false
	}
	name := eventName
	if endpoint.Catalogue {
		name = "catalogue_action_audit"
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, data); err != nil {
		return false
	}
	flusher.Flush()
	return true
}
