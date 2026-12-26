-- The people who run the platform, their logins, and what they have done (ADR-035).
-- The role dms_platform sees tenants as a whole: names, state and numbers. It cannot read
-- anything that belongs to the people of a tenant.

-- +goose Up
CREATE TABLE operators (
    id           uuid PRIMARY KEY,
    email        text NOT NULL CHECK (char_length(email) BETWEEN 3 AND 254),
    display_name text NOT NULL DEFAULT '' CHECK (char_length(display_name) <= 200),
    subject      text NOT NULL UNIQUE, -- the account in the realm "platform"
    active       boolean NOT NULL DEFAULT true,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX operators_email ON operators (lower(email));

CREATE TABLE operator_sessions (
    id            uuid PRIMARY KEY,
    operator_id   uuid NOT NULL REFERENCES operators (id),
    token_hash    bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    refresh_token bytea NOT NULL, -- encrypted
    created_at    timestamptz NOT NULL DEFAULT now(),
    expires_at    timestamptz NOT NULL,
    verified_at   timestamptz NOT NULL DEFAULT now(), -- last time Keycloak confirmed the login
    next_check_at timestamptz NOT NULL
);
CREATE INDEX operator_sessions_operator ON operator_sessions (operator_id);

-- Entries can be added, but not changed or removed. What concerns one tenant is in its own
-- audit log too, without the name of the operator and without what is internal.
CREATE TABLE platform_logs (
    id          uuid PRIMARY KEY,
    occurred_at timestamptz NOT NULL DEFAULT now(),
    actor_kind  text NOT NULL CHECK (actor_kind IN ('operator', 'command', 'system')), -- command: tenantctl
    operator_id uuid REFERENCES operators (id),
    action      text NOT NULL,
    tenant_id   uuid REFERENCES tenants (id), -- that it concerns, if any
    outcome     text NOT NULL CHECK (outcome IN ('success', 'denied')),
    request_id  text NOT NULL,
    details     jsonb NOT NULL DEFAULT '{}',
    CHECK ((actor_kind = 'operator') = (operator_id IS NOT NULL))
);
CREATE INDEX platform_logs_tenant ON platform_logs (tenant_id, id DESC); -- IDs follow the time

ALTER TABLE operators ENABLE ROW LEVEL SECURITY;
ALTER TABLE operator_sessions ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform_logs ENABLE ROW LEVEL SECURITY;
CREATE POLICY platform ON operators TO dms_platform USING (true);
CREATE POLICY platform ON operator_sessions TO dms_platform USING (true);
CREATE POLICY platform ON platform_logs TO dms_platform USING (true);
GRANT SELECT, UPDATE (display_name, updated_at) ON operators TO dms_platform; -- only tenantctl adds and removes them
GRANT SELECT, INSERT, UPDATE, DELETE ON operator_sessions TO dms_platform;
GRANT SELECT, INSERT ON platform_logs TO dms_platform;

-- It reads all tenants, but changes only the one that is set for the transaction.
CREATE POLICY platform_reads ON tenants FOR SELECT TO dms_platform USING (true);
CREATE POLICY platform_changes ON tenants FOR UPDATE TO dms_platform USING (id = current_tenant_id());
CREATE POLICY platform_reads ON file_platforms FOR SELECT TO dms_platform USING (true);
CREATE POLICY platform_changes ON file_platforms FOR UPDATE TO dms_platform USING (tenant_id = current_tenant_id());
CREATE POLICY platform_reads ON storage_usage FOR SELECT TO dms_platform USING (true);
CREATE POLICY platform_ends ON sessions FOR ALL TO dms_platform USING (tenant_id = current_tenant_id());
CREATE POLICY platform_adds ON audit_logs FOR INSERT TO dms_platform WITH CHECK (tenant_id = current_tenant_id());
GRANT SELECT, UPDATE (status, updated_at) ON tenants TO dms_platform;
GRANT SELECT (tenant_id, quota, max_file_size), UPDATE (quota, max_file_size, updated_at) ON file_platforms TO dms_platform;
GRANT SELECT ON storage_usage TO dms_platform;
GRANT SELECT (tenant_id), DELETE ON sessions TO dms_platform;
GRANT INSERT ON audit_logs TO dms_platform;

-- +goose Down
REVOKE ALL ON tenants, file_platforms, storage_usage, sessions, audit_logs FROM dms_platform;
DROP POLICY platform_adds ON audit_logs;
DROP POLICY platform_ends ON sessions;
DROP POLICY platform_reads ON storage_usage;
DROP POLICY platform_changes ON file_platforms;
DROP POLICY platform_reads ON file_platforms;
DROP POLICY platform_changes ON tenants;
DROP POLICY platform_reads ON tenants;
DROP TABLE platform_logs, operator_sessions, operators;
