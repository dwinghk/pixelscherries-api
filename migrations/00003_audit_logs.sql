-- +goose Up
CREATE TABLE audit_logs (
    id uuid PRIMARY KEY,
    business_id uuid REFERENCES businesses (id) ON DELETE SET NULL,
    actor_user_id uuid REFERENCES users (id) ON DELETE SET NULL,
    action text NOT NULL CHECK (length(action) > 0),
    entity_type text NOT NULL CHECK (length(entity_type) > 0),
    entity_id uuid,
    metadata jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(metadata) = 'object'),
    ip inet,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX audit_logs_created_at_idx ON audit_logs (created_at DESC);
CREATE INDEX audit_logs_business_created_idx ON audit_logs (business_id, created_at DESC);
CREATE INDEX audit_logs_actor_created_idx ON audit_logs (actor_user_id, created_at DESC);

-- +goose Down
DROP INDEX audit_logs_actor_created_idx;
DROP INDEX audit_logs_business_created_idx;
DROP INDEX audit_logs_created_at_idx;
DROP TABLE audit_logs;
