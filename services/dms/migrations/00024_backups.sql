-- What the backups need in the database (ADR-038).

-- +goose Up
-- Every complete backup. The program that makes them writes this; operators see it.
CREATE TABLE backups (
    id        text PRIMARY KEY CHECK (id ~ '^[0-9]{8}T[0-9]{6}Z$'), -- of the set, which is when it began
    begun_at  timestamptz NOT NULL,
    ended_at  timestamptz NOT NULL,
    files     bigint NOT NULL,
    bytes     bigint NOT NULL, -- of the files, as people have uploaded them
    new_bytes bigint NOT NULL, -- of the files that no earlier backup had, as they are stored
    CHECK (ended_at >= begun_at)
);
-- When the list of destroyed documents was stored last outside of this server.
CREATE TABLE destruction_notes (
    only_one boolean PRIMARY KEY DEFAULT true CHECK (only_one),
    noted_at timestamptz NOT NULL
);
ALTER TABLE backups ENABLE ROW LEVEL SECURITY;
ALTER TABLE destruction_notes ENABLE ROW LEVEL SECURITY;
CREATE POLICY platform_reads ON backups FOR SELECT TO dms_platform USING (true);
CREATE POLICY platform_reads ON destruction_notes FOR SELECT TO dms_platform USING (true);
GRANT SELECT ON backups, destruction_notes TO dms_platform;
-- This role can read everything and is not subject to Row Level Security; it can write nothing else.
GRANT INSERT ON backups TO dms_backup;
GRANT INSERT, UPDATE ON destruction_notes TO dms_backup;

-- A backup that is older than a destruction still has the document. After it was restored, the
-- document is destroyed again, now without the question whether it may be. Only the owner of the
-- schema can set this.
ALTER TABLE destruction_items ADD repeated boolean NOT NULL DEFAULT false;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION destroy_document(which_request uuid, which uuid) RETURNS text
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
        IF EXISTS (SELECT FROM public.destruction_items i WHERE i.tenant_id = tenant AND i.request_id = which_request AND i.document_id = which AND i.repeated)
            AND EXISTS (SELECT FROM public.documents d WHERE d.tenant_id = tenant AND d.id = which) THEN
            why := ''; -- it was allowed when it happened the first time
        ELSE
            why := public.destruction_problem(which);
        END IF;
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

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION destroy_document(which_request uuid, which uuid) RETURNS text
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
ALTER TABLE destruction_items DROP repeated;
DROP TABLE destruction_notes, backups;
