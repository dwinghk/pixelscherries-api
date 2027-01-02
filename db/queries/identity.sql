-- name: GetUserByEmail :one
SELECT
    u.id,
    u.business_id,
    u.email,
    u.password_hash,
    u.name,
    u.role,
    u.status,
    u.last_login_at,
    u.created_at,
    u.updated_at,
    b.name AS business_name,
    COALESCE(b.status = 'active' AND b.deleted_at IS NULL, false)::boolean AS business_active,
    s.id AS staff_id
FROM users u
LEFT JOIN businesses b ON b.id = u.business_id
LEFT JOIN staff s ON s.user_id = u.id AND s.deleted_at IS NULL
WHERE u.email = sqlc.arg(email)::citext;

-- name: GetUserByID :one
SELECT
    u.id,
    u.business_id,
    u.email,
    u.password_hash,
    u.name,
    u.role,
    u.status,
    u.last_login_at,
    u.created_at,
    u.updated_at,
    b.name AS business_name,
    COALESCE(b.status = 'active' AND b.deleted_at IS NULL, false)::boolean AS business_active,
    s.id AS staff_id
FROM users u
LEFT JOIN businesses b ON b.id = u.business_id
LEFT JOIN staff s ON s.user_id = u.id AND s.deleted_at IS NULL
WHERE u.id = sqlc.arg(id)::uuid;

-- name: TouchLogin :exec
UPDATE users
SET last_login_at = sqlc.arg(login_at)::timestamptz,
    updated_at = sqlc.arg(login_at)::timestamptz
WHERE id = sqlc.arg(user_id)::uuid;

-- name: CreateSession :exec
INSERT INTO user_sessions (id, user_id, refresh_token_hash, expires_at, user_agent, ip)
VALUES (
    sqlc.arg(id)::uuid,
    sqlc.arg(user_id)::uuid,
    sqlc.arg(refresh_token_hash)::bytea,
    sqlc.arg(expires_at)::timestamptz,
    sqlc.arg(user_agent)::text,
    NULLIF(sqlc.arg(ip)::text, '')::inet
);

-- name: GetSessionByHashForUpdate :one
SELECT
    id,
    user_id,
    refresh_token_hash,
    expires_at,
    revoked_at,
    user_agent,
    COALESCE(host(ip), ''::text)::text AS ip,
    created_at
FROM user_sessions
WHERE refresh_token_hash = sqlc.arg(refresh_token_hash)::bytea
FOR UPDATE;

-- name: RevokeSession :exec
UPDATE user_sessions
SET revoked_at = sqlc.arg(revoked_at)::timestamptz
WHERE id = sqlc.arg(id)::uuid
  AND revoked_at IS NULL;

-- name: RevokeSessionByHash :exec
UPDATE user_sessions
SET revoked_at = sqlc.arg(revoked_at)::timestamptz
WHERE refresh_token_hash = sqlc.arg(refresh_token_hash)::bytea
  AND revoked_at IS NULL;
