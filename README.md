# BookingSys Backend

Go backend for the WhatsApp-first booking + CRM SaaS. It owns the API, the Meta WhatsApp Cloud API webhook, the worker/queue and persistence (PostgreSQL, no Redis). The wider design is in the [backend architecture analysis](../docs/design/2026-12-30-backend-architecture-analysis.md); this branch builds on **Backend Slice 1 — Foundation + Auth** with the **Platform Admin Lifecycle** (company lifecycle APIs and audit):

- modular-monolith layout with `cmd/{api,bootstrap,migrate,seed}`, `internal/platform`, `internal/modules/{identity,admin}`, `internal/app`, `internal/dbgen` (sqlc), `internal/testutil`
- Postgres baseline migrations (goose) for tenancy, identity, catalog and client tables
- email/password login with argon2id, HS256 JWT access tokens, rotating refresh-token sessions in Postgres, logout and `GET /me`
- chi middleware: request id, panic recovery, structured request logging, CORS, unsafe-method origin guard, in-process per-IP login rate limit, `RequireAuth`/`RequireRole`/`RequireTenant`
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
| `POST /api/v1/auth/login` | none, rate-limited | `{"email","password","role"}` (`role` optional: `super_admin\|shop_admin\|staff`) | `200 {"data":{"access_token","token_type":"Bearer","expires_in":<seconds>,"user":{...}}}` + refresh cookie |
| `POST /api/v1/auth/refresh` | refresh cookie | empty | same shape as login + rotated cookie |
| `POST /api/v1/auth/logout` | refresh cookie (optional) | empty | `204`, cookie cleared |
| `GET /api/v1/me` | `Authorization: Bearer <access token>` | — | `200 {"data":{"user":{...}}}` |

User object: `id`, `name`, `email`, `role`, `status`, `business_id` (nullable), `business_name` (nullable), `staff_id` (nullable); never `password_hash`.

Error codes: `validation_error` 400, `unauthorized` 401, `invalid_credentials` 401, `invalid_refresh_token` 401, `account_disabled` 403, `business_unavailable` 403, `wrong_login_role` 403, `forbidden` 403, `not_found` 404, `method_not_allowed` 405, `conflict` 409, `rate_limited` 429 (+ `Retry-After`), `payload_too_large` 413, `internal_error` 500.

### Platform admin API

Every route below requires a bearer access token for a user who is currently an active `super_admin` in the database (not just a `super_admin` JWT claim):

| Method + path | Request / behavior |
|---|---|
| `GET /api/v1/admin/overview` | counts: active/suspended businesses, clients, staff |
| `GET /api/v1/admin/businesses` | `q`, `status=active\|suspended`, `page`, `per_page`; search name/slug/phone/WhatsApp/owner |
| `POST /api/v1/admin/businesses` | create business + first `shop_admin`; required `phone`/`whatsapp` (E.164), `owner_email`, `owner_password` 12–1024 bytes, unique `slug` |
| `GET /api/v1/admin/businesses/{id}` | profile, primary owner, usage counts |
| `PATCH /api/v1/admin/businesses/{id}` | change `plan`, `status`, `phone` and/or `whatsapp` |
| `DELETE /api/v1/admin/businesses/{id}` | body `{"confirm_name":"<exact company name>"}`; permanent tenant delete |
| `GET /api/v1/admin/audit-logs` | actor/action/business/date filters, pagination |

Business contacts are stored in `businesses.phone_e164` and `businesses.whatsapp_e164`; E.164 is enforced by both the API and DB CHECKs. `plan` is a lowercase metadata identifier, not an entitlement system. Suspending or deleting a business blocks its non-super-admin users from login/refresh/`/me`; suspension revokes their sessions in the same transaction.

Deletion is a hard delete in one transaction: company, users/sessions, staff, services, clients, staff_services and staff_working_hours are removed by cascading FKs. Audit rows are retained (`audit_logs.business_id` becomes NULL). Every business action snapshots the company name and slug into its metadata, so retained rows stay readable after deletion. The schema test requires every future direct tenant FK to `businesses` to be `ON DELETE CASCADE` except audit logs, so later WhatsApp/booking history tables must participate in the same delete.

