package web

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestShellRouting(t *testing.T) {
	shell, err := build.ReadFile("dist/index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(shell), "/_app/immutable/") {
		t.Fatal("embedded shell does not reference the compiled SvelteKit app")
	}

	h := New()
	for _, path := range []string{"/", "/index.html", "/bookmarks/saved", "/bookmarks/example.with-dot?tab=edit", "/api-client"} {
		t.Run(path, func(t *testing.T) {
			r := serve(h, http.MethodGet, path)
			if r.Code != http.StatusOK || r.Body.String() != string(shell) {
				t.Fatalf("GET %s: status %d, body is shell: %t", path, r.Code, r.Body.String() == string(shell))
			}
			if got := r.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
				t.Errorf("Content-Type = %q", got)
			}
			if got := r.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", got)
			}
		})
	}

	head := serve(h, http.MethodHead, "/bookmarks/saved")
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("HEAD: status %d, body length %d, headers %v", head.Code, head.Body.Len(), head.Header())
	}
	post := serve(h, http.MethodPost, "/bookmarks/saved")
	if post.Code != http.StatusMethodNotAllowed || post.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("POST: status %d, headers %v", post.Code, post.Header())
	}
}

func TestAPIPathsDoNotServeShell(t *testing.T) {
	h := New()
	for _, path := range []string{"/api", "/api/", "/api/v1/no-such-route"} {
		t.Run(path, func(t *testing.T) {
			r := serve(h, http.MethodGet, path)
			if r.Code != http.StatusNotFound || r.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("status %d, headers %v", r.Code, r.Header())
			}
			var body struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal(r.Body.Bytes(), &body); err != nil || body.Error.Code != "not_found" {
				t.Errorf("expected JSON not_found response, got %q", r.Body.String())
			}
		})
	}
}

func TestAssetCaching(t *testing.T) {
	h := New()
	paths, err := fs.Glob(build, "dist/_app/immutable/entry/start.*.js")
	if err != nil || len(paths) != 1 {
		t.Fatalf("expected one hashed start entry, got %v (%v)", paths, err)
	}
	assetPath := strings.TrimPrefix(paths[0], "dist")
	asset, err := build.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if r := serve(h, http.MethodGet, assetPath); r.Code != http.StatusOK || r.Body.String() != string(asset) ||
		!strings.Contains(r.Header().Get("Content-Type"), "javascript") || r.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Errorf("hashed asset: status %d, headers %v", r.Code, r.Header())
	}
	if r := serve(h, http.MethodGet, "/_app/version.json"); r.Code != http.StatusOK ||
		!json.Valid(r.Body.Bytes()) || r.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("unhashed asset: status %d, headers %v, body %q", r.Code, r.Header(), r.Body.String())
	}
	if r := serve(h, http.MethodGet, "/_app/immutable/entry/missing.js"); r.Code != http.StatusNotFound ||
		r.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("missing asset: status %d, headers %v", r.Code, r.Header())
	}
}

func serve(h http.Handler, method, path string) *httptest.ResponseRecorder {
	testRequest := httptest.NewRequest(method, path, nil)
	response := httptest.NewRecorder()
	h.ServeHTTP(response, testRequest)
	return response
}
