package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Marzv1one/http-server-api/internal/auth"
	"github.com/Marzv1one/http-server-api/internal/db"
)

const integrationBase = "/api/v1"
const integrationBookmarks = integrationBase + "/bookmarks"
const integrationPassword = "test password 123"

type integrationUser struct {
	ID        uuid.UUID `json:"id"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type integrationSession struct {
	User        integrationUser `json:"user"`
	AccessToken string          `json:"access_token"`
}

type integrationBookmark struct {
	ID        uuid.UUID `json:"id"`
	Title     string    `json:"title"`
	URL       string    `json:"url"`
	Notes     string    `json:"notes"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type integrationPage struct {
	Items  []integrationBookmark `json:"items"`
	Limit  int                   `json:"limit"`
	Offset int                   `json:"offset"`
}

type integrationError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func TestPostgresAPI(t *testing.T) {
	h := integrationServer(t)

	t.Run("register login and me", func(t *testing.T) {
		session := integrationRegister(t, h, "  Reader@Example.COM  ")
		if session.User.Email != "reader@example.com" {
			t.Fatalf("normalized email = %q", session.User.Email)
		}
		login := integrationCall(t, h, http.MethodPost, integrationBase+"/auth/login", "",
			integrationCredentials(" Reader@EXAMPLE.com ", integrationPassword), http.StatusOK)
		loggedIn := integrationDecode[integrationSession](t, login)
		if loggedIn.User.ID != session.User.ID || loggedIn.User.Email != session.User.Email || loggedIn.AccessToken == "" {
			t.Fatalf("login did not return the same public user and a token: %+v", loggedIn.User)
		}
		integrationNoPassword(t, login)

		me := integrationCall(t, h, http.MethodGet, integrationBase+"/me", loggedIn.AccessToken, "", http.StatusOK)
		if user := integrationDecode[integrationUser](t, me); user.ID != session.User.ID || user.Email != session.User.Email {
			t.Fatalf("unexpected /me user: %+v", user)
		}
		integrationNoPassword(t, me)

		duplicate := integrationCall(t, h, http.MethodPost, integrationBase+"/auth/register", "",
			integrationCredentials("reader@example.com", integrationPassword), http.StatusConflict)
		integrationReadError(t, duplicate)
	})

	t.Run("authentication failures", func(t *testing.T) {
		session := integrationRegister(t, h, "auth@example.com")
		loginError := func(email, password string) integrationError {
			return integrationReadError(t, integrationCall(t, h, http.MethodPost, integrationBase+"/auth/login", "",
				integrationCredentials(email, password), http.StatusUnauthorized))
		}
		wrongPassword := loginError("auth@example.com", "wrong password")
		unknownEmail := loginError("absent@example.com", integrationPassword)
		if unknownEmail != wrongPassword {
			t.Fatalf("login discloses whether the email exists: %+v vs %+v", unknownEmail, wrongPassword)
		}

		parts := strings.Split(session.AccessToken, ".")
		if len(parts) != 3 || parts[2] == "" {
			t.Fatal("access token is not a signed compact JWT")
		}
		// Change the first signature character, which changes its decoded bytes.
		replacement := "A"
		if parts[2][0] == 'A' {
			replacement = "B"
		}
		parts[2] = replacement + parts[2][1:]
		for _, tc := range []struct{ name, path, authorization string }{
			{"no token", integrationBase + "/me", ""},
			{"missing token for bookmarks", integrationBookmarks, ""},
			{"wrong scheme", integrationBase + "/me", "Basic " + session.AccessToken},
			{"malformed token", integrationBase + "/me", "Bearer not-a-jwt"},
			{"tampered signature", integrationBase + "/me", "Bearer " + strings.Join(parts, ".")},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r := integrationRequest(h, http.MethodGet, tc.path, tc.authorization, "")
				integrationStatus(t, r, http.StatusUnauthorized)
				if challenge := r.Header().Get("WWW-Authenticate"); !strings.HasPrefix(challenge, "Bearer") {
					t.Fatalf("missing Bearer challenge: %q", challenge)
				}
				integrationReadError(t, r)
			})
		}
	})

	t.Run("CRUD and owner isolation", func(t *testing.T) {
		owner := integrationRegister(t, h, "owner@example.com").AccessToken
		other := integrationRegister(t, h, "other@example.com").AccessToken
		bookmark := integrationCreate(t, h, owner, `{"title":"  A bookmark  ","url":"https://example.org/docs","notes":"original"}`)
		if bookmark.Title != "A bookmark" || bookmark.URL != "https://example.org/docs" || bookmark.Notes != "original" {
			t.Fatalf("unexpected created bookmark: %+v", bookmark)
		}
		path := integrationBookmarks + "/" + bookmark.ID.String()
		get := func(token string) integrationBookmark {
			return integrationDecode[integrationBookmark](t, integrationCall(t, h, http.MethodGet, path, token, "", http.StatusOK))
		}
		if found := get(owner); found.ID != bookmark.ID || found.Title != bookmark.Title || !found.CreatedAt.Equal(bookmark.CreatedAt) {
			t.Fatalf("GET did not return the created bookmark: %+v", found)
		}

		missingPath := integrationBookmarks + "/" + uuid.New().String()
		for _, tc := range []struct{ method, body string }{
			{http.MethodGet, ""}, {http.MethodPatch, `{"title":"Attempted overwrite"}`}, {http.MethodDelete, ""},
		} {
			foreign := integrationReadError(t, integrationCall(t, h, tc.method, path, other, tc.body, http.StatusNotFound))
			missing := integrationReadError(t, integrationCall(t, h, tc.method, missingPath, other, tc.body, http.StatusNotFound))
			if foreign != missing {
				t.Fatalf("%s distinguishes a foreign bookmark from a nonexistent one: %+v vs %+v", tc.method, foreign, missing)
			}
		}
		if found := get(owner); found.ID != bookmark.ID || found.Title != bookmark.Title || !found.UpdatedAt.Equal(bookmark.UpdatedAt) {
			t.Fatalf("another user changed the owned bookmark: %+v", found)
		}
		page := integrationList(t, h, other, "")
		if page.Items == nil || len(page.Items) != 0 {
			t.Fatalf("other user's list should be an empty array: %+v", page)
		}

		patch := func(body string) integrationBookmark {
			return integrationDecode[integrationBookmark](t, integrationCall(t, h, http.MethodPatch, path, owner, body, http.StatusOK))
		}
		updated := patch(`{"title":"  Renamed  "}`)
		if updated.ID != bookmark.ID || updated.Title != "Renamed" || updated.URL != bookmark.URL || updated.Notes != bookmark.Notes ||
			!updated.CreatedAt.Equal(bookmark.CreatedAt) || !updated.UpdatedAt.After(bookmark.UpdatedAt) {
			t.Fatalf("title-only PATCH did not preserve the other fields: %+v", updated)
		}
		updated = patch(`{"url":"http://example.org/new","notes":""}`)
		if updated.Title != "Renamed" || updated.URL != "http://example.org/new" || updated.Notes != "" {
			t.Fatalf("PATCH did not change the URL and clear notes: %+v", updated)
		}
		if found := get(owner); found.Title != updated.Title || found.URL != updated.URL || found.Notes != updated.Notes {
			t.Fatalf("PATCH did not persist the changes: %+v", found)
		}

		deleted := integrationCall(t, h, http.MethodDelete, path, owner, "", http.StatusNoContent)
		if deleted.Body.Len() != 0 {
			t.Fatalf("DELETE wrote a body: %q", deleted.Body.String())
		}
		integrationReadError(t, integrationCall(t, h, http.MethodGet, path, owner, "", http.StatusNotFound))
		integrationReadError(t, integrationCall(t, h, http.MethodDelete, path, owner, "", http.StatusNotFound))
	})

	t.Run("pagination", func(t *testing.T) {
		token := integrationRegister(t, h, "pagination@example.com").AccessToken
		empty := integrationList(t, h, token, "")
		if empty.Items == nil || len(empty.Items) != 0 || empty.Limit != 20 || empty.Offset != 0 {
			t.Fatalf("unexpected empty default page: %+v", empty)
		}
		created := make([]uuid.UUID, 3)
		for i := range created {
			bookmark := integrationCreate(t, h, token, fmt.Sprintf(`{"title":"Bookmark %d","url":"https://example.org/"}`, i))
			if bookmark.Notes != "" {
				t.Fatalf("omitted notes should be empty: %+v", bookmark)
			}
			created[i] = bookmark.ID
		}
		for _, tc := range []struct {
			query         string
			limit, offset int
			want          []uuid.UUID
		}{
			{"", 20, 0, []uuid.UUID{created[2], created[1], created[0]}},
			{"?limit=1&offset=1", 1, 1, []uuid.UUID{created[1]}},
			{"?limit=0", 1, 0, []uuid.UUID{created[2]}},
			{"?limit=900&offset=1", 100, 1, []uuid.UUID{created[1], created[0]}},
			{"?offset=3", 20, 3, nil},
		} {
			page := integrationList(t, h, token, tc.query)
			if page.Limit != tc.limit || page.Offset != tc.offset || len(page.Items) != len(tc.want) || page.Items == nil {
				t.Fatalf("page %q = %+v; want limit=%d offset=%d and %d items", tc.query, page, tc.limit, tc.offset, len(tc.want))
			}
			for i, item := range page.Items {
				if item.ID != tc.want[i] {
					t.Fatalf("page %q item %d = %s; want %s", tc.query, i, item.ID, tc.want[i])
				}
			}
		}
		integrationReadError(t, integrationCall(t, h, http.MethodGet, integrationBookmarks+"?limit=abc", token, "", http.StatusBadRequest))
	})

	t.Run("validation and strict JSON", func(t *testing.T) {
		for _, body := range []string{
			integrationCredentials("not an email", integrationPassword),
			integrationCredentials("short-password@example.com", "1234567"),
		} {
			integrationReadError(t, integrationCall(t, h, http.MethodPost, integrationBase+"/auth/register", "", body, http.StatusUnprocessableEntity))
		}
		token := integrationRegister(t, h, "validation@example.com").AccessToken
		bookmark := integrationCreate(t, h, token, `{"title":"Keep","url":"https://example.org/","notes":"keep these too"}`)
		path := integrationBookmarks + "/" + bookmark.ID.String()
		for _, tc := range []struct {
			name, method, path, body string
			status                   int
		}{
			{"unknown property", http.MethodPost, integrationBookmarks, `{"title":"A","url":"https://example.org/","owner_id":"forged"}`, http.StatusBadRequest},
			{"malformed JSON", http.MethodPost, integrationBookmarks, `{"title":`, http.StatusBadRequest},
			{"wrong field type", http.MethodPost, integrationBookmarks, `{"title":9,"url":"https://example.org/"}`, http.StatusBadRequest},
			{"multiple JSON values", http.MethodPost, integrationBookmarks, `{"title":"A","url":"https://example.org/"} {}`, http.StatusBadRequest},
			{"blank title", http.MethodPost, integrationBookmarks, `{"title":"  ","url":"https://example.org/"}`, http.StatusUnprocessableEntity},
			{"unsafe URL scheme", http.MethodPost, integrationBookmarks, `{"title":"A","url":"javascript:alert(1)"}`, http.StatusUnprocessableEntity},
			{"long notes", http.MethodPost, integrationBookmarks, `{"title":"A","url":"https://example.org/","notes":"` + strings.Repeat("n", 4001) + `"}`, http.StatusUnprocessableEntity},
			{"empty PATCH", http.MethodPatch, path, `{}`, http.StatusUnprocessableEntity},
			{"null field", http.MethodPatch, path, `{"notes":null}`, http.StatusUnprocessableEntity},
			{"invalid PATCH", http.MethodPatch, path, `{"title":"","notes":"not written"}`, http.StatusUnprocessableEntity},
		} {
			t.Run(tc.name, func(t *testing.T) {
				integrationReadError(t, integrationCall(t, h, tc.method, tc.path, token, tc.body, tc.status))
			})
		}
		// The decoded object is valid; whitespace pads it to the exact limit.
		body := `{"title":"A","url":"https://example.org/"}`
		body += strings.Repeat(" ", (1<<20)-len(body))
		integrationCreate(t, h, token, body)
		integrationReadError(t, integrationCall(t, h, http.MethodPost, integrationBookmarks,
			token, body+" ", http.StatusRequestEntityTooLarge))

		found := integrationDecode[integrationBookmark](t, integrationCall(t, h, http.MethodGet, path, token, "", http.StatusOK))
		if found.Title != bookmark.Title || found.Notes != bookmark.Notes {
			t.Fatalf("failed PATCH changed the bookmark: %+v", found)
		}
	})

	t.Run("routing", func(t *testing.T) {
		health := integrationCall(t, h, http.MethodGet, "/healthz", "", "", http.StatusOK)
		missing := integrationCall(t, h, http.MethodGet, integrationBase+"/not-a-route", "", "", http.StatusNotFound)
		integrationReadError(t, missing)
		firstID, secondID := health.Header().Get("X-Request-ID"), missing.Header().Get("X-Request-ID")
		if firstID == "" || secondID == "" || firstID == secondID {
			t.Fatalf("expected distinct request IDs; got %q and %q", firstID, secondID)
		}
		integrationReadError(t, integrationCall(t, h, http.MethodGet, "/api", "", "", http.StatusNotFound))
	})
}

