package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/Marzv1one/http-server-api/internal/auth"
	"github.com/Marzv1one/http-server-api/internal/db"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
)

const requestTimeout = 10 * time.Second

type api struct {
	q             *db.Queries
	tokens        *auth.Tokens
	log           *slog.Logger
	passwordSlots chan struct{}
}

type contextKey uint8

const (
	requestIDKey contextKey = iota
	userIDKey
)

// New builds the complete server router. spa handles only non-API fallbacks.
func New(q *db.Queries, tokens *auth.Tokens, logger *slog.Logger, spa http.Handler) http.Handler {
	a := &api{q: q, tokens: tokens, log: logger, passwordSlots: make(chan struct{}, 2)}
	r := chi.NewRouter()
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		if !isAPI(r.URL.Path) && spa != nil && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			spa.ServeHTTP(w, r)
			return
		}
		writeError(w, http.StatusNotFound, "not_found", "Not found.")
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.")
	})
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, struct {
			Status string `json:"status"`
		}{Status: "ok"})
	})
	r.Route("/api/v1", func(r chi.Router) {
		r.Post("/auth/register", a.register)
		r.Post("/auth/login", a.login)
		r.Group(func(r chi.Router) {
			r.Use(a.requireAuth)
			r.Get("/me", a.me)
			r.Post("/bookmarks", a.createBookmark)
			r.Get("/bookmarks", a.listBookmarks)
			r.Get("/bookmarks/{id}", a.getBookmark)
			r.Patch("/bookmarks/{id}", a.updateBookmark)
			r.Delete("/bookmarks/{id}", a.deleteBookmark)
		})
	})
	// The timeout can return before the handler finishes. Keep it outside chi
	// so chi retains its pooled route context until its handler actually exits.
	return a.observe(withAPIDeadline(r, requestTimeout))
}

func isAPI(path string) bool { return path == "/api" || strings.HasPrefix(path, "/api/") }

func withAPIDeadline(next http.Handler, timeout time.Duration) http.Handler {
	// TimeoutHandler bounds response time as well as propagating cancellation
	// to pgx. It buffers API responses, not static assets.
	bounded := http.TimeoutHandler(next, timeout, `{"error":{"code":"request_timeout","message":"Request timed out."}}`)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isAPI(r.URL.Path) || r.URL.Path == "/healthz" {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			bounded.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *api) observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := uuid.NewString()
		w.Header().Set("X-Request-ID", id)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		r = r.WithContext(context.WithValue(r.Context(), requestIDKey, id))
		defer func() {
			if recovered := recover(); recovered != nil {
				a.log.Error("request panic", "request_id", id, "panic", recovered, "stack", string(debug.Stack()))
				if ww.Status() == 0 {
					writeError(ww, http.StatusInternalServerError, "internal_error", "Internal server error.")
				}
			}
			status := ww.Status()
			if status == 0 {
				status = http.StatusOK
			}
			a.log.Info("request", "request_id", id, "method", r.Method, "path", r.URL.Path,
				"status", status, "bytes", ww.BytesWritten(), "duration_ms", time.Since(start).Milliseconds())
		}()
		next.ServeHTTP(ww, r)
	})
}

func (a *api) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		values := r.Header.Values("Authorization")
		if len(values) == 1 && len(values[0]) <= 4096 {
			parts := strings.Fields(values[0])
			if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
				if userID, err := a.tokens.Verify(parts[1]); err == nil {
					next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userIDKey, userID)))
					return
				}
			}
		}
		unauthorized(w)
	})
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="bookmarks"`)
	writeError(w, http.StatusUnauthorized, "unauthorized", "A valid bearer token is required.")
}

func ownerID(r *http.Request) uuid.UUID { return r.Context().Value(userIDKey).(uuid.UUID) }
