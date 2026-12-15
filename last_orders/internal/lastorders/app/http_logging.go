package app

import (
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

const streamLogInterval = 5 * time.Minute

func logHTTPRequests(logger *slog.Logger, next http.Handler) http.Handler {
	var activeStreams atomic.Int64
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		started := time.Now()
		completed := false
		response := &loggedResponseWriter{ResponseWriter: writer, request: request, logger: logger, activeStreams: &activeStreams}
		var wrapped http.ResponseWriter = response
		if _, ok := writer.(http.Flusher); ok {
			wrapped = &flushableLoggedResponseWriter{loggedResponseWriter: response}
		}
		defer func() {
			if response.stream {
				activeStreams.Add(-1)
			}
			status := response.status
			if status == 0 && completed {
				status = http.StatusOK
			}
			message := "http request completed"
			if !completed {
				message = "http request aborted"
			}
			logger.Info(message, "method", loggedHTTPMethod(request.Method), "route", loggedHTTPRoute(request),
				"status", status, "duration_ms", time.Since(started).Milliseconds(), "response_body_bytes", response.bytes,
				"stream", response.stream, "active_streams", activeStreams.Load())
		}()
		next.ServeHTTP(wrapped, request)
		completed = true
	})
}

func loggedHTTPRoute(request *http.Request) string {
	if request.Method == http.MethodConnect {
		return ""
	}
	return request.Pattern
}

func loggedHTTPMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return method
	default:
		return "OTHER"
	}
}

type loggedResponseWriter struct {
	http.ResponseWriter
	request       *http.Request
	logger        *slog.Logger
	activeStreams *atomic.Int64
	status        int
	bytes         int64
	stream        bool
	streamStarted time.Time
	lastStreamLog time.Time
}

func (writer *loggedResponseWriter) Unwrap() http.ResponseWriter {
	return writer.ResponseWriter
}

func (writer *loggedResponseWriter) WriteHeader(status int) {
	if status >= 100 && status < 200 {
		writer.ResponseWriter.WriteHeader(status)
		return
	}
	if writer.status != 0 {
		return
	}
	writer.status = status
	if strings.HasPrefix(strings.ToLower(writer.Header().Get("Content-Type")), "text/event-stream") {
		writer.stream = true
		writer.streamStarted = time.Now()
		writer.lastStreamLog = writer.streamStarted
		writer.logger.Info("http stream opened", "method", loggedHTTPMethod(writer.request.Method), "route", loggedHTTPRoute(writer.request),
			"status", status, "active_streams", writer.activeStreams.Add(1))
	}
	writer.ResponseWriter.WriteHeader(status)
}

func (writer *loggedResponseWriter) Write(data []byte) (int, error) {
	if writer.status == 0 {
		writer.WriteHeader(http.StatusOK)
	}
	written, err := writer.ResponseWriter.Write(data)
	writer.bytes += int64(written)
	if writer.stream && time.Since(writer.lastStreamLog) >= streamLogInterval {
		writer.lastStreamLog = time.Now()
		writer.logger.Info("http stream progress", "method", loggedHTTPMethod(writer.request.Method), "route", loggedHTTPRoute(writer.request),
			"duration_ms", writer.lastStreamLog.Sub(writer.streamStarted).Milliseconds(), "response_body_bytes", writer.bytes,
			"active_streams", writer.activeStreams.Load())
	}
	return written, err
}

type flushableLoggedResponseWriter struct {
	*loggedResponseWriter
}

func (writer *flushableLoggedResponseWriter) Flush() {
	_ = writer.FlushError()
}

func (writer *flushableLoggedResponseWriter) FlushError() error {
	if writer.status == 0 {
		writer.WriteHeader(http.StatusOK)
	}
	return http.NewResponseController(writer.ResponseWriter).Flush()
}
