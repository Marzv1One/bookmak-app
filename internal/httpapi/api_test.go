package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAPIDeadline(t *testing.T) {
	canceled := make(chan error, 1)
	app := &api{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	slow := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, "buffered response")
		<-r.Context().Done()
		canceled <- r.Context().Err()
	})
	response := httptest.NewRecorder()
	app.observe(withAPIDeadline(slow, 10*time.Millisecond)).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/me", nil))
	assertMiddlewareError(t, response, http.StatusServiceUnavailable, "request_timeout")
	select {
	case err := <-canceled:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("handler context: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("handler did not observe the deadline")
	}
}

func TestAPIPanicRecovery(t *testing.T) {
	app := &api{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	broken := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, "buffered response")
		panic("unexpected error")
	})
	response := httptest.NewRecorder()
	app.observe(withAPIDeadline(broken, time.Second)).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/me", nil))
	assertMiddlewareError(t, response, http.StatusInternalServerError, "internal_error")
}

func assertMiddlewareError(t *testing.T, response *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var got errorResponse
	if err := json.NewDecoder(response.Body).Decode(&got); err != nil {
		t.Fatalf("decode error envelope: %v", err)
	}
	if response.Code != status || got.Error.Code != code || got.Error.Message == "" {
		t.Fatalf("got status %d with error %+v, want status %d and code %q", response.Code, got.Error, status, code)
	}
	if response.Header().Get("X-Request-ID") == "" || response.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("missing JSON content type or request ID: %v", response.Header())
	}
}
