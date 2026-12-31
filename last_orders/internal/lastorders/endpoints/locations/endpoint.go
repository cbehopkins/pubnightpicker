package locations

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"last_orders/internal/lastorders/components/firebaseauth"
	"last_orders/internal/lastorders/httpjson"
)

var ErrNotFound = errors.New("location not found")
var ErrDuplicateName = errors.New("location name is already in use")
var ErrReservedName = errors.New("location name is reserved")
var ErrInvalidPatch = errors.New("Location patch must contain a supported field")

type Location struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	MapURL    *string    `json:"map_url,omitempty"`
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
}

type Write struct {
	Name   string  `json:"name"`
	MapURL *string `json:"map_url,omitempty"`
}

type Patch struct {
	Name        *string `json:"name,omitempty"`
	MapURL      *string `json:"map_url,omitempty"`
	ClearMapURL bool
}

type listResponse struct {
	Locations []Location `json:"locations"`
}

type Store interface {
	List(context.Context) ([]Location, error)
	Get(context.Context, string) (Location, error)
	CanEdit(context.Context, string) (bool, error)
	Create(context.Context, Write) (Location, error)
	Update(context.Context, string, Patch) (Location, error)
	Delete(context.Context, string) error
}

type Endpoint struct {
	Store Store
	Auth  firebaseauth.Verifier
}

func (endpoint *Endpoint) Register(mux *http.ServeMux) {
	mux.Handle("GET /api/locations", firebaseauth.OptionalMiddleware(endpoint.Auth, http.HandlerFunc(endpoint.list)))
	mux.Handle("GET /api/locations/{location_id}", firebaseauth.OptionalMiddleware(endpoint.Auth, http.HandlerFunc(endpoint.get)))
	mux.Handle("POST /api/locations", endpoint.writeGuard(http.HandlerFunc(endpoint.create)))
	mux.Handle("PATCH /api/locations/{location_id}", endpoint.writeGuard(http.HandlerFunc(endpoint.update)))
	mux.Handle("DELETE /api/locations/{location_id}", endpoint.writeGuard(http.HandlerFunc(endpoint.delete)))
}

func (endpoint *Endpoint) writeGuard(handler http.Handler) http.Handler {
	return firebaseauth.Middleware(endpoint.Auth, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, ok := firebaseauth.FromContext(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
			return
		}
		if endpoint.Store == nil {
			writeError(w, http.StatusServiceUnavailable, "locations_unavailable", "Locations are temporarily unavailable.")
			return
		}
		allowed, err := endpoint.Store.CanEdit(r.Context(), principal.UID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "permission_unavailable", "Unable to verify Location-management permission.")
			return
		}
		if !allowed {
			writeError(w, http.StatusForbidden, "forbidden", "The canEditLocations permission is required.")
			return
		}
		handler.ServeHTTP(w, r)
	}))
}

func (endpoint *Endpoint) create(w http.ResponseWriter, r *http.Request) {
	write, err := decodeWrite(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_location", err.Error())
		return
	}
	location, err := endpoint.Store.Create(r.Context(), write)
	if err != nil {
		endpoint.writeStoreError(w, err)
		return
	}
	w.Header().Set("Location", "/api/locations/"+url.PathEscape(location.ID))
	writeJSON(w, http.StatusCreated, location)
}

func (endpoint *Endpoint) update(w http.ResponseWriter, r *http.Request) {
	patch, err := decodePatch(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_location", err.Error())
		return
	}
	location, err := endpoint.Store.Update(r.Context(), r.PathValue("location_id"), patch)
	if err != nil {
		endpoint.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, location)
}

func (endpoint *Endpoint) delete(w http.ResponseWriter, r *http.Request) {
	if err := endpoint.Store.Delete(r.Context(), r.PathValue("location_id")); err != nil {
		endpoint.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (endpoint *Endpoint) list(w http.ResponseWriter, r *http.Request) {
	if endpoint.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "locations_unavailable", "Locations are temporarily unavailable.")
		return
	}
	locations, err := endpoint.Store.List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to read locations.")
		return
	}
	active := make([]Location, 0, len(locations))
	for _, location := range locations {
		if location.DeletedAt == nil {
			active = append(active, location)
		}
	}
	writeJSON(w, http.StatusOK, listResponse{Locations: active})
}

