-- Roles dms_owner (runs migrations) and dms_app (used by the DMS) are created by
-- deployments/postgres/init.sh, because roles belong to the server, not to one database.

-- +goose Up

-- NULL without a tenant, so every policy below then matches no row.
CREATE FUNCTION current_tenant_id() RETURNS uuid
    LANGUAGE sql STABLE PARALLEL SAFE
    RETURN nullif(current_setting('app.tenant_id', true), '')::uuid;

CREATE TABLE tenants (
    id         uuid PRIMARY KEY,
    slug       text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$'),
    name       text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
    status     text NOT NULL DEFAULT 'provisioning' CHECK (status IN ('provisioning', 'active', 'suspended')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
COMMENT ON COLUMN tenants.slug IS 'Host name label and name of the Keycloak realm';

ALTER TABLE tenants ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON tenants TO dms_app USING (id = current_tenant_id());
GRANT SELECT ON tenants TO dms_app;

-- +goose Down
DROP TABLE tenants;
DROP FUNCTION current_tenant_id();