Auth mechanics:

- Password hashes are argon2id PHC strings (`m=65536,t=3,p=2`, 16-byte salt, 32-byte key). Unknown emails are verified against a dummy hash of the same cost.
- Access token: HS256 JWT, issuer `bookingsys-api`, 15m default TTL, claims `sub`, `role`, `business_id`, `jti`, `iat`, `exp`. Send it as `Authorization: Bearer …`.
- Refresh token: 32 random bytes, only its SHA-256 hash is stored in `user_sessions`; 30-day default TTL. It is returned only in the cookie `refresh_token` (`Path=/api/v1/auth`, `HttpOnly`, `SameSite=Lax`, `Secure` from config, MaxAge = refresh TTL). Every refresh rotates it; the old token is rejected. Logout revokes the presented session.
- Business availability: login, refresh and `/me` reject users of a suspended/soft-deleted business. Login returns `403 business_unavailable`; refresh revokes the session and returns the generic 401; `/me` returns 401. Super admins (no business) are unaffected.
- Optional login portals: when `role` is sent, a valid account must match it or login returns `403 wrong_login_role` without creating a session. Omitting `role` keeps the existing unrestricted login contract for API clients and bootstrap/seed tooling. The frontend uses this to offer separate Super Admin (`super_admin`), Company Admin (`shop_admin`) and Company Staff (`staff`) login pages.
- Logout is only reported as successful after revocation succeeds. If `user_sessions` revocation fails, the API returns `500 internal_error` and does not clear the refresh cookie; the SPA keeps the session and can retry. Clearing the cookie without revoking would leave a copied token usable while the UI claimed the user had signed out.
- CSRF/origin protection: unsafe methods (`POST`, `PUT`, `PATCH`, `DELETE`) are rejected with `403 forbidden` when a browser `Origin` is present and not exactly in `CORS_ALLOWED_ORIGINS`, or when `Sec-Fetch-Site: cross-site` is present without an allowed Origin. Requests without either browser header (for example curl or server-to-server) are allowed. The `SameSite=Lax` refresh cookie remains an independent layer. Keep the frontend and API on the same site so credentialed refresh requests send the cookie.
- Auth JSON responses, including logout's `204`, send `Cache-Control: no-store`.
- `POST /api/v1/auth/login` is limited in-process per client IP (RemoteAddr; forwarded headers are not trusted in this slice). Defaults: 10 requests/minute, burst 5.
- `/me` and refresh re-check the database and reject/disallow disabled or missing users. Access tokens themselves stay valid until expiry (≤15m).
- Login example:

```bash
curl -i -c /tmp/bookingsys-cookies.txt -H 'Content-Type: application/json' \
  -d '{"email":"admin@serenity.hk","password":"password"}' \
  http://localhost:8080/api/v1/auth/login
```

### Browser client integration

The companion frontend keeps the access token in JavaScript memory only and sends the refresh token automatically through the HttpOnly cookie. For a browser deployment:

- Put the exact SPA origin in `CORS_ALLOWED_ORIGINS`. Wildcards and trailing slashes are rejected.
- Serve the SPA and API from the same site (for example `cherries.pixelswoods.com` and `api.pixelswoods.com`) so the `SameSite=Lax` cookie is sent on login/refresh/logout.
- Keep `COOKIE_SECURE=true` and use HTTPS in production.
- The SPA's production build uses the same public API origin both as its API base and in its CSP `connect-src`.
- The origin guard rejects unsafe cross-site requests before they reach a handler; `GET /me` still requires a valid Bearer access token.

## Docker / Dokploy deployment

The repository root contains a multi-stage `Dockerfile` that builds `/app/api`, `/app/migrate` and `/app/bootstrap`. `docker-entrypoint.sh` waits for Postgres (30 attempts, 2s apart), applies pending goose migrations, optionally bootstraps the first super admin, then starts the API.

Dokploy application settings:

