-- name: AdminOverview :one
SELECT
    (SELECT count(*) FROM businesses b WHERE b.deleted_at IS NULL AND b.status = 'active')::bigint AS active_businesses,
    (SELECT count(*) FROM businesses b WHERE b.deleted_at IS NULL AND b.status = 'suspended')::bigint AS suspended_businesses,
    (SELECT count(*) FROM clients c
     JOIN businesses b ON b.id = c.business_id
     WHERE c.deleted_at IS NULL AND b.deleted_at IS NULL)::bigint AS clients,
    (SELECT count(*) FROM staff s
     JOIN businesses b ON b.id = s.business_id
     WHERE s.deleted_at IS NULL AND b.deleted_at IS NULL)::bigint AS staff;

-- name: AdminActorIsActive :one
SELECT EXISTS (
    SELECT 1
    FROM users u
    WHERE u.id = sqlc.arg(actor_id)::uuid
      AND u.role = 'super_admin'
      AND u.status = 'active'
)::boolean AS active;

-- name: AdminListBusinesses :many
SELECT
    b.id,
    b.name,
    b.slug,
    b.phone_e164,
    b.whatsapp_e164,
    b.plan,
    b.status,
    b.created_at,
    b.updated_at,
    COALESCE(o.name, '') AS owner_name,
    COALESCE(o.email::text, ''::text) AS owner_email,
    (SELECT count(*) FROM staff s
     WHERE s.business_id = b.id AND s.deleted_at IS NULL)::bigint AS staff_count
FROM businesses b
LEFT JOIN LATERAL (
    SELECT u.name, u.email
    FROM users u
    WHERE u.business_id = b.id AND u.role = 'shop_admin'
    ORDER BY u.created_at ASC, u.id ASC
    LIMIT 1
) o ON true
WHERE b.deleted_at IS NULL
  AND (sqlc.arg(status)::text = '' OR b.status = sqlc.arg(status)::text)
  AND (sqlc.arg(query)::text = ''
       OR b.name ILIKE '%' || sqlc.arg(query)::text || '%'
       OR b.slug ILIKE '%' || sqlc.arg(query)::text || '%'
       OR COALESCE(b.phone_e164, '') ILIKE '%' || sqlc.arg(query)::text || '%'
       OR COALESCE(b.whatsapp_e164, '') ILIKE '%' || sqlc.arg(query)::text || '%'
       OR COALESCE(o.name, '') ILIKE '%' || sqlc.arg(query)::text || '%'
       OR COALESCE(o.email::text, '') ILIKE '%' || sqlc.arg(query)::text || '%')
ORDER BY b.created_at DESC, b.id DESC
LIMIT sqlc.arg(limit_count)
OFFSET sqlc.arg(offset_count);

-- name: AdminCountBusinesses :one
SELECT count(*)::bigint
FROM businesses b
LEFT JOIN LATERAL (
    SELECT u.name, u.email
    FROM users u
    WHERE u.business_id = b.id AND u.role = 'shop_admin'
    ORDER BY u.created_at ASC, u.id ASC
    LIMIT 1
) o ON true
WHERE b.deleted_at IS NULL
  AND (sqlc.arg(status)::text = '' OR b.status = sqlc.arg(status)::text)
  AND (sqlc.arg(query)::text = ''
       OR b.name ILIKE '%' || sqlc.arg(query)::text || '%'
       OR b.slug ILIKE '%' || sqlc.arg(query)::text || '%'
       OR COALESCE(b.phone_e164, '') ILIKE '%' || sqlc.arg(query)::text || '%'
       OR COALESCE(b.whatsapp_e164, '') ILIKE '%' || sqlc.arg(query)::text || '%'
       OR COALESCE(o.name, '') ILIKE '%' || sqlc.arg(query)::text || '%'
       OR COALESCE(o.email::text, '') ILIKE '%' || sqlc.arg(query)::text || '%');

