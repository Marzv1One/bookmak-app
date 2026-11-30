// Package web serves the embedded SvelteKit build.
package web

import (
	"bytes"
	"embed"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"time"
)

// Use all: so the SvelteKit _app directory is included.
//
//go:embed all:dist
var build embed.FS

// New returns the SPA handler. Mount API routes separately before this fallback.
func New() http.Handler {
	assets, err := fs.Sub(build, "dist")
	if err != nil {
		panic(err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")

		// Defend against accidentally serving HTML under the API prefix if this
		// handler is used alone. The API router normally handles this itself.
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, "{\"error\":{\"code\":\"not_found\",\"message\":\"route not found\"}}\n")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		name := strings.TrimPrefix(r.URL.Path, "/")
		content, err := fs.ReadFile(assets, name)
		if err != nil {
			// Don't send the SPA shell in response to a missing app asset.
			if name == "_app" || strings.HasPrefix(name, "_app/") {
				http.NotFound(w, r)
				return
			}
			name = "index.html"
			content, err = fs.ReadFile(assets, name)
			if err != nil {
				http.Error(w, "SPA shell unavailable", http.StatusInternalServerError)
				return
			}
		}
		if strings.HasPrefix(name, "_app/immutable/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(content))
	})
}
