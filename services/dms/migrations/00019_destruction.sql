-- +goose Up

-- Destroying documents for good (ADR-033). One person asks for it, another one approves, and
-- after some days the worker does it. The rows stay: they are the certificate.
CREATE TABLE destruction_requests (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants (id),
    reason       text NOT NULL CHECK (char_length(reason) BETWEEN 1 AND 2000),
    requested_by uuid NOT NULL,
    requested_at timestamptz NOT NULL DEFAULT now(),
    state        text NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'approved', 'rejected', 'cancelled')),
    approved_by  uuid,
    approved_at  timestamptz,
    due_at       timestamptz, -- nothing is destroyed before
    ended_by     uuid, -- who rejected or cancelled it
    ended_at     timestamptz,
    end_reason   text NOT NULL DEFAULT '' CHECK (char_length(end_reason) <= 2000),
    UNIQUE (tenant_id, id),
    FOREIGN KEY (tenant_id, requested_by) REFERENCES users (tenant_id, id),
    FOREIGN KEY (tenant_id, approved_by) REFERENCES users (tenant_id, id),
    FOREIGN KEY (tenant_id, ended_by) REFERENCES users (tenant_id, id),
    CONSTRAINT destruction_requests_two_people CHECK (approved_by <> requested_by),
    CHECK ((approved_by IS NULL) = (approved_at IS NULL) AND (approved_by IS NULL) = (due_at IS NULL)),
    CHECK (state <> 'approved' OR approved_by IS NOT NULL),
    CHECK ((state IN ('rejected', 'cancelled')) = (ended_by IS NOT NULL) AND (ended_by IS NULL) = (ended_at IS NULL))
);

-- One document of a request. There is no reference to it, because it will be gone.
--   waiting     for the approval, or for the day
--   destroying  the document is gone from the DMS, its files are not yet
--   destroyed   nothing is left of it but this row and the audit log
--   kept        it was not destroyed, see problem
CREATE TABLE destruction_items (
    tenant_id     uuid NOT NULL,
    request_id    uuid NOT NULL,
    document_id   uuid NOT NULL,
    number        text NOT NULL,
    title         text NOT NULL,
    added_at      timestamptz NOT NULL,
    state         text NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'destroying', 'destroyed', 'kept')),
    problem       text NOT NULL DEFAULT '',
    -- Written when the document is destroyed.
    rule          text, -- how long it had to be kept; empty: it had no rule and was in the trash
    kept_until    date,
    versions      jsonb NOT NULL DEFAULT '[]', -- number, size and SHA-256 of each
    begun_at      timestamptz,
    ended_at      timestamptz,
    backups_until date, -- the last day on which a backup can still have it; empty: not known
    PRIMARY KEY (tenant_id, request_id, document_id),
    FOREIGN KEY (tenant_id, request_id) REFERENCES destruction_requests (tenant_id, id),
    CHECK ((state = 'kept') = (problem <> '')),
    CHECK ((state IN ('kept', 'destroyed')) = (ended_at IS NOT NULL)),
    CHECK ((state IN ('destroying', 'destroyed')) = (begun_at IS NOT NULL))
);
CREATE UNIQUE INDEX destruction_items_once ON destruction_items (tenant_id, document_id) WHERE state = 'waiting';
CREATE INDEX destruction_items_working ON destruction_items (tenant_id, request_id) WHERE state IN ('waiting', 'destroying');
-- Numbers of destroyed documents are never given again.
CREATE UNIQUE INDEX destruction_items_number ON destruction_items (tenant_id, number) WHERE state IN ('destroying', 'destroyed');

-- Files whose document is gone, until they are gone too.
CREATE TABLE file_destructions (
    tenant_id   uuid NOT NULL,
    file_id     uuid NOT NULL,
    request_id  uuid NOT NULL,
    document_id uuid NOT NULL,
    asked_at    timestamptz, -- when OpenCloud was asked to destroy it; what came of it may be unknown
    attempts    integer NOT NULL DEFAULT 0,
    next_try_at timestamptz NOT NULL DEFAULT now(), -- infinity: an operator has to look at it
    problem     text NOT NULL DEFAULT '',
    PRIMARY KEY (tenant_id, file_id),
    FOREIGN KEY (tenant_id, file_id) REFERENCES files (tenant_id, id),
    FOREIGN KEY (tenant_id, request_id, document_id) REFERENCES destruction_items (tenant_id, request_id, document_id)
);
CREATE INDEX file_destructions_by_document ON file_destructions (tenant_id, request_id, document_id);

