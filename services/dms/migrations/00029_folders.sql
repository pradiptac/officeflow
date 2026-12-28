-- Folders sort documents. They never decide who sees one (ADR-055).

-- +goose Up
CREATE TABLE folders (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants (id),
    department_id uuid, -- either a department has it
    owner_id      uuid, -- or a person, for own documents without a department
    place         uuid NOT NULL GENERATED ALWAYS AS (coalesce(department_id, owner_id)) STORED,
    parent_id     uuid, -- empty: at the top
    name          text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, id),
    UNIQUE (tenant_id, place, id),
    CHECK ((department_id IS NULL) <> (owner_id IS NULL)),
    CHECK (parent_id <> id),
    CONSTRAINT folders_department FOREIGN KEY (tenant_id, department_id) REFERENCES departments (tenant_id, id),
    FOREIGN KEY (tenant_id, owner_id) REFERENCES users (tenant_id, id),
    CONSTRAINT folders_parent FOREIGN KEY (tenant_id, place, parent_id) REFERENCES folders (tenant_id, place, id) -- so it is of the same department or person
);
CREATE UNIQUE INDEX folders_name ON folders (tenant_id, place, parent_id, lower(name)) NULLS NOT DISTINCT;

ALTER TABLE folders ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON folders TO dms_app USING (tenant_id = current_tenant_id());
GRANT SELECT, INSERT, DELETE, UPDATE (name, parent_id, updated_at) ON folders TO dms_app;

ALTER TABLE documents ADD folder_id uuid, ADD CONSTRAINT documents_folder FOREIGN KEY (tenant_id, folder_id) REFERENCES folders (tenant_id, id);
CREATE INDEX documents_by_folder ON documents (tenant_id, folder_id, id) WHERE folder_id IS NOT NULL;
GRANT UPDATE (folder_id) ON documents TO dms_app;
-- Without a foreign key: if the folder is gone when the file is stored, the document has none.
ALTER TABLE document_requests ADD folder_id uuid;

-- A document is only in a folder of its department, or of its owner if it has no department. When
-- it goes somewhere else it leaves the folder, also if a program does that which knows no folders (ADR-047).
-- +goose StatementBegin
CREATE FUNCTION document_leaves_folder() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
    BEGIN
        -- The lock keeps the folder from being deleted at the same moment.
        PERFORM FROM public.folders f WHERE f.tenant_id = NEW.tenant_id AND f.id = NEW.folder_id
            AND (f.department_id = NEW.department_id OR f.owner_id = NEW.owner_id AND NEW.department_id IS NULL) FOR KEY SHARE;
        IF NOT FOUND THEN
            NEW.folder_id := NULL;
        END IF;
        RETURN NEW;
    END
    $$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION document_leaves_folder() FROM PUBLIC;
CREATE TRIGGER leaves_folder BEFORE INSERT OR UPDATE OF folder_id, department_id, owner_id ON documents
    FOR EACH ROW WHEN (NEW.folder_id IS NOT NULL) EXECUTE FUNCTION document_leaves_folder();

-- After going back to an earlier version, that one writes entries of the index without the folder. It now lowers
-- the format to its own, so the next update writes all entries again.
CREATE OR REPLACE FUNCTION claim_search_check(current_format integer, lease interval) RETURNS uuid
    LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
        INSERT INTO public.search_checks AS c (tenant_id, format, due_at)
        SELECT t.id, 0, now() + lease FROM public.tenants t LEFT JOIN public.search_checks s ON s.tenant_id = t.id
        WHERE t.status = 'active' AND (s.tenant_id IS NULL OR s.due_at <= now() OR s.format <> current_format)
        ORDER BY s.due_at NULLS FIRST LIMIT 1
        ON CONFLICT (tenant_id) DO UPDATE SET due_at = excluded.due_at, format = least(c.format, current_format) WHERE c.due_at <= now() OR c.format <> current_format
        RETURNING c.tenant_id
    $$;

-- +goose Down
CREATE OR REPLACE FUNCTION claim_search_check(current_format integer, lease interval) RETURNS uuid
    LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
        INSERT INTO public.search_checks AS c (tenant_id, format, due_at)
        SELECT t.id, 0, now() + lease FROM public.tenants t LEFT JOIN public.search_checks s ON s.tenant_id = t.id
        WHERE t.status = 'active' AND (s.tenant_id IS NULL OR s.due_at <= now() OR s.format < current_format)
        ORDER BY s.due_at NULLS FIRST LIMIT 1
        ON CONFLICT (tenant_id) DO UPDATE SET due_at = excluded.due_at WHERE c.due_at <= now() OR c.format < current_format
        RETURNING c.tenant_id
    $$;
DROP TRIGGER leaves_folder ON documents;
DROP FUNCTION document_leaves_folder();
ALTER TABLE document_requests DROP folder_id;
ALTER TABLE documents DROP folder_id;
DROP TABLE folders;