- **Build Type:** `Dockerfile` (not Nixpacks; the repo has several command packages)
- **Build Path:** `/`
- **Branch:** `main`
- **Trigger Type:** On Push (enable Autodeploy if you want automatic deploys)
- **Domain:** attach an HTTPS domain; container port **8080**; health check `/readyz` (or `/healthz`)
- **Environment** (production values):

```env
APP_ENV=production
HTTP_ADDR=:8080
DATABASE_URL=postgresql://bookingsys:YOUR_DB_PASSWORD@YOUR_POSTGRES_SERVICE:5432/pixelscherries?sslmode=disable
JWT_SIGNING_KEY=REPLACE_WITH_OUTPUT_OF_openssl_rand_-base64_48
JWTAccessTTL=15m
REFRESH_TOKEN_TTL=720h
COOKIE_SECURE=true
COOKIE_DOMAIN=
CORS_ALLOWED_ORIGINS=https://YOUR_FRONTEND_DOMAIN
LOGIN_RATE_LIMIT_PER_MINUTE=10
LOGIN_RATE_BURST=5
SHUTDOWN_TIMEOUT=10s

# First deploy only (optional); remove after the first super admin exists.
BOOTSTRAP_ADMIN_EMAIL=you@example.com
BOOTSTRAP_ADMIN_PASSWORD=choose-a-password-at-least-12-characters
BOOTSTRAP_ADMIN_NAME=Super Admin
```

Production notes:

- Use Dokploy's **internal** Postgres URL, not `localhost`. The database name is whatever you created in Postgres (for example `pixelscherries`); the app does not depend on a particular name.
- Do **not** set `TEST_DATABASE_URL` or `POSTGRES_PORT` in production; they are only for local tests/Compose.
- `APP_ENV=production` requires `COOKIE_SECURE=true` and an HTTPS domain; the app refuses to start otherwise. `CORS_ALLOWED_ORIGINS` must be the exact deployed frontend origin(s), comma-separated, without a trailing slash. Leave `COOKIE_DOMAIN` empty unless you deliberately need a shared parent-domain cookie.
- The API binary embeds the IANA timezone database (`time/tzdata`), so company timezone validation (for example `Asia/Hong_Kong`) works in minimal containers without a system tzdata package.
- `JWT_SIGNING_KEY` must be at least 32 bytes and stable; rotate it by redeploying (all existing tokens become invalid).
- The entrypoint runs `migrate up` on every container start; migrations are idempotent. If the API container restarts, it will not lose data.
- **First super admin:** when no `super_admin` exists and `BOOTSTRAP_ADMIN_EMAIL` + `BOOTSTRAP_ADMIN_PASSWORD` are set, the entrypoint runs `/app/bootstrap` once. Re-running is a no-op and never rewrites the password. After the first successful deploy, remove `BOOTSTRAP_ADMIN_PASSWORD` (and optionally the other `BOOTSTRAP_ADMIN_*` variables) from Dokploy and redeploy. You can also run `/app/bootstrap` manually from the Dokploy terminal with those variables set; the password must be 12–1024 bytes. The development seed (`cmd/seed`, password `password`) is not included in the image and refuses non-development environments.
- The API domain and the frontend should normally be same-site (for example `api.example.com` and `app.example.com`) so the `SameSite=Lax` refresh cookie is sent on credentialed requests. If the frontend is on a different registrable domain, the refresh-cookie policy needs revisiting.

For a local image build/smoke: `docker build -t bookingsys-api .` then run it on a network where it can reach Postgres (or point `DATABASE_URL` at `host.docker.internal:<POSTGRES_PORT>`).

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
| `CORS_ALLOWED_ORIGINS` | `http://localhost:8081` | comma-separated absolute http/https origins; no wildcard |
| `LOGIN_RATE_LIMIT_PER_MINUTE` | `10` | > 0 |
| `LOGIN_RATE_BURST` | `5` | positive integer |
| `SHUTDOWN_TIMEOUT` | `10s` | graceful HTTP shutdown timeout |
| `POSTGRES_PORT` | `5432` | Compose host port; used by the Makefile |
| `TEST_DATABASE_URL` | — | admin DSN for integration tests (can create/drop databases) |

`.env` is gitignored; `.env.example` holds no real secrets.

## Database and migrations