CREATE INDEX storage_attempts_by_upload ON storage_attempts (tenant_id, upload_id);

ALTER TABLE destruction_requests ENABLE ROW LEVEL SECURITY;
ALTER TABLE destruction_items ENABLE ROW LEVEL SECURITY;
ALTER TABLE file_destructions ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON destruction_requests TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON destruction_items TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON file_destructions TO dms_worker USING (tenant_id = current_tenant_id());
GRANT SELECT, INSERT (id, tenant_id, reason, requested_by), UPDATE (state, approved_by, approved_at, due_at, ended_by, ended_at, end_reason) ON destruction_requests TO dms_app;
GRANT SELECT, INSERT (tenant_id, request_id, document_id, number, title, added_at), UPDATE (state, problem, ended_at) ON destruction_items TO dms_app;
GRANT SELECT ON destruction_requests, destruction_items TO dms_worker;
GRANT SELECT, UPDATE (asked_at, attempts, next_try_at, problem) ON file_destructions TO dms_worker;

-- Why a document must not be destroyed now, or nothing if it may. It may if its period is over,
-- or if it has no rule and was in the trash for 30 days. The API shows this; what counts is
-- that destroy_document asks again.
CREATE FUNCTION destruction_problem(document uuid) RETURNS text
    LANGUAGE sql STABLE COST 1000
    AS $$
        SELECT CASE
            WHEN EXISTS (SELECT FROM public.legal_hold_documents h JOIN public.legal_holds l ON l.tenant_id = h.tenant_id AND l.id = h.hold_id
                WHERE h.tenant_id = d.tenant_id AND h.document_id = d.id AND h.removed_at IS NULL AND l.released_at IS NULL) THEN 'LEGAL_HOLD'
            WHEN EXISTS (SELECT FROM public.workflow_instances i WHERE i.tenant_id = d.tenant_id AND i.document_id = d.id AND i.ended_at IS NULL) THEN 'IN_WORKFLOW'
            WHEN EXISTS (SELECT FROM public.document_requests q JOIN public.uploads u ON u.tenant_id = q.tenant_id AND u.id = q.upload_id
                WHERE q.tenant_id = d.tenant_id AND q.document_id = d.id AND u.state IN ('waiting', 'checking')) THEN 'VERSION_PENDING'
            WHEN y.id IS NULL AND d.deleted_at IS NULL THEN 'NOT_IN_TRASH'
            WHEN y.id IS NULL AND d.deleted_at > now() - interval '30 days' THEN 'NOT_LONG_IN_TRASH'
            WHEN y.id IS NOT NULL AND coalesce(public.retention_end(
                    public.retention_start(y.starts, d.created_at, d.archived_at, coalesce(z.time_zone, 'UTC'), CASE WHEN d.template_id = y.template_id THEN d.fields->>y.field END),
                    y.counts_from, coalesce(z.financial_year_start, 4), y.amount, y.unit) >= (now() AT TIME ZONE coalesce(z.time_zone, 'UTC'))::date, true) THEN 'PERIOD_RUNNING'
            ELSE '' END
        FROM public.documents d
        LEFT JOIN public.document_retention r ON r.tenant_id = d.tenant_id AND r.document_id = d.id
        LEFT JOIN public.retention_policies y ON y.tenant_id = r.tenant_id AND y.id = r.policy_id
        LEFT JOIN public.document_settings z ON z.tenant_id = d.tenant_id
        WHERE d.tenant_id = public.current_tenant_id() AND d.id = document
    $$;

