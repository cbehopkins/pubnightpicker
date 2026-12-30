package httpjson

import (
	"encoding/json"
	"log/slog"
	"net/http"
)

// WriteJSON encodes before committing status, then writes the complete payload once.
func WriteJSON(w http.ResponseWriter, status int, value any) {
	payload, err := json.Marshal(value)
	if err != nil {
		slog.Default().Error("http JSON response encoding failed", "error", err)
		http.Error(w, "Unable to encode JSON response.", http.StatusInternalServerError)
		return
	}
	payload = append(payload, '\n')
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := w.Write(payload); err != nil {
		slog.Default().Error("http JSON response write failed", "error", err)
	}
}
