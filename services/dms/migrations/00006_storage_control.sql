-- +goose Up

-- Limits of a tenant, set by operators with tenantctl, and the plan for its daily check.
ALTER TABLE file_platforms
    ADD quota         bigint NOT NULL DEFAULT 10737418240 CHECK (quota >= 0),       -- 10 GB
    ADD max_file_size bigint NOT NULL DEFAULT 1073741824 CHECK (max_file_size > 0), -- 1 GB
    ADD check_due_at      timestamptz NOT NULL DEFAULT now(),
    ADD check_lease       uuid, -- the worker that checks right now, until when
    ADD check_lease_until timestamptz;
GRANT UPDATE (check_due_at, check_lease, check_lease_until) ON file_platforms TO dms_worker;

-- What a tenant has stored. A trigger counts in the same transaction, so that no program
-- can forget it and nobody has to add up all files for every upload.
CREATE TABLE storage_usage (
    tenant_id uuid PRIMARY KEY REFERENCES tenants (id),
    files     bigint NOT NULL CHECK (files >= 0),
    bytes     bigint NOT NULL CHECK (bytes >= 0)
);

-- When the content of a file last had the right checksum. "-infinity" means: read it next.
CREATE TABLE file_verifications (
    file_id     uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL,
    verified_at timestamptz NOT NULL,
    FOREIGN KEY (tenant_id, file_id) REFERENCES files (tenant_id, id) ON DELETE CASCADE
);
CREATE INDEX file_verifications_oldest ON file_verifications (tenant_id, verified_at);

INSERT INTO storage_usage SELECT tenant_id, count(*), sum(size) FROM files GROUP BY tenant_id;
INSERT INTO file_verifications SELECT id, tenant_id, stored_at FROM files;

-- +goose StatementBegin
CREATE FUNCTION count_file() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
    BEGIN
        IF TG_OP = 'INSERT' THEN
            INSERT INTO public.storage_usage AS s VALUES (NEW.tenant_id, 1, NEW.size)
                ON CONFLICT (tenant_id) DO UPDATE SET files = s.files + 1, bytes = s.bytes + excluded.bytes;
            INSERT INTO public.file_verifications VALUES (NEW.id, NEW.tenant_id, NEW.stored_at);
        ELSE
            UPDATE public.storage_usage SET files = files - 1, bytes = bytes - OLD.size WHERE tenant_id = OLD.tenant_id;
        END IF;
        RETURN NULL;
    END
    $$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION count_file() FROM PUBLIC;
CREATE TRIGGER count_file AFTER INSERT OR DELETE ON files FOR EACH ROW EXECUTE FUNCTION count_file();

-- Uploads that take space although they are no files yet.
CREATE INDEX uploads_held ON uploads (tenant_id) INCLUDE (size, state)
    WHERE state IN ('waiting', 'checking') OR (state = 'infected' AND staging_key IS NOT NULL);
CREATE INDEX storage_attempts_folder ON storage_attempts (tenant_id, folder);

-- Every comparison of the DMS with OpenCloud (ADR-011, ADR-017).
CREATE TABLE storage_checks (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants (id),
    started_at  timestamptz NOT NULL,
    finished_at timestamptz NOT NULL DEFAULT now(),
    compared    bigint NOT NULL, -- files that are where they should be
    read_back   bigint NOT NULL, -- files that were read completely and had the right checksum
    error       text NOT NULL    -- why it is not complete; empty if it is
);
CREATE INDEX storage_checks_latest ON storage_checks (tenant_id, finished_at);

-- Differences. They are only reported, never repaired by a program.
--   missing  the DMS knows the file, OpenCloud says it does not exist
--   changed  the content has another size or checksum
--   unknown  OpenCloud has a file that the DMS does not know
CREATE TABLE storage_findings (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants (id),
    kind        text NOT NULL CHECK (kind IN ('missing', 'changed', 'unknown')),
    external_id text NOT NULL,
    path        text NOT NULL, -- folder and name in OpenCloud
    file_id     uuid,
    check_id    uuid NOT NULL, -- the last check that saw it
    found_at    timestamptz NOT NULL DEFAULT now(),
    resolved_at timestamptz,
    FOREIGN KEY (tenant_id, file_id) REFERENCES files (tenant_id, id),
    CHECK ((kind = 'unknown') = (file_id IS NULL))
);
CREATE UNIQUE INDEX storage_findings_open ON storage_findings (tenant_id, kind, external_id) WHERE resolved_at IS NULL;

ALTER TABLE storage_usage ENABLE ROW LEVEL SECURITY;
ALTER TABLE file_verifications ENABLE ROW LEVEL SECURITY;
ALTER TABLE storage_checks ENABLE ROW LEVEL SECURITY;
ALTER TABLE storage_findings ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON storage_usage TO dms_app USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON file_verifications TO dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON storage_checks TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON storage_findings TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
GRANT SELECT ON storage_usage, storage_checks, storage_findings TO dms_app;
GRANT SELECT, UPDATE (verified_at) ON file_verifications TO dms_worker;
GRANT INSERT ON storage_checks TO dms_worker;
GRANT SELECT, INSERT, UPDATE (check_id, resolved_at) ON storage_findings TO dms_worker;

-- Tells the worker, across tenants, whose check is due. It gives IDs, no data.
CREATE FUNCTION tenants_due_for_check() RETURNS SETOF uuid
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$ SELECT p.tenant_id FROM public.file_platforms p
        WHERE p.check_due_at <= now() AND (p.check_lease_until IS NULL OR p.check_lease_until <= now()) ORDER BY p.check_due_at $$;
REVOKE EXECUTE ON FUNCTION tenants_due_for_check() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION tenants_due_for_check() TO dms_worker;

-- +goose Down
DROP FUNCTION tenants_due_for_check();
DROP TABLE storage_findings, storage_checks;
DROP INDEX uploads_held, storage_attempts_folder;
DROP TRIGGER count_file ON files;
DROP FUNCTION count_file();
DROP TABLE file_verifications, storage_usage;
REVOKE UPDATE (check_due_at, check_lease, check_lease_until) ON file_platforms FROM dms_worker;
ALTER TABLE file_platforms DROP quota, DROP max_file_size, DROP check_due_at, DROP check_lease, DROP check_lease_until;
