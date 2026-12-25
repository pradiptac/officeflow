-- The role dms_worker is created by deployments/postgres/init.sh.

-- +goose Up

-- A file that was stored, read back and found identical. Nobody can change a row.
CREATE TABLE files (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL,
    platform_id uuid NOT NULL,
    external_id text NOT NULL UNIQUE, -- permanent ID in OpenCloud
    size        bigint NOT NULL CHECK (size >= 0),
    sha256      bytea NOT NULL CHECK (octet_length(sha256) = 32),
    media_type  text NOT NULL, -- found in the content, not told by the browser
    stored_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, id),
    FOREIGN KEY (tenant_id, platform_id) REFERENCES file_platforms (tenant_id, id)
);

-- One upload on its way into storage (ADR-017).
--   waiting   the browser has not delivered the content yet
--   checking  the content is in the staging area; a worker scans and stores it
--   stored    done, file_id is set
--   infected  locked in the staging area, removed after 30 days
--   failed    given up, see reason
--   expired   the content never came
CREATE TABLE uploads (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL,
    user_id         uuid NOT NULL,
    idempotency_key text NOT NULL CHECK (char_length(idempotency_key) BETWEEN 1 AND 100),
    name            text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 255),
    size            bigint NOT NULL CHECK (size >= 0),
    state           text NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'checking', 'stored', 'infected', 'failed', 'expired')),
    reason          text NOT NULL DEFAULT '',
    sha256          bytea CHECK (octet_length(sha256) = 32),
    staging_key     text UNIQUE, -- where the content is in the staging area
    file_id         uuid,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    received_at     timestamptz,
    -- Work of the worker: who works on it until when, and when to try again.
    lease           uuid,
    lease_until     timestamptz,
    attempts        integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz,
    UNIQUE (tenant_id, id),
    UNIQUE (tenant_id, file_id),
    CONSTRAINT uploads_idempotency UNIQUE (tenant_id, user_id, idempotency_key),
    FOREIGN KEY (tenant_id, user_id) REFERENCES users (tenant_id, id),
    FOREIGN KEY (tenant_id, file_id) REFERENCES files (tenant_id, id),
    CHECK ((state = 'stored') = (file_id IS NOT NULL)),
    CHECK (state <> 'checking' OR (sha256 IS NOT NULL AND staging_key IS NOT NULL AND received_at IS NOT NULL AND next_attempt_at IS NOT NULL))
);
CREATE INDEX uploads_work ON uploads (next_attempt_at) WHERE state = 'checking';
CREATE INDEX uploads_waiting ON uploads (tenant_id, created_at) WHERE state = 'waiting';
CREATE INDEX uploads_staged ON uploads (tenant_id) WHERE staging_key IS NOT NULL AND state <> 'checking';

-- Every try to store a file, noted before it starts. So a file that a crash left behind
-- in OpenCloud can be found and removed. A file is either registered (used) or given up
-- (removing), never both: each changes the row only while it is open.
CREATE TABLE storage_attempts (
    id          uuid PRIMARY KEY, -- also the name of the file in OpenCloud, used only once
    tenant_id   uuid NOT NULL,
    upload_id   uuid NOT NULL,
    folder      text NOT NULL,
    outcome     text NOT NULL DEFAULT 'open' CHECK (outcome IN ('open', 'used', 'removing', 'removed')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    tries       integer NOT NULL DEFAULT 0, -- failed tries to remove it
    next_try_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (tenant_id, upload_id) REFERENCES uploads (tenant_id, id)
);
CREATE INDEX storage_attempts_open ON storage_attempts (tenant_id, next_try_at) WHERE outcome IN ('open', 'removing');

ALTER TABLE files ENABLE ROW LEVEL SECURITY;
ALTER TABLE uploads ENABLE ROW LEVEL SECURITY;
ALTER TABLE storage_attempts ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON files TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON uploads TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON storage_attempts TO dms_worker USING (tenant_id = current_tenant_id());

-- The API cannot declare a file stored: it may not set file_id.
GRANT SELECT ON files TO dms_app;
GRANT SELECT, INSERT (id, tenant_id, user_id, idempotency_key, name, size),
    UPDATE (state, sha256, staging_key, received_at, next_attempt_at, updated_at) ON uploads TO dms_app;

GRANT SELECT, INSERT ON files TO dms_worker;
GRANT SELECT, UPDATE ON uploads TO dms_worker;
GRANT SELECT, INSERT, UPDATE ON storage_attempts TO dms_worker;
CREATE POLICY worker_isolation ON tenants TO dms_worker USING (id = current_tenant_id());
CREATE POLICY worker_isolation ON file_platforms TO dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY worker_isolation ON audit_logs TO dms_worker USING (tenant_id = current_tenant_id());
GRANT SELECT ON tenants, file_platforms TO dms_worker;
GRANT INSERT ON audit_logs TO dms_worker;

-- The two ways in which the worker looks across tenants. They give IDs, no data.
CREATE FUNCTION tenants_with_files() RETURNS SETOF uuid
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$ SELECT f.tenant_id FROM public.file_platforms f $$;

-- Reserves the next upload for one worker. The tenant with the least running work comes
-- first and none gets more than per_tenant at a time, so nobody can block the others.
CREATE FUNCTION claim_upload(new_lease uuid, duration interval, per_tenant integer) RETURNS TABLE (tenant uuid, upload uuid)
    LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
        UPDATE public.uploads u SET lease = new_lease, lease_until = now() + duration
        WHERE u.id = (
            SELECT q.id
            FROM public.uploads q CROSS JOIN LATERAL (
                SELECT count(*) AS running FROM public.uploads r
                WHERE r.tenant_id = q.tenant_id AND r.state = 'checking' AND r.lease_until > now()) busy
            WHERE q.state = 'checking' AND q.next_attempt_at <= now() AND (q.lease_until IS NULL OR q.lease_until <= now())
                AND busy.running < per_tenant
            ORDER BY busy.running, q.next_attempt_at
            LIMIT 1
            FOR UPDATE OF q SKIP LOCKED)
        RETURNING u.tenant_id, u.id
    $$;
REVOKE EXECUTE ON FUNCTION tenants_with_files(), claim_upload(uuid, interval, integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION tenants_with_files(), claim_upload(uuid, interval, integer) TO dms_worker;

-- +goose Down
DROP FUNCTION claim_upload(uuid, interval, integer), tenants_with_files();
DROP POLICY worker_isolation ON audit_logs;
DROP POLICY worker_isolation ON file_platforms;
DROP POLICY worker_isolation ON tenants;
REVOKE ALL ON tenants, file_platforms, audit_logs FROM dms_worker;
DROP TABLE storage_attempts, uploads, files;
