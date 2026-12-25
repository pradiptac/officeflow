-- +goose Up

-- Shares and links can allow looking without getting the file (ADR-030). What existed before
-- stays as it was.
ALTER TABLE document_shares ADD can_download boolean NOT NULL DEFAULT true;
ALTER TABLE document_shares ADD CONSTRAINT document_shares_levels CHECK (can_download OR NOT can_edit);
GRANT UPDATE (can_download) ON document_shares TO dms_app;
ALTER TABLE external_links ADD can_download boolean NOT NULL DEFAULT true;

-- Pictures of the pages of a file. The worker draws them when somebody asks, and removes them
-- when nobody has looked for some days; internal/pages says where they are.
--   waiting   not all pages are drawn; those up to ready can be shown
--   ready     all are there, or as many as we draw, see incomplete
--   failed    given up, see problem; those up to ready can be shown
--   removing  the pictures are being removed, then this row too
CREATE TABLE file_pages (
    tenant_id    uuid NOT NULL,
    file_id      uuid NOT NULL,
    state        text NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'ready', 'failed', 'removing')),
    pages        integer CHECK (pages > 0), -- in the file; empty until it was opened
    ready        integer NOT NULL DEFAULT 0 CHECK (ready >= 0), -- drawn, from the first page on
    incomplete   boolean NOT NULL DEFAULT false,
    problem      text NOT NULL DEFAULT '',
    requested_at timestamptz NOT NULL DEFAULT now(),
    used_at      timestamptz NOT NULL DEFAULT now(),
    finished_at  timestamptz,
    -- Work of the worker: who works on it until when, and when to try again.
    lease        uuid,
    lease_until  timestamptz,
    attempts     integer NOT NULL DEFAULT 0,
    next_try_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, file_id),
    FOREIGN KEY (tenant_id, file_id) REFERENCES files (tenant_id, id),
    CHECK (state <> 'failed' OR problem <> ''),
    CHECK (state <> 'ready' OR ready > 0),
    CHECK (ready = 0 OR ready <= pages)
);
CREATE INDEX file_pages_waiting ON file_pages (tenant_id, requested_at) WHERE state = 'waiting';
CREATE INDEX file_pages_unused ON file_pages (tenant_id, used_at);

-- Who looked at the pages of a file when it was last written into the audit log. So reading
-- a hundred pages is one entry there and not a hundred.
CREATE TABLE file_page_views (
    tenant_id uuid NOT NULL,
    viewer    uuid NOT NULL, -- a user, or a visit of an external link
    file_id   uuid NOT NULL,
    noted_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, viewer, file_id),
    FOREIGN KEY (tenant_id, file_id) REFERENCES files (tenant_id, id)
);
CREATE INDEX file_page_views_old ON file_page_views (tenant_id, noted_at);

ALTER TABLE file_pages ENABLE ROW LEVEL SECURITY;
ALTER TABLE file_page_views ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON file_pages TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON file_page_views TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
GRANT SELECT, INSERT (tenant_id, file_id), UPDATE (state, ready, problem, requested_at, used_at, attempts, next_try_at) ON file_pages TO dms_app;
GRANT SELECT, DELETE, UPDATE (state, pages, ready, incomplete, problem, finished_at, lease, lease_until, attempts, next_try_at) ON file_pages TO dms_worker;
GRANT SELECT, INSERT, UPDATE (noted_at) ON file_page_views TO dms_app;
GRANT SELECT, DELETE ON file_page_views TO dms_worker;

-- Reserves the next file to draw. The tenants take turns; who has waited longest comes first.
CREATE FUNCTION claim_file_pages(after_tenant uuid, new_lease uuid, duration interval) RETURNS TABLE (tenant uuid, file uuid)
    LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
        WITH due AS (
            SELECT t.id FROM public.tenants t WHERE t.status = 'active' AND EXISTS (SELECT FROM public.file_pages x
                WHERE x.tenant_id = t.id AND x.state = 'waiting' AND x.next_try_at <= now() AND (x.lease IS NULL OR x.lease_until <= now()))
        ), next AS (
            SELECT x.tenant_id, x.file_id FROM public.file_pages x
            WHERE x.tenant_id = (SELECT d.id FROM due d ORDER BY d.id <= after_tenant, d.id LIMIT 1)
                AND x.state = 'waiting' AND x.next_try_at <= now() AND (x.lease IS NULL OR x.lease_until <= now())
            ORDER BY x.requested_at, x.file_id LIMIT 1 FOR UPDATE SKIP LOCKED
        )
        UPDATE public.file_pages x SET lease = new_lease, lease_until = now() + duration, attempts = x.attempts + 1
        FROM next WHERE x.tenant_id = next.tenant_id AND x.file_id = next.file_id
        RETURNING x.tenant_id, x.file_id
    $$;
REVOKE EXECUTE ON FUNCTION claim_file_pages(uuid, uuid, interval) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION claim_file_pages(uuid, uuid, interval) TO dms_worker;

-- +goose Down
DROP FUNCTION claim_file_pages(uuid, uuid, interval);
DROP TABLE file_page_views, file_pages;
ALTER TABLE external_links DROP can_download;
ALTER TABLE document_shares DROP can_download;
