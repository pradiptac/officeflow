-- +goose Up
-- Looking something up in the audit log (ADR-034).

-- The document that an entry is about, also if it is an entry of a workflow. Row Level
-- Security would keep the database from using an index on a part of the details.
ALTER TABLE audit_logs ADD document_id text
    GENERATED ALWAYS AS (CASE WHEN resource_type = 'document' THEN resource_id ELSE details->>'document_id' END) STORED;
CREATE INDEX audit_logs_document ON audit_logs (tenant_id, document_id, occurred_at DESC, id) WHERE document_id IS NOT NULL;
CREATE INDEX audit_logs_resource ON audit_logs (tenant_id, resource_id, occurred_at DESC, id);
CREATE INDEX audit_logs_person ON audit_logs (tenant_id, actor_user_id, occurred_at DESC, id) WHERE actor_user_id IS NOT NULL;
CREATE INDEX audit_logs_action ON audit_logs (tenant_id, action, occurred_at DESC, id);

-- +goose Down
DROP INDEX audit_logs_action, audit_logs_person, audit_logs_resource;
ALTER TABLE audit_logs DROP document_id;
