-- BookingSys baseline schema for an EMPTY database.
--
-- This is the manual fallback for goose migrations 00001_extensions.sql and
-- 00002_foundation.sql. The normal path is to let the API container run
-- `/app/migrate up` at startup. Use this file only when that cannot run and
-- the target database has no BookingSys tables.
--
-- Important:
--   * Run it as the same role used in DATABASE_URL (for example `pixels`),
--     or grant that role ownership/privileges afterwards.
--   * Run it against the same database as DATABASE_URL.
--   * It records goose versions 0, 1 and 2 so a later `migrate up` does not
--     reapply the baseline; it applies any newer migrations (for example 3/4).
--   * If tables already exist, the transaction fails. Do not work around that;
--     inspect the existing schema and goose_db_version instead.
--   * The role needs USAGE and CREATE on schema public. It also needs CREATE
--     on the database for citext and btree_gist, or those extensions must
--     already be installed by a privileged role.
--   * If this fails inside pgAdmin's Query Tool, execute ROLLBACK; (or close
--     and reconnect the Query Tool) before running any further query. The
--     aborted transaction rejects everything until it ends (SQLSTATE 25P02).
--
-- Future schema changes belong in goose migrations, not in this baseline file.

BEGIN;

SET search_path TO public;

DO $$
BEGIN
    IF NOT has_schema_privilege(current_user, 'public', 'USAGE')
       OR NOT has_schema_privilege(current_user, 'public', 'CREATE') THEN
        RAISE EXCEPTION
            'role % lacks USAGE/CREATE on schema public. Ask the database owner to run: GRANT USAGE, CREATE ON SCHEMA public TO %;',
            current_user, current_user;
    END IF;
END
$$;

CREATE EXTENSION IF NOT EXISTS citext;
CREATE EXTENSION IF NOT EXISTS btree_gist;

CREATE TABLE businesses (
    id uuid PRIMARY KEY,
    name text NOT NULL,
    slug text NOT NULL UNIQUE,
    timezone text NOT NULL DEFAULT 'Asia/Hong_Kong',
    currency char(3) NOT NULL DEFAULT 'HKD',
    plan text NOT NULL DEFAULT 'starter',
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'suspended')),
    settings jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz
);

CREATE TABLE users (
    id uuid PRIMARY KEY,
    business_id uuid REFERENCES businesses (id),
    email citext NOT NULL UNIQUE,
    password_hash text NOT NULL,
    name text NOT NULL,
    role text NOT NULL CHECK (role IN ('super_admin', 'shop_admin', 'staff')),
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'invited', 'disabled')),
    last_login_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT users_super_admin_business_check CHECK ((role = 'super_admin') = (business_id IS NULL))
);

CREATE INDEX users_business_id_idx ON users (business_id);

CREATE TABLE user_sessions (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    refresh_token_hash bytea NOT NULL UNIQUE,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    user_agent text NOT NULL DEFAULT '',
    ip inet,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX user_sessions_user_id_idx ON user_sessions (user_id);
CREATE INDEX user_sessions_active_expiry_idx ON user_sessions (expires_at) WHERE revoked_at IS NULL;

CREATE TABLE staff (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL REFERENCES businesses (id),
    user_id uuid UNIQUE REFERENCES users (id),
    display_name text NOT NULL,
    title text,
    is_bookable boolean NOT NULL DEFAULT true,
    sort_order integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz,
    UNIQUE (business_id, id)
);

CREATE TABLE services (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL REFERENCES businesses (id),
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    duration_minutes integer NOT NULL CHECK (duration_minutes > 0),
    price_minor bigint NOT NULL CHECK (price_minor >= 0),
    is_active boolean NOT NULL DEFAULT true,
    sort_order integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz,
    UNIQUE (business_id, id)
);

CREATE TABLE clients (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL REFERENCES businesses (id),
    phone_e164 text NOT NULL,
    name text NOT NULL,
    notes text NOT NULL DEFAULT '',
    tags text[] NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz,
    UNIQUE (business_id, id)
);

CREATE UNIQUE INDEX clients_business_phone_active_idx
    ON clients (business_id, phone_e164) WHERE deleted_at IS NULL;
CREATE INDEX clients_tags_gin_idx ON clients USING gin (tags);

CREATE TABLE staff_services (
    business_id uuid NOT NULL,
    staff_id uuid NOT NULL,
    service_id uuid NOT NULL,
    PRIMARY KEY (staff_id, service_id),
    CONSTRAINT staff_services_staff_fk FOREIGN KEY (business_id, staff_id)
        REFERENCES staff (business_id, id) ON DELETE CASCADE,
    CONSTRAINT staff_services_service_fk FOREIGN KEY (business_id, service_id)
        REFERENCES services (business_id, id) ON DELETE CASCADE
);

CREATE TABLE staff_working_hours (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL,
    staff_id uuid NOT NULL,
    weekday smallint NOT NULL CHECK (weekday BETWEEN 0 AND 6),
    start_time time NOT NULL,
    end_time time NOT NULL,
    CHECK (start_time < end_time),
    CONSTRAINT staff_working_hours_staff_fk FOREIGN KEY (business_id, staff_id)
        REFERENCES staff (business_id, id) ON DELETE CASCADE
);

CREATE INDEX staff_working_hours_lookup_idx
    ON staff_working_hours (business_id, staff_id, weekday);

-- Mark the two baseline migrations as applied. goose v3 uses this table to
-- decide what remains pending; without these rows the next startup would try
-- to run CREATE TABLE again and fail.
CREATE TABLE goose_db_version (
    id integer GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,
    version_id bigint NOT NULL,
    is_applied boolean NOT NULL,
    tstamp timestamp without time zone NOT NULL DEFAULT now()
);

INSERT INTO goose_db_version (version_id, is_applied) VALUES
    (0, true),
    (1, true),
    (2, true);

COMMIT;

SELECT tablename
FROM pg_tables
WHERE schemaname = 'public'
ORDER BY tablename;

SELECT version_id, is_applied
FROM goose_db_version
ORDER BY id;
