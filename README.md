# Bookmarks API

A Go HTTP API and a small SvelteKit UI for saving personal bookmarks. Each bookmark has a title, URL, and optional notes. PostgreSQL stores users and bookmarks; every bookmark lookup, list, update, and delete is scoped to the authenticated owner in SQL.

## Prerequisites

- **Go 1.26.0 or later**. The generated queries and compiled UI are included, so neither sqlc nor Node is needed to build the server.
- **Docker with Compose v2** (including `compose up --wait`) for local PostgreSQL 16, or a PostgreSQL database you manage yourself.
- **Goose v3.30.1** for migrations and database-backed tests, and **sqlc v1.31.1** if changing SQL. Install the pinned versions and put your Go binary directory (`go env GOBIN`, or `$(go env GOPATH)/bin` if unset) on `PATH`:

  ```sh
  go install github.com/pressly/goose/v3/cmd/goose@v3.30.1
  go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1
  ```

- **just** and a POSIX-compatible `sh` (Git Bash works on Windows) for the recipes below. Use `just --list` to see them. The underlying commands are in [`justfile`](justfile).
- **Node 22.17+ in the 22.x line, or Node 24+**, with npm, only if rebuilding the UI.

## Run locally

```sh
just db-up
export DATABASE_URL='postgres://bookmarks:bookmarks@127.0.0.1:55432/bookmarks?sslmode=disable'
# If OpenSSL is unavailable, use a password manager or another secure generator.
export JWT_SECRET="$(openssl rand -hex 32)"
# Optional for a local-only server (the default binds all interfaces):
export LISTEN_ADDR=127.0.0.1:8080
just migrate
just run
```

Open <http://localhost:8080> to create an account and manage bookmarks. Use [`requests.http`](requests.http) to exercise the API with Kulala.nvim; with another client, substitute the access tokens and IDs from the preceding responses. The app connects to PostgreSQL at startup but does not apply migrations automatically. `GET /healthz` is a liveness check, not a database readiness probe.

`just build` places the executable under `bin/` (`server` or `server.exe`). `just db-down` stops PostgreSQL and leaves its named volume intact. `just rollback` reverts one migration; **rolling back the initial migration deletes the users and bookmarks tables and their data.** Only use it on a database you intend to roll back.

### Configuration

Set these in the process environment; the server does not load `.env` files.

| Variable | Default | Purpose |
| --- | --- | --- |
| `LISTEN_ADDR` | `:8080` | HTTP listen address. Set `127.0.0.1:8080` for local-only access or change the port if in use. |
| `DATABASE_URL` | required | PostgreSQL connection string for pgx. The local Compose example disables TLS only for loopback development. |
| `JWT_SECRET` | required | HS256 signing secret, at least 32 bytes. Keep it secret and stable across restarts; changing it invalidates existing tokens. |
| `TOKEN_LIFETIME` | `24h` | Go duration, at least `1s`; e.g. `30m`. |

Compose exposes PostgreSQL on loopback at port `55432`; set `POSTGRES_PORT` to use another port and adjust `DATABASE_URL` accordingly. The Compose credentials are for local development only.

## API

Send JSON request bodies with `Content-Type: application/json`. Protected calls require `Authorization: Bearer <access_token>`.

| Method and path | Auth | Success | Purpose |
| --- | --- | --- | --- |
| `GET /healthz` | No | `200` | Returns `{"status":"ok"}`. |
| `POST /api/v1/auth/register` | No | `201` | Create an account from `email` and `password`. |
| `POST /api/v1/auth/login` | No | `200` | Sign in with `email` and `password`. |
| `GET /api/v1/me` | Yes | `200` | Return the current public user object. |
| `POST /api/v1/bookmarks` | Yes | `201` | Create a bookmark, return it, and set `Location`. |
| `GET /api/v1/bookmarks` | Yes | `200` | List the caller's bookmarks newest first. |
| `GET /api/v1/bookmarks/{id}` | Yes | `200` | Return a bookmark. |
| `PATCH /api/v1/bookmarks/{id}` | Yes | `200` | Update supplied fields and return the resulting bookmark. |
| `DELETE /api/v1/bookmarks/{id}` | Yes | `204` | Delete a bookmark. The response body is empty. |

Emails are trimmed, lowercased, and validated (up to 254 bytes). Passwords must have at least eight characters and at most 1024 bytes. Registration and login both return `{"user":{...},"access_token":"..."}`. The public user contains `id`, `email`, `created_at`, and `updated_at`, never a password hash. Passwords use Argon2id with random salts and PHC-format storage. Invalid email/password combinations return the same `401`; unknown accounts also run a dummy password verification. The access token is an HS256 JWT with `sub`, `iat`, and `exp` claims.

