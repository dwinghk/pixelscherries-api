# BookingSys Backend

Go backend for the WhatsApp-first booking + CRM SaaS. It owns the API, the Meta WhatsApp Cloud API webhook, the worker/queue and persistence (PostgreSQL, no Redis). The wider design is in the [backend architecture analysis](../docs/design/2026-12-30-backend-architecture-analysis.md); this branch implements **Backend Slice 1 — Foundation + Auth**:

- modular-monolith layout with `cmd/{api,migrate,seed}`, `internal/platform`, `internal/modules/identity`, `internal/app`, `internal/dbgen` (sqlc), `internal/testutil`
- Postgres baseline migrations (goose) for tenancy, identity, catalog and client tables
- email/password login with argon2id, HS256 JWT access tokens, rotating refresh-token sessions in Postgres, logout and `GET /me`
- chi middleware: request id, panic recovery, structured request logging, CORS, in-process per-IP login rate limit, `RequireAuth`/`RequireRole`/`RequireTenant`
- dev seed, Docker Compose Postgres, real-Postgres integration tests, Makefile targets

## Prerequisites

- Go **1.23+**
- Docker with Compose v2

## Quick start

```bash
cd backend
cp .env.example .env          # local non-secret values; adjust if needed
docker compose up -d --wait db
make migrate
make seed
make run
```

The Makefile loads `.env` automatically when it exists. Without make, export the variables from `.env` yourself (`set -a; . ./.env; set +a`) and run `go run ./cmd/migrate`, `go run ./cmd/seed`, `go run ./cmd/api`. The API defaults to `HTTP_ADDR=:8080`; check `curl http://localhost:8080/healthz` and `curl http://localhost:8080/readyz`.

`POSTGRES_PORT` (default `5432`) controls the Compose host port; if you change it, update the URLs in `.env`.

### Dev accounts (development only)

| Email | Name | Role | Notes |
|---|---|---|---|
| `admin@serenity.hk` | May Wong | `shop_admin` | Belongs to Serenity Massage |
| `staff@serenity.hk` | Mei Chan | `staff` | Has a linked staff profile |
| `super@platform.hk` | Kelvin Ho | `super_admin` | No business id |

All three use the password `password`. This is an intentionally weak dev-only credential. `cmd/seed` refuses to run unless `APP_ENV=development` (default when unset). Seeding is idempotent and never rewrites an existing user's password hash or fields.

## API

Base path `/api/v1`. Requests/responses are JSON with snake_case fields. Successful envelope: `{"data": ...}`. Error envelope: `{"error":{"code","message","request_id"}}`; the same request id is echoed in `X-Request-ID`. Health endpoints return bare `{"status":"ok"}`.

| Method + path | Auth | Request | Success |
|---|---|---|---|
| `GET /healthz` | none | — | `200 {"status":"ok"}` |
| `GET /readyz` | none | — | `200 {"status":"ok"}` or `503 {"status":"unavailable"}` |
| `POST /api/v1/auth/login` | none, rate-limited | `{"email","password"}` | `200 {"data":{"access_token","token_type":"Bearer","expires_in":<seconds>,"user":{...}}}` + refresh cookie |
| `POST /api/v1/auth/refresh` | refresh cookie | empty | same shape as login + rotated cookie |
| `POST /api/v1/auth/logout` | refresh cookie (optional) | empty | `204`, cookie cleared |
| `GET /api/v1/me` | `Authorization: Bearer <access token>` | — | `200 {"data":{"user":{...}}}` |

User object: `id`, `name`, `email`, `role`, `status`, `business_id` (nullable), `business_name` (nullable), `staff_id` (nullable); never `password_hash`.

Error codes: `validation_error` 400, `unauthorized` 401, `invalid_credentials` 401, `invalid_refresh_token` 401, `account_disabled` 403, `forbidden` 403, `not_found` 404, `method_not_allowed` 405, `rate_limited` 429 (+ `Retry-After`), `payload_too_large` 413, `internal_error` 500.

Auth mechanics:

- Password hashes are argon2id PHC strings (`m=65536,t=3,p=2`, 16-byte salt, 32-byte key). Unknown emails are verified against a dummy hash of the same cost.
- Access token: HS256 JWT, issuer `bookingsys-api`, 15m default TTL, claims `sub`, `role`, `business_id`, `jti`, `iat`, `exp`. Send it as `Authorization: Bearer …`.
- Refresh token: 32 random bytes, only its SHA-256 hash is stored in `user_sessions`; 30-day default TTL. It is returned only in the cookie `refresh_token` (`Path=/api/v1/auth`, `HttpOnly`, `SameSite=Lax`, `Secure` from config, MaxAge = refresh TTL). Every refresh rotates it; the old token is rejected. Logout revokes the presented session.
- `POST /api/v1/auth/login` is limited in-process per client IP (RemoteAddr; forwarded headers are not trusted in this slice). Defaults: 10 requests/minute, burst 5.
- `/me` and refresh re-check the database and reject/disallow disabled or missing users. Access tokens themselves stay valid until expiry (≤15m).
- Login example:

