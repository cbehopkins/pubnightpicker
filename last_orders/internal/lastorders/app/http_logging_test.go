package app

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHTTPLoggingRecordsMatchedRouteWithoutPrivateData(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	api := http.NewServeMux()
	api.HandleFunc("GET /api/users/{uid}", func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(writer, "response")
	})
	mux := http.NewServeMux()
	mux.Handle("/api/", api)
	request := httptest.NewRequest(http.MethodGet, "/api/users/private-user?token=private-query", nil)
	request.Header.Set("Authorization", "Bearer private-token")
	response := httptest.NewRecorder()
	logHTTPRequests(logger, mux).ServeHTTP(response, request)

	var entry struct {
		Message string `json:"msg"`
		Method  string `json:"method"`
		Route   string `json:"route"`
		Status  int    `json:"status"`
		Bytes   int64  `json:"response_body_bytes"`
		Stream  bool   `json:"stream"`
	}
	if err := json.Unmarshal(output.Bytes(), &entry); err != nil {
		t.Fatal(err)
	}
	if entry.Message != "http request completed" || entry.Method != http.MethodGet || entry.Route != "GET /api/users/{uid}" || entry.Status != http.StatusCreated || entry.Bytes != 8 || entry.Stream {
		t.Fatalf("unexpected access log: %+v", entry)
	}
	if strings.Contains(output.String(), "private-") {
		t.Fatalf("private request data leaked into log: %s", output.String())
	}
}

func TestHTTPLoggingDoesNotLogConnectRedirectPath(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	mux := http.NewServeMux()
	mux.HandleFunc("/api/{uid}/", func(http.ResponseWriter, *http.Request) {})
	request := httptest.NewRequest(http.MethodConnect, "http://example.test", nil)
	request.URL.Path = "/api/private-user"
	request.URL.RawQuery = "token=private-query"
	response := httptest.NewRecorder()
	logHTTPRequests(logger, mux).ServeHTTP(response, request)
	if response.Code != http.StatusTemporaryRedirect {
		t.Fatalf("status=%d, want temporary redirect", response.Code)
	}
	if strings.Contains(output.String(), "private-") {
		t.Fatalf("private request data leaked into log: %s", output.String())
	}
}

func TestHTTPLoggingPreservesStreaming(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	var active atomic.Int64
	request := httptest.NewRequest(http.MethodGet, "/api/stream", nil)
	request.Pattern = "GET /api/stream"
	underlying := &loggingTestStreamWriter{ResponseRecorder: httptest.NewRecorder()}
	response := &loggedResponseWriter{ResponseWriter: underlying, request: request, logger: logger, activeStreams: &active}
	writer := &flushableLoggedResponseWriter{loggedResponseWriter: response}
	writer.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	if err := http.NewResponseController(writer).SetWriteDeadline(time.Time{}); err != nil {
		t.Fatalf("set write deadline: %v", err)
	}
	if _, err := io.WriteString(writer, ": keepalive\n\n"); err != nil {
		t.Fatal(err)
	}
	writer.Flush()
	if !underlying.Flushed || active.Load() != 1 || response.bytes != 13 {
		t.Fatalf("flushed=%t active=%d bytes=%d", underlying.Flushed, active.Load(), response.bytes)
	}
	response.lastStreamLog = time.Now().Add(-streamLogInterval)
	if _, err := io.WriteString(writer, "x"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), `"msg":"http stream opened"`) || !strings.Contains(output.String(), `"msg":"http stream progress"`) || !strings.Contains(output.String(), `"response_body_bytes":14`) {
		t.Fatalf("missing stream diagnostics: %s", output.String())
	}
}

func TestHTTPLoggingClosesStreams(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	handler := logHTTPRequests(logger, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(writer, "data: ok\n\n")
	}))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/stream", nil))
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"active_streams":1`) || !strings.Contains(lines[1], `"active_streams":0`) || !strings.Contains(lines[1], `"response_body_bytes":10`) {
		t.Fatalf("unexpected stream lifecycle logs: %s", output.String())
	}
}

type loggingTestStreamWriter struct {
	*httptest.ResponseRecorder
}

func (writer *loggingTestStreamWriter) SetWriteDeadline(time.Time) error {
	return nil
}