func integrationServer(t *testing.T) http.Handler {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to run the PostgreSQL integration suite")
	}
	uri, err := url.Parse(dsn)
	if err != nil || (uri.Scheme != "postgres" && uri.Scheme != "postgresql") || strings.Trim(uri.Path, "/") == "" {
		t.Fatal("TEST_DATABASE_URL must be a postgres:// or postgresql:// URL with a database name")
	}
	goose, err := exec.LookPath("goose")
	if err != nil {
		t.Fatal("goose must be on PATH to run the PostgreSQL integration suite")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to test database: %v", err)
	}
	schema := "bookmark_api_test_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	identifier := pgx.Identifier{schema}.Sanitize()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := admin.Close(ctx); err != nil {
			t.Errorf("close test database connection: %v", err)
		}
	})
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+identifier); err != nil {
		t.Fatalf("create temporary test schema: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+identifier+" CASCADE"); err != nil {
			t.Errorf("drop temporary test schema %s: %v", schema, err)
		}
	})

	// Point both goose and the API at the new schema, never at public or at
	// a caller-supplied search path. Replace startup options as well, so a
	// service configuration or PGOPTIONS cannot supply a second search path.
	query := uri.Query()
	for key := range query {
		if strings.EqualFold(key, "options") || strings.EqualFold(key, "search_path") {
			query.Del(key)
		}
	}
	query.Set("options", "-c search_path="+schema)
	query.Set("search_path", schema)
	// pgx's PostgreSQL URI parser expects percent-encoded spaces rather
	// than the form encoding used by url.Values.Encode.
	uri.RawQuery = strings.ReplaceAll(query.Encode(), "+", "%20")
	isolatedDSN := uri.String()
	pool, err := pgxpool.New(ctx, isolatedDSN)
	if err != nil {
		t.Fatalf("create test pool: %v", err)
	}
	t.Cleanup(pool.Close)
	var activeSchema string
	if err := pool.QueryRow(ctx, "SELECT current_schema()").Scan(&activeSchema); err != nil || activeSchema != schema {
		t.Fatalf("test pool is not using temporary schema %s: current=%q, error=%v", schema, activeSchema, err)
	}

	cmd := exec.CommandContext(ctx, goose, "-env=none", "-dir", filepath.Join("..", "..", "migrations"),
		"-table", schema+".goose_db_version", "-no-color", "up")
	cmd.Env = append(os.Environ(), "GOOSE_DRIVER=postgres", "GOOSE_DBSTRING="+isolatedDSN)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("apply goose migrations to test schema: %v\n%s", err, output)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	tokens := auth.NewTokens("integration-test-only-secret-not-for-production", time.Hour)
	return New(db.New(pool), tokens, logger, http.NotFoundHandler())
}

