package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Marzv1one/http-server-api/internal/db"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const bookmarkPath = "/api/v1/bookmarks"

type bookmark struct {
	ID        uuid.UUID `json:"id"`
	Title     string    `json:"title"`
	URL       string    `json:"url"`
	Notes     string    `json:"notes"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type bookmarkPage struct {
	Items  []bookmark `json:"items"`
	Limit  int32      `json:"limit"`
	Offset int64      `json:"offset"`
}

// Unlike *string alone, this distinguishes omission from explicit null.
type optionalString struct {
	present bool
	value   *string
}

func (s *optionalString) UnmarshalJSON(data []byte) error {
	s.present = true
	return json.Unmarshal(data, &s.value)
}

type bookmarkInput struct {
	Title optionalString `json:"title"`
	URL   optionalString `json:"url"`
	Notes optionalString `json:"notes"`
}

func (in *bookmarkInput) validate(creating bool) string {
	if !creating && !in.Title.present && !in.URL.present && !in.Notes.present {
		return "Provide at least one field to update."
	}
	if creating || in.Title.present {
		if in.Title.value == nil {
			return "Title must contain between 1 and 200 characters."
		}
		*in.Title.value = strings.TrimSpace(*in.Title.value)
		if *in.Title.value == "" || !validText(*in.Title.value, 200) {
			return "Title must contain between 1 and 200 characters and no NUL bytes."
		}
	}
	if creating || in.URL.present {
		const message = "URL must be an absolute HTTP or HTTPS URL of at most 2048 characters, without credentials."
		if in.URL.value == nil {
			return message
		}
		*in.URL.value = strings.TrimSpace(*in.URL.value)
		if !validBookmarkURL(*in.URL.value) {
			return message
		}
	}
	if in.Notes.present && (in.Notes.value == nil || !validText(*in.Notes.value, 4000)) {
		return "Notes must be a string of at most 4000 characters with no NUL bytes."
	}
	return ""
}

func validText(s string, maxRunes int) bool {
	return !strings.ContainsRune(s, 0) && utf8.RuneCountInString(s) <= maxRunes
}

func validBookmarkURL(s string) bool {
	if utf8.RuneCountInString(s) > 2048 || strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
}

func (a *api) createBookmark(w http.ResponseWriter, r *http.Request) {
	in, ok := decodeJSON[bookmarkInput](w, r)
	if !ok {
		return
	}
	if message := in.validate(true); message != "" {
		validationError(w, message)
		return
	}
	id, err := uuid.NewV7()
	if err != nil {
		a.requestFailure(w, r, "generate bookmark ID", err)
		return
	}
	params := db.CreateBookmarkParams{ID: id, OwnerID: ownerID(r), Title: *in.Title.value, URL: *in.URL.value}
	if in.Notes.present {
		params.Notes = *in.Notes.value
	}
	row, err := a.q.CreateBookmark(r.Context(), params)
	var constraint *pgconn.PgError
	switch {
	case errors.As(err, &constraint) && constraint.Code == "23503" && constraint.ConstraintName == "bookmarks_owner_id_fkey":
		unauthorized(w)
	case err != nil:
		a.requestFailure(w, r, "create bookmark", err)
	default:
		w.Header().Set("Location", bookmarkPath+"/"+row.ID.String())
		writeJSON(w, http.StatusCreated, bookmarkView(row))
	}
}

func parsePagination(rawQuery string) (int32, int64, error) {
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return 0, 0, err
	}
	limit, err := parsePageNumber(query, "limit", 20)
	if err != nil {
		return 0, 0, err
	}
	offset, err := parsePageNumber(query, "offset", 0)
	if err != nil || offset < 0 {
		return 0, 0, errors.New("invalid offset")
	}
	return int32(min(100, max(1, limit))), offset, nil
}

func parsePageNumber(query url.Values, key string, defaultValue int64) (int64, error) {
	values := query[key]
	if len(values) == 0 {
		return defaultValue, nil
	}
	if len(values) != 1 {
		return 0, errors.New("repeated pagination parameter")
	}
	return strconv.ParseInt(values[0], 10, 64)
}

func (a *api) listBookmarks(w http.ResponseWriter, r *http.Request) {
	limit, offset, err := parsePagination(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_pagination", "Limit and offset must be integers, and offset must not be negative.")
		return
	}
	rows, err := a.q.ListBookmarks(r.Context(), db.ListBookmarksParams{OwnerID: ownerID(r), Limit: limit, Offset: offset})
	if err != nil {
		a.requestFailure(w, r, "list bookmarks", err)
		return
	}
	items := make([]bookmark, 0, len(rows))
	for _, row := range rows {
		items = append(items, bookmarkView(row))
	}
	writeJSON(w, http.StatusOK, bookmarkPage{Items: items, Limit: limit, Offset: offset})
}

func (a *api) getBookmark(w http.ResponseWriter, r *http.Request) {
	id, ok := bookmarkID(w, r)
	if !ok {
		return
	}
	row, err := a.q.GetBookmark(r.Context(), db.GetBookmarkParams{ID: id, OwnerID: ownerID(r)})
	a.writeBookmarkResult(w, r, "get bookmark", row, err)
}

func (a *api) updateBookmark(w http.ResponseWriter, r *http.Request) {
	id, ok := bookmarkID(w, r)
	if !ok {
		return
	}
	in, ok := decodeJSON[bookmarkInput](w, r)
	if !ok {
		return
	}
	if message := in.validate(false); message != "" {
		validationError(w, message)
		return
	}
	row, err := a.q.UpdateBookmark(r.Context(), db.UpdateBookmarkParams{
		ID: id, OwnerID: ownerID(r), Title: in.Title.value, URL: in.URL.value, Notes: in.Notes.value,
	})
	a.writeBookmarkResult(w, r, "update bookmark", row, err)
}

func (a *api) deleteBookmark(w http.ResponseWriter, r *http.Request) {
	id, ok := bookmarkID(w, r)
	if !ok {
		return
	}
	count, err := a.q.DeleteBookmark(r.Context(), db.DeleteBookmarkParams{ID: id, OwnerID: ownerID(r)})
	switch {
	case err != nil:
		a.requestFailure(w, r, "delete bookmark", err)
	case count == 0:
		bookmarkNotFound(w)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func bookmarkID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	raw := chi.URLParam(r, "id")
	id, err := uuid.Parse(raw)
	if err != nil || len(raw) != 36 || id.Version() != 7 || id.Variant() != uuid.RFC4122 {
		bookmarkNotFound(w)
		return uuid.Nil, false
	}
	return id, true
}

func bookmarkNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, "not_found", "Bookmark not found.")
}

func (a *api) writeBookmarkResult(w http.ResponseWriter, r *http.Request, operation string, row db.Bookmark, err error) {
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		bookmarkNotFound(w)
	case err != nil:
		a.requestFailure(w, r, operation, err)
	default:
		writeJSON(w, http.StatusOK, bookmarkView(row))
	}
}

func bookmarkView(row db.Bookmark) bookmark {
	return bookmark{ID: row.ID, Title: row.Title, URL: row.URL, Notes: row.Notes,
		CreatedAt: row.CreatedAt.UTC(), UpdatedAt: row.UpdatedAt.UTC()}
}
