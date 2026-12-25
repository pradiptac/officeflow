-- +goose Up

-- Every document has one entry in the search index (ADR-026). This table is the outbox for it:
-- triggers count every change in the transaction of the change, so none can be forgotten.
CREATE TABLE search_entries (
    tenant_id   uuid NOT NULL,
    document_id uuid NOT NULL,
    wanted      bigint NOT NULL DEFAULT 1, -- goes up with every change
    indexed     bigint NOT NULL DEFAULT 0, -- "wanted" at the moment when the entry in the index was read
    indexed_at  timestamptz,
    attempts    integer NOT NULL DEFAULT 0, -- since the last success or change
    next_try_at timestamptz NOT NULL DEFAULT now(),
    problem     text NOT NULL DEFAULT '', -- of the last attempt
    PRIMARY KEY (tenant_id, document_id),
    FOREIGN KEY (tenant_id, document_id) REFERENCES documents (tenant_id, id),
    CHECK (indexed <= wanted)
);
CREATE INDEX search_entries_due ON search_entries (tenant_id, next_try_at) WHERE indexed < wanted;

-- When the index was last compared with the database, and with which meaning of its fields
-- it was written. A row appears with the first comparison.
CREATE TABLE search_checks (
    tenant_id  uuid PRIMARY KEY REFERENCES tenants (id),
    format     integer NOT NULL,
    due_at     timestamptz NOT NULL,
    checked_at timestamptz
);

ALTER TABLE search_entries ENABLE ROW LEVEL SECURITY;
ALTER TABLE search_checks ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON search_entries TO dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON search_checks TO dms_worker USING (tenant_id = current_tenant_id());
GRANT SELECT, UPDATE (wanted, indexed, indexed_at, attempts, next_try_at, problem) ON search_entries TO dms_worker;
GRANT SELECT, UPDATE (format, due_at, checked_at) ON search_checks TO dms_worker;

INSERT INTO search_entries (tenant_id, document_id) SELECT tenant_id, id FROM documents;

-- The entries of all documents in which something has changed that people can search for.
-- +goose StatementBegin
CREATE FUNCTION search_entry_wanted() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
    DECLARE
        tenant uuid := CASE WHEN TG_OP = 'DELETE' THEN OLD.tenant_id ELSE NEW.tenant_id END;
        changed uuid[];
    BEGIN
        CASE TG_TABLE_NAME
        WHEN 'documents' THEN
            changed := ARRAY[NEW.id];
        WHEN 'workflow_instances' THEN
            changed := ARRAY[NEW.document_id];
        WHEN 'document_tags' THEN
            changed := ARRAY[CASE WHEN TG_OP = 'DELETE' THEN OLD.document_id ELSE NEW.document_id END];
        WHEN 'tag_names' THEN
            changed := ARRAY(SELECT x.document_id FROM public.document_tags x
                WHERE x.tenant_id = tenant AND x.tag_id = CASE WHEN TG_OP = 'DELETE' THEN OLD.tag_id ELSE NEW.tag_id END);
        WHEN 'users' THEN
            changed := ARRAY(SELECT d.id FROM public.documents d WHERE d.tenant_id = tenant AND d.owner_id = NEW.id);
        WHEN 'departments' THEN
            changed := ARRAY(SELECT d.id FROM public.documents d WHERE d.tenant_id = tenant AND d.department_id = NEW.id);
        WHEN 'document_templates' THEN
            changed := ARRAY(SELECT d.id FROM public.documents d WHERE d.tenant_id = tenant AND d.template_id = NEW.id);
        END CASE;
        -- Always in the same order, so that two changes cannot block each other.
        INSERT INTO public.search_entries AS e (tenant_id, document_id) SELECT tenant, c FROM unnest(changed) c ORDER BY c
            ON CONFLICT (tenant_id, document_id) DO UPDATE SET wanted = e.wanted + 1, attempts = 0, next_try_at = now();
        RETURN NULL;
    END
    $$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION search_entry_wanted() FROM PUBLIC;