-- The only way in which a document can disappear. No role may delete one. This removes it with
-- everything that belongs to it, and hands its files over to the worker. It returns nothing if the
-- request is not ready, an empty text if it is done, or the reason why the document stays.
-- +goose StatementBegin
CREATE FUNCTION destroy_document(which_request uuid, which uuid) RETURNS text
    LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
    DECLARE
        tenant uuid := public.current_tenant_id();
        why text;
        content uuid[];
    BEGIN
        -- Whoever stops the request waits for this, or was faster.
        PERFORM FROM public.destruction_requests q WHERE q.tenant_id = tenant AND q.id = which_request AND q.state = 'approved'
            AND q.approved_by <> q.requested_by AND q.due_at <= now() FOR SHARE;
        IF NOT FOUND THEN
            RETURN NULL;
        END IF;
        PERFORM FROM public.destruction_items i WHERE i.tenant_id = tenant AND i.request_id = which_request AND i.document_id = which AND i.state = 'waiting' FOR UPDATE;
        IF NOT FOUND THEN
            RETURN NULL;
        END IF;
        -- Whoever puts the document under a legal hold at this moment also locks it.
        PERFORM FROM public.documents d WHERE d.tenant_id = tenant AND d.id = which FOR UPDATE;
        why := public.destruction_problem(which);
        IF why IS NULL THEN
            RAISE EXCEPTION 'the document does not exist';
        ELSIF why <> '' THEN
            UPDATE public.destruction_items i SET state = 'kept', problem = why, ended_at = now() WHERE i.tenant_id = tenant AND i.request_id = which_request AND i.document_id = which;
            RETURN why;
        END IF;
        SELECT array_agg(v.file_id) INTO content FROM public.document_versions v WHERE v.tenant_id = tenant AND v.document_id = which;
        UPDATE public.destruction_items i SET state = 'destroying', begun_at = now(), number = d.number, title = d.title, rule = y.name,
                kept_until = public.retention_end(public.retention_start(y.starts, d.created_at, d.archived_at, coalesce(z.time_zone, 'UTC'), CASE WHEN d.template_id = y.template_id THEN d.fields->>y.field END),
                    y.counts_from, coalesce(z.financial_year_start, 4), y.amount, y.unit),
                versions = (SELECT jsonb_agg(jsonb_build_object('number', v.number, 'size', f.size, 'sha256', encode(f.sha256, 'hex')) ORDER BY v.number)
                    FROM public.document_versions v JOIN public.files f ON f.tenant_id = v.tenant_id AND f.id = v.file_id WHERE v.tenant_id = tenant AND v.document_id = which)
            FROM public.documents d LEFT JOIN public.document_retention r ON r.tenant_id = d.tenant_id AND r.document_id = d.id
            LEFT JOIN public.retention_policies y ON y.tenant_id = r.tenant_id AND y.id = r.policy_id LEFT JOIN public.document_settings z ON z.tenant_id = d.tenant_id
            WHERE i.tenant_id = tenant AND i.request_id = which_request AND i.document_id = which AND d.tenant_id = tenant AND d.id = which;
        INSERT INTO public.file_destructions (tenant_id, file_id, request_id, document_id) SELECT tenant, c, which_request, which FROM unnest(content) c;

        DELETE FROM public.notification_emails e USING public.notifications n WHERE e.tenant_id = tenant AND n.tenant_id = tenant AND n.document_id = which AND e.notification_id = n.id;
        DELETE FROM public.notifications n WHERE n.tenant_id = tenant AND n.document_id = which;
        DELETE FROM public.document_comments c WHERE c.tenant_id = tenant AND c.document_id = which;
        DELETE FROM public.external_link_codes c USING public.external_links l WHERE c.tenant_id = tenant AND l.tenant_id = tenant AND l.document_id = which AND c.link_id = l.id;
        DELETE FROM public.external_link_visits v USING public.external_links l WHERE v.tenant_id = tenant AND l.tenant_id = tenant AND l.document_id = which AND v.link_id = l.id;
        DELETE FROM public.external_links l WHERE l.tenant_id = tenant AND l.document_id = which;
        DELETE FROM public.document_shares s WHERE s.tenant_id = tenant AND s.document_id = which;
        DELETE FROM public.workflow_timers x USING public.workflow_instances i WHERE x.tenant_id = tenant AND i.tenant_id = tenant AND i.document_id = which AND x.instance_id = i.id;
        DELETE FROM public.workflow_events x USING public.workflow_instances i WHERE x.tenant_id = tenant AND i.tenant_id = tenant AND i.document_id = which AND x.instance_id = i.id;
        DELETE FROM public.workflow_tasks x USING public.workflow_instances i WHERE x.tenant_id = tenant AND i.tenant_id = tenant AND i.document_id = which AND x.instance_id = i.id;
        DELETE FROM public.workflow_steps x USING public.workflow_instances i WHERE x.tenant_id = tenant AND i.tenant_id = tenant AND i.document_id = which AND x.instance_id = i.id;
        DELETE FROM public.workflow_instances i WHERE i.tenant_id = tenant AND i.document_id = which;
        DELETE FROM public.document_requests q WHERE q.tenant_id = tenant AND q.document_id = which;
        DELETE FROM public.legal_hold_documents h WHERE h.tenant_id = tenant AND h.document_id = which;
        DELETE FROM public.document_retention r WHERE r.tenant_id = tenant AND r.document_id = which;
        DELETE FROM public.document_tags x WHERE x.tenant_id = tenant AND x.document_id = which;
        DELETE FROM public.search_entries e WHERE e.tenant_id = tenant AND e.document_id = which; -- after the tags, which have a trigger
        DELETE FROM public.document_versions v WHERE v.tenant_id = tenant AND v.document_id = which;
        DELETE FROM public.documents d WHERE d.tenant_id = tenant AND d.id = which;
        DELETE FROM public.file_texts x WHERE x.tenant_id = tenant AND x.file_id = ANY (content);
        DELETE FROM public.file_page_views x WHERE x.tenant_id = tenant AND x.file_id = ANY (content);
        -- A worker that draws one at this moment notices it when it wants to extend its time.
        UPDATE public.file_pages p SET state = 'removing', lease = NULL, lease_until = NULL WHERE p.tenant_id = tenant AND p.file_id = ANY (content);
        RETURN '';
    END
    $$;
