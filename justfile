set shell := ["sh", "-cu"]

default:
    @just --list

db-up:
    docker compose up -d --wait postgres

db-down:
    docker compose down

migrate:
    goose -dir migrations postgres "${DATABASE_URL:?Set DATABASE_URL first}" up

rollback:
    goose -dir migrations postgres "${DATABASE_URL:?Set DATABASE_URL first}" down

generate:
    sqlc generate

ui:
    npm --prefix ui ci
    npm --prefix ui run build

run:
    go run ./cmd/server

fmt:
    gofmt -w cmd internal

build:
    mkdir -p bin
    go build -o bin/ ./cmd/server

test:
    go test ./...

test-db:
    : "${TEST_DATABASE_URL:?Set TEST_DATABASE_URL first}"
    go test -count=1 -v ./internal/httpapi -run '^TestPostgresAPI$'