func integrationRegister(t *testing.T, h http.Handler, email string) integrationSession {
	t.Helper()
	r := integrationCall(t, h, http.MethodPost, integrationBase+"/auth/register", "",
		integrationCredentials(email, integrationPassword), http.StatusCreated)
	integrationNoPassword(t, r)
	session := integrationDecode[integrationSession](t, r)
	if session.AccessToken == "" || session.User.Email == "" || session.User.ID.Version() != 7 ||
		session.User.CreatedAt.IsZero() || session.User.UpdatedAt.IsZero() {
		t.Fatalf("registration did not return a public user with UUIDv7, timestamps, and an access token: %+v", session.User)
	}
	return session
}

func integrationCredentials(email, password string) string {
	body, _ := json.Marshal(map[string]string{"email": email, "password": password})
	return string(body)
}

func integrationCreate(t *testing.T, h http.Handler, token, body string) integrationBookmark {
	t.Helper()
	bookmark := integrationDecode[integrationBookmark](t, integrationCall(t, h, http.MethodPost, integrationBookmarks, token, body, http.StatusCreated))
	if bookmark.ID.Version() != 7 || bookmark.CreatedAt.IsZero() || bookmark.UpdatedAt.IsZero() {
		t.Fatalf("create did not return a bookmark with UUIDv7 and timestamps: %+v", bookmark)
	}
	return bookmark
}

