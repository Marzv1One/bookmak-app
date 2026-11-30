package httpapi

import (
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Marzv1one/http-server-api/internal/auth"
	"github.com/Marzv1one/http-server-api/internal/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const maxPasswordBytes = 1024

type credentials struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type publicUser struct {
	ID        uuid.UUID `json:"id"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type authResponse struct {
	User        publicUser `json:"user"`
	AccessToken string     `json:"access_token"`
}

func normalizeEmail(email string) (string, bool) {
	email = strings.ToLower(strings.TrimSpace(email))
	if len(email) > 254 || strings.ContainsFunc(email, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return "", false
	}
	address, err := mail.ParseAddress(email)
	return email, err == nil && address.Name == "" && address.Address == email
}

func validPassword(password string) bool {
	return len(password) <= maxPasswordBytes && utf8.RuneCountInString(password) >= 8
}

// Cap concurrent KDFs to avoid allocating 64 MiB per arriving request. Waiting
// requests leave the queue when the API timeout cancels their context.
func (a *api) acquirePasswordSlot(w http.ResponseWriter, r *http.Request) bool {
	select {
	case a.passwordSlots <- struct{}{}:
		if r.Context().Err() == nil {
			return true
		}
		<-a.passwordSlots
	case <-r.Context().Done():
	}
	a.requestFailure(w, r, "acquire password slot", r.Context().Err())
	return false
}

func (a *api) hashPassword(w http.ResponseWriter, r *http.Request, password string) (string, bool) {
	if !a.acquirePasswordSlot(w, r) {
		return "", false
	}
	defer func() { <-a.passwordSlots }()
	hash, err := auth.HashPassword(password)
	if err != nil {
		a.requestFailure(w, r, "hash password", err)
		return "", false
	}
	return hash, true
}

func (a *api) register(w http.ResponseWriter, r *http.Request) {
	in, ok := decodeJSON[credentials](w, r)
	if !ok {
		return
	}
	email, valid := normalizeEmail(in.Email)
	if !valid {
		validationError(w, "Provide a valid email address (at most 254 bytes).")
		return
	}
	if !validPassword(in.Password) {
		validationError(w, "Password must contain at least eight characters and at most 1024 bytes.")
		return
	}
	hash, ok := a.hashPassword(w, r, in.Password)
	if !ok {
		return
	}
	id, err := uuid.NewV7()
	if err != nil {
		a.requestFailure(w, r, "generate user ID", err)
		return
	}
	token, err := a.tokens.Issue(id)
	if err != nil {
		a.requestFailure(w, r, "issue token", err)
		return
	}
	row, err := a.q.CreateUser(r.Context(), db.CreateUserParams{ID: id, Email: email, PasswordHash: hash})
	var constraint *pgconn.PgError
	switch {
	case errors.As(err, &constraint) && constraint.Code == "23505" && constraint.ConstraintName == "users_email_key":
		writeError(w, http.StatusConflict, "email_in_use", "An account with that email already exists.")
	case err != nil:
		a.requestFailure(w, r, "create user", err)
	default:
		writeJSON(w, http.StatusCreated, authResponse{userView(row.ID, row.Email, row.CreatedAt, row.UpdatedAt), token})
	}
}

func (a *api) login(w http.ResponseWriter, r *http.Request) {
	in, ok := decodeJSON[credentials](w, r)
	if !ok {
		return
	}
	email, validEmail := normalizeEmail(in.Email)
	var row db.User
	found := false
	validInput := validEmail && validPassword(in.Password)
	if validInput {
		var err error
		row, err = a.q.GetUserByEmail(r.Context(), email)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			a.requestFailure(w, r, "find user by email", err)
			return
		}
		found = err == nil
	}
	if !a.acquirePasswordSlot(w, r) {
		return
	}
	verified := func() bool {
		defer func() { <-a.passwordSlots }()
		if found {
			return auth.VerifyPassword(in.Password, row.PasswordHash)
		}
		password := in.Password
		if len(password) > maxPasswordBytes {
			password = ""
		}
		auth.BurnDummyPassword(password)
		return false
	}()
	if !verified {
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "Invalid email or password.")
		return
	}
	token, err := a.tokens.Issue(row.ID)
	if err != nil {
		a.requestFailure(w, r, "issue token", err)
		return
	}
	writeJSON(w, http.StatusOK, authResponse{userView(row.ID, row.Email, row.CreatedAt, row.UpdatedAt), token})
}

func (a *api) me(w http.ResponseWriter, r *http.Request) {
	row, err := a.q.GetUser(r.Context(), ownerID(r))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		unauthorized(w)
	case err != nil:
		a.requestFailure(w, r, "get current user", err)
	default:
		writeJSON(w, http.StatusOK, userView(row.ID, row.Email, row.CreatedAt, row.UpdatedAt))
	}
}

func userView(id uuid.UUID, email string, createdAt, updatedAt time.Time) publicUser {
	return publicUser{ID: id, Email: email, CreatedAt: createdAt.UTC(), UpdatedAt: updatedAt.UTC()}
}
