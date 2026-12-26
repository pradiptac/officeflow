-- +goose Up

-- What a load test with a million documents has shown (ADR-046).
CREATE INDEX documents_deleted ON documents (tenant_id, id) WHERE deleted_at IS NOT NULL;

-- +goose Down
DROP INDEX documents_deleted;