func integrationList(t *testing.T, h http.Handler, token, query string) integrationPage {
	t.Helper()
	return integrationDecode[integrationPage](t, integrationCall(t, h, http.MethodGet, integrationBookmarks+query, token, "", http.StatusOK))
}

func integrationCall(t *testing.T, h http.Handler, method, path, token, body string, status int) *httptest.ResponseRecorder {
	t.Helper()
	var authorization string
	if token != "" {
		authorization = "Bearer " + token
	}
	r := integrationRequest(h, method, path, authorization, body)
	integrationStatus(t, r, status)
	return r
}

func integrationRequest(h http.Handler, method, path, authorization, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if authorization != "" {
		r.Header.Set("Authorization", authorization)
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func integrationStatus(t *testing.T, r *httptest.ResponseRecorder, want int) {
	t.Helper()
	if r.Code != want {
		t.Fatalf("HTTP status %d, want %d; body: %s", r.Code, want, r.Body)
	}
}

func integrationDecode[T any](t *testing.T, r *httptest.ResponseRecorder) T {
	t.Helper()
	mediaType, _, err := mime.ParseMediaType(r.Header().Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		t.Fatalf("Content-Type %q is not application/json; body: %s", r.Header().Get("Content-Type"), r.Body)
	}
	var out T
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode JSON response: %v; body: %s", err, r.Body)
	}
	return out
}

func integrationReadError(t *testing.T, r *httptest.ResponseRecorder) integrationError {
	t.Helper()
	body := integrationDecode[struct {
		Error integrationError `json:"error"`
	}](t, r)
	if body.Error.Code == "" || body.Error.Message == "" {
		t.Fatalf("incomplete JSON error: %s", r.Body)
	}
	return body.Error
}

func integrationNoPassword(t *testing.T, r *httptest.ResponseRecorder) {
	t.Helper()
	for _, forbidden := range []string{`"password"`, `"password_hash"`, "$argon2id$", integrationPassword} {
		if bytes.Contains(r.Body.Bytes(), []byte(forbidden)) {
			t.Fatal("public user response contains password material")
		}
	}
}