func (endpoint *Endpoint) get(w http.ResponseWriter, r *http.Request) {
	if endpoint.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "locations_unavailable", "Locations are temporarily unavailable.")
		return
	}
	location, err := endpoint.Store.Get(r.Context(), r.PathValue("location_id"))
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusNotFound, "location_not_found", "Location not found.")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to read location.")
		return
	}
	writeJSON(w, http.StatusOK, location)
}

func decodeWrite(r *http.Request) (Write, error) {
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	var input map[string]json.RawMessage
	if err := decoder.Decode(&input); err != nil || input == nil {
		return Write{}, errors.New("request body must be a JSON object")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return Write{}, errors.New("request body must contain one JSON value")
	}
	for field := range input {
		if field != "name" && field != "map_url" {
			return Write{}, errors.New("request contains an unsupported Location field")
		}
	}
	var write Write
	name, ok := input["name"]
	if !ok || json.Unmarshal(name, &write.Name) != nil || strings.TrimSpace(write.Name) == "" {
		return Write{}, errors.New("name must be a non-empty string")
	}
	write.Name = strings.TrimSpace(write.Name)
	if raw, ok := input["map_url"]; ok {
		mapURL, err := decodeMapURL(raw)
		if err != nil {
			return Write{}, err
		}
		write.MapURL = mapURL
	}
	return write, nil
}

func decodePatch(r *http.Request) (Patch, error) {
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	var input map[string]json.RawMessage
	if err := decoder.Decode(&input); err != nil || input == nil {
		return Patch{}, errors.New("request body must be a JSON object")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return Patch{}, errors.New("request body must contain one JSON value")
	}
	if len(input) == 0 {
		return Patch{}, errors.New("request body must not be empty")
	}
	for field := range input {
		if field != "name" && field != "map_url" {
			return Patch{}, errors.New("request contains an unsupported Location field")
		}
	}
	var patch Patch
	if raw, ok := input["name"]; ok {
		var name string
		if err := json.Unmarshal(raw, &name); err != nil || strings.TrimSpace(name) == "" {
			return Patch{}, errors.New("name must be a non-empty string")
		}
		name = strings.TrimSpace(name)
		patch.Name = &name
	}
	if raw, ok := input["map_url"]; ok {
		if string(raw) == "null" {
			patch.ClearMapURL = true
		} else {
			mapURL, err := decodeMapURL(raw)
			if err != nil {
				return Patch{}, err
			}
			patch.MapURL = mapURL
		}
	}
	return patch, nil
}

func decodeMapURL(raw json.RawMessage) (*string, error) {
	var mapURL string
	if err := json.Unmarshal(raw, &mapURL); err != nil {
		return nil, errors.New("map_url must be a string or null")
	}
	mapURL = strings.TrimSpace(mapURL)
	if mapURL == "" {
		return nil, nil
	}
	parsed, err := url.ParseRequestURI(mapURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, errors.New("map_url must be an absolute URL")
	}
	return &mapURL, nil
}

func (endpoint *Endpoint) writeStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, "location_not_found", "Location not found.")
	case errors.Is(err, ErrReservedName):
		writeError(w, http.StatusBadRequest, "invalid_location", "The name 'all' is reserved.")
	case errors.Is(err, ErrInvalidName), errors.Is(err, ErrInvalidPatch):
		writeError(w, http.StatusBadRequest, "invalid_location", "The Location update is invalid.")
	case errors.Is(err, ErrDuplicateName):
		writeError(w, http.StatusConflict, "location_name_conflict", "A Location with this name already exists.")
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to save location.")
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	httpjson.WriteJSON(w, status, value)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	firebaseauth.WriteError(w, status, code, message)
}