-- +goose StatementEnd

-- The content of a file is gone, so the DMS can forget it. This works only for files that
-- destroy_document has handed over.
-- +goose StatementBegin
CREATE FUNCTION forget_file(which uuid) RETURNS boolean
    LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
    DECLARE
        tenant uuid := public.current_tenant_id();
        origin uuid;
    BEGIN
        PERFORM FROM public.file_destructions x WHERE x.tenant_id = tenant AND x.file_id = which FOR UPDATE;
        IF NOT FOUND THEN
            RETURN false; -- another worker was faster
        END IF;
        SELECT u.id INTO origin FROM public.uploads u WHERE u.tenant_id = tenant AND u.file_id = which FOR UPDATE;
        IF EXISTS (SELECT FROM public.storage_attempts a WHERE a.tenant_id = tenant AND a.upload_id = origin AND a.outcome IN ('open', 'removing'))
            OR EXISTS (SELECT FROM public.uploads u WHERE u.tenant_id = tenant AND u.id = origin AND u.staging_key IS NOT NULL)
            OR EXISTS (SELECT FROM public.file_pages p WHERE p.tenant_id = tenant AND p.file_id = which) THEN
            RAISE EXCEPTION 'something of this file is left';
        END IF;
        DELETE FROM public.storage_findings f WHERE f.tenant_id = tenant AND f.file_id = which;
        DELETE FROM public.storage_attempts a WHERE a.tenant_id = tenant AND a.upload_id = origin;
        DELETE FROM public.uploads u WHERE u.tenant_id = tenant AND u.id = origin;
        DELETE FROM public.file_destructions x WHERE x.tenant_id = tenant AND x.file_id = which;
        DELETE FROM public.files f WHERE f.tenant_id = tenant AND f.id = which; -- its trigger gives the space back
        RETURN true;
    END
    $$;
-- +goose StatementEnd

-- Completes the certificate when all files of a document are gone.
CREATE FUNCTION finish_destruction(which_request uuid, which uuid, backup_days integer) RETURNS boolean
    LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
        WITH done AS (
            UPDATE public.destruction_items i SET state = 'destroyed', ended_at = now(), backups_until = (now() AT TIME ZONE 'UTC')::date + backup_days
            WHERE i.tenant_id = public.current_tenant_id() AND i.request_id = which_request AND i.document_id = which AND i.state = 'destroying'
                AND NOT EXISTS (SELECT FROM public.file_destructions f WHERE f.tenant_id = i.tenant_id AND f.request_id = i.request_id AND f.document_id = i.document_id)
            RETURNING 1)
        SELECT EXISTS (SELECT FROM done)
    $$;

-- Ways in which the worker looks across tenants. They give IDs, no data. While a tenant is
-- suspended, nothing of it is destroyed.
CREATE FUNCTION destructions_due(most integer) RETURNS TABLE (tenant uuid, request uuid, document uuid, begun boolean)
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
        SELECT i.tenant_id, i.request_id, i.document_id, i.state = 'destroying' FROM public.destruction_items i
        JOIN public.tenants t ON t.id = i.tenant_id AND t.status = 'active'
        JOIN public.destruction_requests q ON q.tenant_id = i.tenant_id AND q.id = i.request_id
        WHERE i.state = 'waiting' AND q.state = 'approved' AND q.due_at <= now()
            -- After three minutes no other worker can still be writing the document into the search index.
            OR i.state = 'destroying' AND i.begun_at < now() - interval '3 minutes' AND NOT EXISTS (SELECT FROM public.file_destructions f WHERE f.tenant_id = i.tenant_id AND f.request_id = i.request_id AND f.document_id = i.document_id)
        ORDER BY q.due_at, i.document_id LIMIT most
    $$;