- Migrations live in `migrations/` (`00001_extensions.sql`, `00002_foundation.sql`, `00003_audit_logs.sql`, `00004_business_lifecycle.sql`) and are embedded by `migrations/embed.go`; `make migrate` applies them (idempotent). The API image applies pending migrations on startup.
- Baseline tables: `businesses`, `users`, `user_sessions`, `staff`, `services`, `clients`, `staff_services`, `staff_working_hours`. Migration 3 adds `audit_logs`; migration 4 adds E.164 business contacts and changes tenant FKs to cascade. Constraints include case-insensitive unique emails (`citext`), the super-admin⇔business-id CHECK, composite tenant FKs, partial unique active client phone and a GIN index on client tags.
- sqlc config is `db/sqlc.yaml`; queries live in `db/queries/{identity,admin}.sql`; generated code is committed under `internal/dbgen` and must never be hand-edited. Regenerate with `make sqlc` (pinned `sqlc/sqlc:1.29.0` Docker image).
- No `updated_at` triggers; writes set them explicitly. Later slices add the remaining tables from the architecture doc.

### Manual baseline recovery (empty database only)

The normal and preferred path is `make migrate` locally, or the API image's `/app/migrate up` on startup. If the API image cannot run migrations and the target database is completely empty, [scripts/create_tables.sql](scripts/create_tables.sql) creates the template baseline as migrations 1 and 2 and records goose versions 0, 1 and 2, so a later `migrate up` does not reapply the baseline. This manual baseline intentionally does **not** include migrations 3 and 4; the next API deploy applies them.

```bash
psql "$DATABASE_URL" -v ON_ERROR_STOP=1 -f scripts/create_tables.sql
```

Run it as the same database role as `DATABASE_URL` (for example `pixels`) against the same database (for example `pixelscherries`). The role needs `USAGE` and `CREATE` on schema `public`, plus `CREATE` on the database for `citext` and `btree_gist` (or those extensions must already be installed by a privileged role). If BookingSys tables already exist, let the transaction fail and inspect the existing schema and `goose_db_version`; do not skip the error. Future schema changes still belong in goose migrations, not this baseline file. Before using this fallback, check the API deploy logs — a running empty database usually means the container never started, migrations failed (for example due to extension/`CREATE` privileges), or `DATABASE_URL` points at another database.

If PostgreSQL reports `permission denied for schema public`, connect to `pixelscherries` as the database owner/superuser and grant the API role access, then rerun the script as that API role:

```sql
GRANT USAGE, CREATE ON SCHEMA public TO pixels;
-- Only if citext/btree_gist are not installed and pixels must create them:
-- GRANT CREATE ON DATABASE pixelscherries TO pixels;
```

On managed PostgreSQL, extension creation may instead require an admin action; ask the database provider to install `citext` and `btree_gist`, then rerun the script as `pixels`. The failed script is transactional, so it leaves no partial tables.

When using pgAdmin's Query Tool, a failed statement inside this script leaves its explicit transaction aborted. Every later query in that same tool then fails with `SQLSTATE 25P02: current transaction is aborted`. This is not a second permission error: run `ROLLBACK;` first (or close and reconnect the Query Tool), then perform the owner `GRANT` in a separate admin connection, and rerun the script as `pixels` in a fresh session.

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
cmd/bootstrap    # creates the first super admin in production (env-driven)
cmd/seed         # development-only, idempotent seed
internal/app     # composition root (pool, authn, identity, router)
internal/config  # env loading + validation
internal/modules/identity  # handler → service → repository (login/refresh/logout/me)
internal/modules/admin     # platform overview, company lifecycle, audit log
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

Platform-admin company lifecycle and audit APIs are implemented. Still not in this slice: shop product CRUD (staff, services, clients, scheduling), booking links/confirm page, conversations/inbox persistence, WhatsApp Cloud API/webhook, templates, media, notifications, WhatsApp/booking history backends, OpenAPI file, River queue/`cmd/worker`, and production backup automation. Docker deployment and the first-super-admin bootstrap are covered by the `Dockerfile` and `cmd/bootstrap`. See §10 of the architecture doc for the build order.
