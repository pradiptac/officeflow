-- +goose Up

-- Who else can reach a single document. A share only gives access; a role that denies it wins.
CREATE TABLE document_shares (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL,
    document_id   uuid NOT NULL,
    user_id       uuid,
    group_id      uuid,
    department_id uuid, -- its members, not those of the departments below it
    can_edit      boolean NOT NULL, -- title, description and new versions
    expires_at    timestamptz,
    created_by    uuid NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    CHECK (num_nonnulls(user_id, group_id, department_id) = 1),
    CONSTRAINT document_shares_unique UNIQUE NULLS NOT DISTINCT (tenant_id, document_id, user_id, group_id, department_id),
    CONSTRAINT document_shares_document FOREIGN KEY (tenant_id, document_id) REFERENCES documents (tenant_id, id),
    CONSTRAINT document_shares_user FOREIGN KEY (tenant_id, user_id) REFERENCES users (tenant_id, id),
    CONSTRAINT document_shares_group FOREIGN KEY (tenant_id, group_id) REFERENCES groups (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT document_shares_department FOREIGN KEY (tenant_id, department_id) REFERENCES departments (tenant_id, id) ON DELETE CASCADE,
    FOREIGN KEY (tenant_id, created_by) REFERENCES users (tenant_id, id)
);
CREATE INDEX document_shares_by_user ON document_shares (tenant_id, user_id) WHERE user_id IS NOT NULL;
CREATE INDEX document_shares_by_group ON document_shares (tenant_id, group_id) WHERE group_id IS NOT NULL;
CREATE INDEX document_shares_by_department ON document_shares (tenant_id, department_id) WHERE department_id IS NOT NULL;
CREATE INDEX document_shares_by_creator ON document_shares (tenant_id, created_by);

ALTER TABLE document_shares ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON document_shares TO dms_app USING (tenant_id = current_tenant_id());
GRANT SELECT, INSERT, DELETE, UPDATE (can_edit, expires_at, created_by, created_at) ON document_shares TO dms_app;

-- +goose Down
DROP TABLE document_shares;