```bash
curl -i -c /tmp/bookingsys-cookies.txt -H 'Content-Type: application/json' \
  -d '{"email":"admin@serenity.hk","password":"password"}' \
  http://localhost:8080/api/v1/auth/login
```

## Configuration

Environment variables only; `internal/config` validates and fails fast (aggregating errors).

| Variable | Default | Notes |
|---|---|---|
| `APP_ENV` | `development` | `development`, `test` or `production` |
| `DATABASE_URL` | required | Postgres connection URL |
| `HTTP_ADDR` | `:8080` | API listen address |
| `JWT_SIGNING_KEY` | required | ≥32 bytes; dev value in `.env.example` is not for production |
| `JWTAccessTTL` | `15m` | must be > 0 |
| `REFRESH_TOKEN_TTL` | `720h` | must be > 0 |
| `COOKIE_SECURE` | `false` | must be `true` when `APP_ENV=production` |
| `COOKIE_DOMAIN` | empty | optional refresh-cookie Domain |
| `CORS_ALLOWED_ORIGINS` | `http://localhost:5173` | comma-separated absolute http/https origins; no wildcard |
| `LOGIN_RATE_LIMIT_PER_MINUTE` | `10` | > 0 |
| `LOGIN_RATE_BURST` | `5` | positive integer |
| `SHUTDOWN_TIMEOUT` | `10s` | graceful HTTP shutdown timeout |
| `POSTGRES_PORT` | `5432` | Compose host port; used by the Makefile |
| `TEST_DATABASE_URL` | — | admin DSN for integration tests (can create/drop databases) |

`.env` is gitignored; `.env.example` holds no real secrets.

## Database and migrations

- Migrations live in `migrations/` (goose SQL, `00001_extensions.sql`, `00002_foundation.sql`) and are embedded by `migrations/embed.go`; `make migrate` applies them (idempotent).
- Slice 1 tables: `businesses`, `users`, `user_sessions`, `staff`, `services`, `clients`, `staff_services`, `staff_working_hours`. Constraints include case-insensitive unique emails (`citext`), the super-admin⇔business-id CHECK, composite tenant FKs, partial unique active client phone and a GIN index on client tags.
- sqlc config is `db/sqlc.yaml`; queries in `db/queries/identity.sql`; generated code is committed under `internal/dbgen` and must never be hand-edited. Regenerate with `make sqlc` (pinned `sqlc/sqlc:1.29.0` Docker image).
- No `updated_at` triggers; writes set them explicitly. Later slices add the remaining tables from the architecture doc.

## Tests and checks

```bash
make test        # starts Compose Postgres, sets TEST_DATABASE_URL, runs all unit + integration tests
make test-unit   # go test ./... with TEST_DATABASE_URL unset; Postgres tests skip with a message
make check       # gofmt check + go vet + go build
```

Integration tests use real PostgreSQL: `internal/testutil.NewPostgres` creates a uniquely named database from `TEST_DATABASE_URL`, applies the embedded migrations and drops it with `FORCE` afterwards. The database user needs `CREATEDB` (the Compose user does). Unit tests never need a database. When `TEST_DATABASE_URL` is unset, integration tests are skipped explicitly rather than silently passing.

## Layout

```
cmd/api          # HTTP server with graceful shutdown
cmd/migrate      # goose migrations runner
cmd/seed         # development-only, idempotent seed
internal/app     # composition root (pool, authn, identity, router)
internal/config  # env loading + validation
internal/modules/identity  # handler → service → repository (login/refresh/logout/me)
internal/platform/authn    # argon2id, JWT, refresh tokens, principal context
internal/platform/clock    # Clock interface + real/fake
internal/platform/httpserver # JSON envelopes, middleware, CORS, rate limiter
internal/platform/middleware # RequireAuth / RequireRole / RequireTenant
internal/testutil # real-Postgres temporary database helper
internal/dbgen   # sqlc output (generated)
migrations/      # goose migrations (embedded)
db/              # sqlc config + queries
compose.yaml     # local Postgres 17 only
```

## Not in this slice / next steps

No product CRUD endpoints (businesses, staff, services, clients), scheduling/availability, booking links/confirm page, conversations/inbox, WhatsApp Cloud API/webhook, templates, media, notifications, admin dashboard, audit logs, OpenAPI file, River queue/`cmd/worker`, or production deployment artifacts (Dockerfile/Caddy/backups) yet. Production bootstrap of the first super admin is also deferred; the seed command is development-only. Auth hardening still to come: DB-backed per-account lockout, refresh-token family reuse revocation, expired-session cleanup, and distributed rate limiting. See §10 of the architecture doc for the build order.