CREATE TRIGGER search_entry AFTER INSERT OR UPDATE ON documents FOR EACH ROW EXECUTE FUNCTION search_entry_wanted();
CREATE TRIGGER search_entry AFTER INSERT OR DELETE ON document_tags FOR EACH ROW EXECUTE FUNCTION search_entry_wanted();
CREATE TRIGGER search_entry AFTER INSERT OR UPDATE OF state ON workflow_instances FOR EACH ROW EXECUTE FUNCTION search_entry_wanted();
CREATE TRIGGER search_entry AFTER INSERT OR UPDATE OR DELETE ON tag_names FOR EACH ROW EXECUTE FUNCTION search_entry_wanted();
CREATE TRIGGER search_entry AFTER UPDATE OF display_name ON users FOR EACH ROW WHEN (OLD.display_name IS DISTINCT FROM NEW.display_name) EXECUTE FUNCTION search_entry_wanted();
CREATE TRIGGER search_entry AFTER UPDATE OF name ON departments FOR EACH ROW WHEN (OLD.name IS DISTINCT FROM NEW.name) EXECUTE FUNCTION search_entry_wanted();
CREATE TRIGGER search_entry AFTER UPDATE OF name ON document_templates FOR EACH ROW WHEN (OLD.name IS DISTINCT FROM NEW.name) EXECUTE FUNCTION search_entry_wanted();

-- What an entry consists of.
CREATE POLICY worker_isolation ON tag_names TO dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY worker_isolation ON document_template_versions TO dms_worker USING (tenant_id = current_tenant_id());
GRANT SELECT ON tag_names, document_template_versions TO dms_worker;
GRANT SELECT (display_name) ON users TO dms_worker;

-- Reserves entries that must be written, all of one tenant. The tenants take turns.
CREATE FUNCTION claim_search_entries(after_tenant uuid, most integer, lease interval) RETURNS TABLE (tenant uuid, document uuid)
    LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
        WITH chosen AS (
            (SELECT e.tenant_id FROM public.search_entries e JOIN public.tenants t ON t.id = e.tenant_id AND t.status = 'active'
                WHERE e.indexed < e.wanted AND e.next_try_at <= now() AND e.tenant_id > after_tenant ORDER BY e.tenant_id LIMIT 1)
            UNION ALL
            (SELECT e.tenant_id FROM public.search_entries e JOIN public.tenants t ON t.id = e.tenant_id AND t.status = 'active'
                WHERE e.indexed < e.wanted AND e.next_try_at <= now() ORDER BY e.tenant_id LIMIT 1)
            LIMIT 1
        ), next AS (
            SELECT e.tenant_id, e.document_id FROM public.search_entries e
            WHERE e.tenant_id = (SELECT c.tenant_id FROM chosen c) AND e.indexed < e.wanted AND e.next_try_at <= now()
            ORDER BY e.next_try_at LIMIT most FOR UPDATE SKIP LOCKED
        )
        UPDATE public.search_entries e SET attempts = e.attempts + 1, next_try_at = now() + lease
        FROM next WHERE e.tenant_id = next.tenant_id AND e.document_id = next.document_id
        RETURNING e.tenant_id, e.document_id
    $$;

-- Reserves the next tenant whose index must be compared with the database, because it is time
-- or because the program gives the fields of the index another meaning now.
CREATE FUNCTION claim_search_check(current_format integer, lease interval) RETURNS uuid
    LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
        INSERT INTO public.search_checks AS c (tenant_id, format, due_at)
        SELECT t.id, 0, now() + lease FROM public.tenants t LEFT JOIN public.search_checks s ON s.tenant_id = t.id
        WHERE t.status = 'active' AND (s.tenant_id IS NULL OR s.due_at <= now() OR s.format < current_format)
        ORDER BY s.due_at NULLS FIRST LIMIT 1
        ON CONFLICT (tenant_id) DO UPDATE SET due_at = excluded.due_at WHERE c.due_at <= now() OR c.format < current_format
        RETURNING c.tenant_id
    $$;
REVOKE EXECUTE ON FUNCTION claim_search_entries(uuid, integer, interval), claim_search_check(integer, interval) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION claim_search_entries(uuid, integer, interval), claim_search_check(integer, interval) TO dms_worker;

-- +goose Down
DROP FUNCTION claim_search_entries(uuid, integer, interval), claim_search_check(integer, interval);
REVOKE SELECT (display_name) ON users FROM dms_worker;
REVOKE ALL ON tag_names, document_template_versions FROM dms_worker;
DROP POLICY worker_isolation ON document_template_versions;
DROP POLICY worker_isolation ON tag_names;
DROP TRIGGER search_entry ON documents;
DROP TRIGGER search_entry ON document_tags;
DROP TRIGGER search_entry ON workflow_instances;
DROP TRIGGER search_entry ON tag_names;
DROP TRIGGER search_entry ON users;
DROP TRIGGER search_entry ON departments;
DROP TRIGGER search_entry ON document_templates;
DROP FUNCTION search_entry_wanted();
DROP TABLE search_checks, search_entries;