A bookmark creation body looks like this:

```json
{"title":"Go documentation","url":"https://go.dev/doc/","notes":"Start with Effective Go."}
```

- `title`: required; 1–200 characters after trimming.
- `url`: required; trimmed absolute `http` or `https` URL with a host, no embedded credentials, up to 2048 characters. The server stores the URL but never fetches it.
- `notes`: optional string of up to 4000 characters, defaults to `""`.
- Responses add `id`, a UUIDv7, and `created_at` and `updated_at`, both UTC timestamps. Users also have UUIDv7 IDs. Clients cannot set the ID, owner, or timestamps.
- A PATCH such as `{"notes":""}` clears the notes without changing the title or URL. Omitted fields are preserved. Empty patches and `null` field values are invalid.
- Lists accept integer `limit` (default `20`, clamped to `1`–`100`) and nonnegative integer `offset` (default `0`). Each parameter may appear once. Responses include the effective values, e.g. `{"items":[],"limit":20,"offset":0}`. Ordering is by creation time descending, then ID descending.

### Errors

Errors have one JSON shape, for example:

```json
{"error":{"code":"not_found","message":"Bookmark not found."}}
```

| Status | Meaning |
| --- | --- |
| `400` | Malformed JSON, unknown JSON field, more than one JSON value, invalid field type, or invalid pagination. |
| `401` | Invalid login credentials or missing, invalid, or expired bearer token. |
| `404` | Bookmark does not exist or is owned by someone else; also used for unknown API routes. |
| `405` | Method is not supported on the API route. |
| `409` | The normalized email is already registered. |
| `413` | JSON request body exceeds 1 MiB. |
| `422` | A field value failed validation or the patch was empty. |
| `500` / `503` | Internal error / request deadline exceeded. |

The server sends an `X-Request-ID` and records it in its structured request logs. API responses use `Cache-Control: no-store`.

## Change the SQL or UI

- Edit `migrations/` for schema changes and `queries/` for SQL operations, then run `just generate` and include the resulting `internal/db/` changes. Migrations are the schema source of truth. Apply pending migrations with `just migrate`.
- Edit `ui/src/` and run `just ui` (`npm ci` and `npm run build` in `ui/`), then `just build` or restart `just run`. Include the rebuilt `internal/web/dist/` alongside UI source changes. Go embeds that directory at build time. Non-API GET/HEAD client routes serve the SPA shell with `no-store`. Hashed assets are cached for one year; unknown `/api` routes return JSON, not the shell.
- Run `just fmt`, `go vet ./...`, and the tests before submitting changes.

## Tests

```sh
just test                          # Go unit tests; DB tests skip without TEST_DATABASE_URL
export TEST_DATABASE_URL='postgres://bookmarks:bookmarks@127.0.0.1:55432/bookmarks?sslmode=disable'
just test-db                       # PostgreSQL API suite (requires goose on PATH)
```

Use a dedicated local/test database, never a production DSN. `TEST_DATABASE_URL` must be a `postgres://` or `postgresql://` URL with a database name, and the role needs permission to create schemas in that database. The suite creates a randomly named schema, applies the real Goose migrations and version table inside it, and drops only that schema at cleanup. No application schema needs to be migrated beforehand. To run the entire suite, including database tests, use `go test -count=1 ./...` with `TEST_DATABASE_URL` set.

## Project layout

| Path | Purpose |
| --- | --- |
| `cmd/server/` | Entry point, pgx pool, HTTP server timeouts, and graceful shutdown |
| `internal/config/`, `internal/auth/` | Environment settings, password hashing, and JWT handling |
| `internal/httpapi/` | chi routing, middleware, handlers, and integration tests |
| `migrations/`, `queries/`, `sqlc.yaml` | Goose schema and sqlc inputs |
| `internal/db/` | Generated pgx queries and models |
| `ui/`, `internal/web/` | SvelteKit source, compiled assets, embed handler, and serving tests |
| `compose.yaml`, `justfile`, `requests.http` | Local PostgreSQL, recipes, and example requests |

## Demo limitations

- No refresh tokens, server-side logout, or individual token revocation. Sign in again after expiration. UI logout only clears the local token.
- The SPA keeps the token in `localStorage` for convenience. If same-origin JavaScript is compromised through XSS, it can read and steal the token. This is **not a production-ready session design**.
- There is no email verification, password reset, or per-account/IP rate limiting; duplicate registration is intentionally distinguishable. Deployments would also need HTTPS, proper secret management, and production database credentials. The app does not terminate TLS itself.
- Offset pages may shift as bookmarks are concurrently added or deleted; large offsets can be expensive.
