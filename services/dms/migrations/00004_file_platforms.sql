-- +goose Up

-- Where the files of a tenant are. Set by operators with tenantctl; the DMS only reads it.
CREATE TABLE file_platforms (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL UNIQUE REFERENCES tenants (id), -- one per tenant for now
    endpoint     text NOT NULL CHECK (endpoint ~ '^https?://[^/@?#]+$'),
    space_id     text NOT NULL UNIQUE CHECK (char_length(space_id) BETWEEN 1 AND 200), -- two tenants can never share one
    connected_at timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, id)
);
COMMENT ON COLUMN file_platforms.space_id IS 'OpenCloud space that holds all documents of the tenant';

ALTER TABLE file_platforms ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON file_platforms TO dms_app USING (tenant_id = current_tenant_id());
GRANT SELECT ON file_platforms TO dms_app;

-- +goose Down
DROP TABLE file_platforms;