-- name: AdminGetBusiness :one
SELECT
    b.id,
    b.name,
    b.slug,
    b.timezone,
    b.currency,
    b.plan,
    b.status,
    b.phone_e164,
    b.whatsapp_e164,
    b.created_at,
    b.updated_at,
    COALESCE(o.id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS owner_id,
    COALESCE(o.name, '') AS owner_name,
    COALESCE(o.email::text, ''::text) AS owner_email,
    (SELECT count(*) FROM staff s
     WHERE s.business_id = b.id AND s.deleted_at IS NULL)::bigint AS staff_count,
    (SELECT count(*) FROM services sv
     WHERE sv.business_id = b.id AND sv.deleted_at IS NULL)::bigint AS service_count,
    (SELECT count(*) FROM clients c
     WHERE c.business_id = b.id AND c.deleted_at IS NULL)::bigint AS client_count,
    (SELECT count(*) FROM users u
     WHERE u.business_id = b.id)::bigint AS user_count
FROM businesses b
LEFT JOIN LATERAL (
    SELECT u.id, u.name, u.email
    FROM users u
    WHERE u.business_id = b.id AND u.role = 'shop_admin'
    ORDER BY u.created_at ASC, u.id ASC
    LIMIT 1
) o ON true
WHERE b.id = sqlc.arg(business_id)::uuid
  AND b.deleted_at IS NULL;

-- name: AdminListAuditLogs :many
SELECT
    a.id,
    a.created_at,
    a.action,
    a.entity_type,
    a.entity_id,
    a.business_id,
    a.metadata,
    COALESCE(host(a.ip), '')::text AS ip,
    COALESCE(actor.name, '') AS actor_name,
    COALESCE(actor.email::text, ''::text) AS actor_email,
    b.name AS business_name
FROM audit_logs a
LEFT JOIN users actor ON actor.id = a.actor_user_id
LEFT JOIN businesses b ON b.id = a.business_id
WHERE (sqlc.arg(actor_query)::text = ''
       OR COALESCE(actor.name, '') ILIKE '%' || sqlc.arg(actor_query)::text || '%'
       OR COALESCE(actor.email::text, '') ILIKE '%' || sqlc.arg(actor_query)::text || '%')
  AND (sqlc.arg(action)::text = '' OR a.action = sqlc.arg(action)::text)
  AND (sqlc.narg(business_id)::uuid IS NULL OR a.business_id = sqlc.narg(business_id)::uuid)
  AND (sqlc.narg(from_at)::timestamptz IS NULL OR a.created_at >= sqlc.narg(from_at)::timestamptz)
  AND (sqlc.narg(to_at)::timestamptz IS NULL OR a.created_at <= sqlc.narg(to_at)::timestamptz)
ORDER BY a.created_at DESC, a.id DESC
LIMIT sqlc.arg(limit_count)
OFFSET sqlc.arg(offset_count);

-- name: AdminCountAuditLogs :one
SELECT count(*)::bigint
FROM audit_logs a
LEFT JOIN users actor ON actor.id = a.actor_user_id
WHERE (sqlc.arg(actor_query)::text = ''
       OR COALESCE(actor.name, '') ILIKE '%' || sqlc.arg(actor_query)::text || '%'
       OR COALESCE(actor.email::text, '') ILIKE '%' || sqlc.arg(actor_query)::text || '%')
  AND (sqlc.arg(action)::text = '' OR a.action = sqlc.arg(action)::text)
  AND (sqlc.narg(business_id)::uuid IS NULL OR a.business_id = sqlc.narg(business_id)::uuid)
  AND (sqlc.narg(from_at)::timestamptz IS NULL OR a.created_at >= sqlc.narg(from_at)::timestamptz)
  AND (sqlc.narg(to_at)::timestamptz IS NULL OR a.created_at <= sqlc.narg(to_at)::timestamptz);

-- name: AdminCreateBusiness :exec
INSERT INTO businesses (id, name, slug, timezone, currency, plan, status, phone_e164, whatsapp_e164)
VALUES (
    sqlc.arg(id)::uuid,
    sqlc.arg(name)::text,
    sqlc.arg(slug)::text,
    sqlc.arg(timezone)::text,
    sqlc.arg(currency)::text,
    sqlc.arg(plan)::text,
    'active',
    sqlc.arg(phone)::text,
    sqlc.arg(whatsapp)::text
);

-- name: AdminCreateShopAdmin :exec
INSERT INTO users (id, business_id, email, password_hash, name, role, status)
VALUES (
    sqlc.arg(id)::uuid,
    sqlc.arg(business_id)::uuid,
    sqlc.arg(email)::citext,
    sqlc.arg(password_hash)::text,
    sqlc.arg(name)::text,
    'shop_admin',
    'active'
);

-- name: AdminAppendAudit :exec
INSERT INTO audit_logs (id, business_id, actor_user_id, action, entity_type, entity_id, metadata, ip)
VALUES (
    sqlc.arg(id)::uuid,
    sqlc.arg(business_id)::uuid,
    sqlc.arg(actor_user_id)::uuid,
    sqlc.arg(action)::text,
    sqlc.arg(entity_type)::text,
    sqlc.arg(entity_id)::uuid,
    sqlc.arg(metadata)::text::jsonb,
    NULLIF(sqlc.arg(ip)::text, '')::inet
);

-- name: AdminGetBusinessForUpdate :one
SELECT id, name, slug, plan, status, phone_e164, whatsapp_e164
FROM businesses
WHERE id = sqlc.arg(id)::uuid
  AND deleted_at IS NULL
FOR UPDATE;

-- name: AdminUpdateBusiness :exec
UPDATE businesses
SET plan = sqlc.arg(plan)::text,
    status = sqlc.arg(status)::text,
    phone_e164 = sqlc.narg(phone)::text,
    whatsapp_e164 = sqlc.narg(whatsapp)::text,
    updated_at = sqlc.arg(updated_at)::timestamptz
WHERE id = sqlc.arg(id)::uuid
  AND deleted_at IS NULL;

-- name: AdminRevokeBusinessSessions :exec
UPDATE user_sessions
SET revoked_at = sqlc.arg(revoked_at)::timestamptz
WHERE revoked_at IS NULL
  AND user_id IN (SELECT id FROM users WHERE business_id = sqlc.arg(business_id)::uuid);

-- name: AdminDeleteBusiness :exec
DELETE FROM businesses
WHERE id = sqlc.arg(id)::uuid
  AND deleted_at IS NULL;
