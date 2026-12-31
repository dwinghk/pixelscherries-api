ifneq (,$(wildcard .env))
include .env
export
endif

POSTGRES_PORT ?= 5432
TEST_DATABASE_URL ?= postgres://bookingsys:bookingsys@127.0.0.1:$(POSTGRES_PORT)/postgres?sslmode=disable

.PHONY: db-up db-down migrate seed sqlc run build check test test-unit

db-up:
	docker compose up -d --wait db

db-down:
	docker compose down

migrate:
	go run ./cmd/migrate

seed:
	go run ./cmd/seed

run:
	go run ./cmd/api

build:
	go build ./...

sqlc:
	docker run --rm -v "$(CURDIR)":/src -w /src/db sqlc/sqlc:1.29.0 generate

test: db-up
	TEST_DATABASE_URL=$(TEST_DATABASE_URL) go test ./...

test-unit:
	env -u TEST_DATABASE_URL go test ./...

check:
	@files="$$(gofmt -l .)"; if [ -n "$$files" ]; then echo "$$files"; exit 1; fi
	go vet ./...
	go build ./...