-- Reserves the next file for some time. The tenants take turns.
CREATE FUNCTION claim_file_destruction(after_tenant uuid, lease interval) RETURNS TABLE (tenant uuid, file uuid, attempt integer)
    LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
        WITH next AS (
            SELECT f.tenant_id, f.file_id FROM public.file_destructions f JOIN public.tenants t ON t.id = f.tenant_id AND t.status = 'active'
            WHERE f.next_try_at <= now() ORDER BY f.tenant_id > after_tenant DESC, f.tenant_id, f.next_try_at LIMIT 1 FOR UPDATE OF f SKIP LOCKED
        )
        UPDATE public.file_destructions f SET attempts = f.attempts + 1, next_try_at = now() + lease
        FROM next WHERE f.tenant_id = next.tenant_id AND f.file_id = next.file_id
        RETURNING f.tenant_id, f.file_id, f.attempts
    $$;
REVOKE EXECUTE ON FUNCTION destroy_document(uuid, uuid), forget_file(uuid), finish_destruction(uuid, uuid, integer), destructions_due(integer), claim_file_destruction(uuid, interval) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION destroy_document(uuid, uuid), forget_file(uuid), finish_destruction(uuid, uuid, integer), destructions_due(integer), claim_file_destruction(uuid, interval) TO dms_worker;

-- For which end of the period people were reminded. If a rule changes, they are reminded again.
ALTER TABLE document_retention ADD reminded_for date;
GRANT UPDATE (reminded_for) ON document_retention TO dms_worker;

-- Messages can now also be about no single document:
--   ending              periods end soon or have ended, for people who look after retention
--   ending_own          the same, for the owner of the documents
--   destruction         somebody asks for approval
--   destruction_answer  what became of a request, for the person who made it
--   destruction_own     documents of the person will be destroyed
ALTER TABLE notifications ADD request_id uuid;
ALTER TABLE notifications ALTER document_id DROP NOT NULL;
ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check
    CHECK (kind IN ('task', 'overdue', 'stuck', 'finished', 'comment', 'ending', 'ending_own', 'destruction', 'destruction_answer', 'destruction_own'));
ALTER TABLE notifications DROP CONSTRAINT notifications_about;
ALTER TABLE notifications ADD CONSTRAINT notifications_about CHECK (
    (document_id IS NOT NULL) = (kind IN ('task', 'overdue', 'stuck', 'finished', 'comment'))
    AND (instance_id IS NOT NULL) = (kind IN ('task', 'overdue', 'stuck', 'finished'))
    AND (comment_id IS NOT NULL) = (kind = 'comment')
    AND (request_id IS NOT NULL) = (kind IN ('destruction', 'destruction_answer', 'destruction_own')));
ALTER TABLE notifications ADD FOREIGN KEY (tenant_id, request_id) REFERENCES destruction_requests (tenant_id, id);

-- +goose Down
DELETE FROM notification_emails e USING notifications n WHERE e.tenant_id = n.tenant_id AND e.notification_id = n.id AND n.document_id IS NULL;
DELETE FROM notifications WHERE document_id IS NULL;
ALTER TABLE notifications DROP CONSTRAINT notifications_about, DROP CONSTRAINT notifications_kind_check, DROP request_id;
ALTER TABLE notifications ALTER document_id SET NOT NULL;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN ('task', 'overdue', 'stuck', 'finished', 'comment'));
ALTER TABLE notifications ADD CONSTRAINT notifications_about CHECK (CASE kind WHEN 'comment' THEN comment_id IS NOT NULL AND instance_id IS NULL ELSE comment_id IS NULL AND instance_id IS NOT NULL END);
REVOKE UPDATE (reminded_for) ON document_retention FROM dms_worker;
ALTER TABLE document_retention DROP reminded_for;
DROP FUNCTION destructions_due(integer), claim_file_destruction(uuid, interval), finish_destruction(uuid, uuid, integer), forget_file(uuid), destroy_document(uuid, uuid), destruction_problem(uuid);
DROP TABLE file_destructions, destruction_items, destruction_requests;
DROP INDEX storage_attempts_by_upload;
