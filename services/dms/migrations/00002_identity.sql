-- +goose Up

-- These names are used by the platform itself.
ALTER TABLE tenants ADD CONSTRAINT tenants_slug_not_reserved
    CHECK (slug NOT IN ('admin', 'api', 'app', 'auth', 'mail', 'master', 'platform', 'static', 'status', 'www'));

-- The only way to look at tenants without being in one: exact name, active only.
-- Runs with the rights of dms_owner, therefore the fixed search path.
CREATE FUNCTION find_active_tenant(wanted text) RETURNS TABLE (id uuid, name text)
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$ SELECT t.id, t.name FROM public.tenants t WHERE t.slug = wanted AND t.status = 'active' $$;
REVOKE EXECUTE ON FUNCTION find_active_tenant(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION find_active_tenant(text) TO dms_app;

CREATE TABLE users (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants (id),
    email        text NOT NULL CHECK (char_length(email) BETWEEN 3 AND 254),
    display_name text NOT NULL DEFAULT '' CHECK (char_length(display_name) <= 200),
    status       text NOT NULL DEFAULT 'invited' CHECK (status IN ('invited', 'active', 'disabled')),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, id) -- target for foreign keys that must stay inside one tenant
);
CREATE UNIQUE INDEX users_email ON users (tenant_id, lower(email));

-- Who a login is: issuer and subject, never the email address (ADR-003).
CREATE TABLE identity_links (
    tenant_id  uuid NOT NULL,
    issuer     text NOT NULL,
    subject    text NOT NULL,
    user_id    uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, issuer, subject),
    FOREIGN KEY (tenant_id, user_id) REFERENCES users (tenant_id, id)
);
CREATE INDEX identity_links_user ON identity_links (tenant_id, user_id);

CREATE TABLE sessions (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL,
    user_id       uuid NOT NULL,
    token_hash    bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    refresh_token bytea NOT NULL, -- encrypted
    created_at    timestamptz NOT NULL DEFAULT now(),
    expires_at    timestamptz NOT NULL,
    verified_at   timestamptz NOT NULL DEFAULT now(), -- last time Keycloak confirmed the login
    next_check_at timestamptz NOT NULL,
    FOREIGN KEY (tenant_id, user_id) REFERENCES users (tenant_id, id)
);
CREATE INDEX sessions_user ON sessions (tenant_id, user_id);

-- The DMS can add and read entries, but not change or remove them.
CREATE TABLE audit_logs (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants (id),
    occurred_at   timestamptz NOT NULL DEFAULT now(),
    actor_kind    text NOT NULL CHECK (actor_kind IN ('user', 'operator', 'system')),
    actor_user_id uuid,
    action        text NOT NULL,
    resource_type text NOT NULL,
    resource_id   text NOT NULL,
    outcome       text NOT NULL CHECK (outcome IN ('success', 'denied')),
    request_id    text NOT NULL,
    details       jsonb NOT NULL DEFAULT '{}',
    CHECK ((actor_kind = 'user') = (actor_user_id IS NOT NULL)),
    FOREIGN KEY (tenant_id, actor_user_id) REFERENCES users (tenant_id, id)
);
CREATE INDEX audit_logs_time ON audit_logs (tenant_id, occurred_at DESC, id);

ALTER TABLE users ENABLE ROW LEVEL SECURITY;
ALTER TABLE identity_links ENABLE ROW LEVEL SECURITY;
ALTER TABLE sessions ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_logs ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON users TO dms_app USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON identity_links TO dms_app USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON sessions TO dms_app USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON audit_logs TO dms_app USING (tenant_id = current_tenant_id());
GRANT SELECT, INSERT, UPDATE ON users TO dms_app;
GRANT SELECT, INSERT ON identity_links TO dms_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON sessions TO dms_app;
GRANT SELECT, INSERT ON audit_logs TO dms_app;

-- +goose Down
DROP TABLE audit_logs, sessions, identity_links, users;
DROP FUNCTION find_active_tenant(text);
ALTER TABLE tenants DROP CONSTRAINT tenants_slug_not_reserved;
