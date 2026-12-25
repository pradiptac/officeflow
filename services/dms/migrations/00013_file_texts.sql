-- +goose Up

-- The text in every version of a document, for the search (ADR-027). A file belongs to one
-- version and never changes, so its text does not either.
--   waiting  not read yet, or to be read again; an older text counts until then
--   read     the text is there
--   nothing  a kind of file in which we do not look for text, or an empty one
--   failed   given up, see problem; the text can hold what was found before that
CREATE TABLE file_texts (
    tenant_id   uuid NOT NULL,
    file_id     uuid NOT NULL,
    state       text NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'read', 'nothing', 'failed')),
    text        text NOT NULL DEFAULT '' CHECK (char_length(text) <= 1000000),
    recognized  boolean NOT NULL DEFAULT false, -- from pictures, so it depends on the chosen languages
    incomplete  boolean NOT NULL DEFAULT false, -- too long, or it took too much time
    problem     text NOT NULL DEFAULT '',
    finished_at timestamptz,
    -- Work of the worker: who works on it until when, and when to try again.
    lease       uuid,
    lease_until timestamptz,
    attempts    integer NOT NULL DEFAULT 0,
    next_try_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, file_id),
    FOREIGN KEY (tenant_id, file_id) REFERENCES files (tenant_id, id),
    CHECK (state <> 'failed' OR problem <> ''),
    CHECK (state = 'waiting' OR finished_at IS NOT NULL)
);
CREATE INDEX file_texts_waiting ON file_texts (tenant_id, file_id) WHERE state = 'waiting';

ALTER TABLE file_texts ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON file_texts TO dms_worker USING (tenant_id = current_tenant_id());
GRANT SELECT, UPDATE (state, text, recognized, incomplete, problem, finished_at, lease, lease_until, attempts, next_try_at) ON file_texts TO dms_worker;

INSERT INTO file_texts (tenant_id, file_id) SELECT tenant_id, file_id FROM document_versions;

-- +goose StatementBegin
CREATE FUNCTION file_text_wanted() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
    BEGIN
        INSERT INTO public.file_texts (tenant_id, file_id) VALUES (NEW.tenant_id, NEW.file_id);
        RETURN NULL;
    END
    $$;
-- +goose StatementEnd
CREATE TRIGGER file_text AFTER INSERT ON document_versions FOR EACH ROW EXECUTE FUNCTION file_text_wanted();

-- The search shows the text of the current version only.
-- +goose StatementBegin
CREATE FUNCTION search_text_changed() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
    BEGIN
        INSERT INTO public.search_entries AS e (tenant_id, document_id)
            SELECT d.tenant_id, d.id FROM public.document_versions v
            JOIN public.documents d ON d.tenant_id = v.tenant_id AND d.id = v.document_id AND d.current_version = v.number
            WHERE v.tenant_id = NEW.tenant_id AND v.file_id = NEW.file_id
            ON CONFLICT (tenant_id, document_id) DO UPDATE SET wanted = e.wanted + 1, attempts = 0, next_try_at = now();
        RETURN NULL;
    END
    $$;
-- +goose StatementEnd
CREATE TRIGGER search_entry AFTER UPDATE OF text ON file_texts FOR EACH ROW WHEN (OLD.text IS DISTINCT FROM NEW.text) EXECUTE FUNCTION search_text_changed();

-- In which languages Tesseract reads pictures and scanned pages, by its names for them.
ALTER TABLE document_settings ADD text_languages text[] NOT NULL DEFAULT '{eng}' CHECK (cardinality(text_languages) BETWEEN 1 AND 4);

-- With other languages, everything that came from a picture is read again. The lock makes a
-- worker wait that finishes such a file at this moment; it then sees the new languages.
-- +goose StatementBegin
CREATE FUNCTION text_languages_changed() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
    BEGIN
        PERFORM pg_advisory_xact_lock(hashtextextended('text_languages ' || NEW.tenant_id, 0));
        UPDATE public.file_texts SET state = 'waiting', attempts = 0, next_try_at = now() WHERE tenant_id = NEW.tenant_id AND recognized AND state <> 'waiting';
        RETURN NULL;
    END
    $$;
-- +goose StatementEnd
CREATE TRIGGER text_languages_new AFTER INSERT ON document_settings FOR EACH ROW WHEN (NEW.text_languages <> '{eng}') EXECUTE FUNCTION text_languages_changed();
CREATE TRIGGER text_languages_changed AFTER UPDATE ON document_settings FOR EACH ROW WHEN (OLD.text_languages <> NEW.text_languages) EXECUTE FUNCTION text_languages_changed();

-- Reserves the next file to read. The tenants take turns; new files come before older ones.
CREATE FUNCTION claim_file_text(after_tenant uuid, new_lease uuid, duration interval) RETURNS TABLE (tenant uuid, file uuid)
    LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
        WITH ready AS (
            SELECT t.id FROM public.tenants t WHERE t.status = 'active' AND EXISTS (SELECT FROM public.file_texts x
                WHERE x.tenant_id = t.id AND x.state = 'waiting' AND x.next_try_at <= now() AND (x.lease IS NULL OR x.lease_until <= now()))
        ), next AS (
            SELECT x.tenant_id, x.file_id FROM public.file_texts x
            WHERE x.tenant_id = (SELECT r.id FROM ready r ORDER BY r.id <= after_tenant, r.id LIMIT 1)
                AND x.state = 'waiting' AND x.next_try_at <= now() AND (x.lease IS NULL OR x.lease_until <= now())
            ORDER BY x.file_id DESC LIMIT 1 FOR UPDATE SKIP LOCKED
        )
        UPDATE public.file_texts x SET lease = new_lease, lease_until = now() + duration, attempts = x.attempts + 1
        FROM next WHERE x.tenant_id = next.tenant_id AND x.file_id = next.file_id
        RETURNING x.tenant_id, x.file_id
    $$;
REVOKE EXECUTE ON FUNCTION file_text_wanted(), search_text_changed(), text_languages_changed(), claim_file_text(uuid, uuid, interval) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION claim_file_text(uuid, uuid, interval) TO dms_worker;

-- +goose Down
DROP FUNCTION claim_file_text(uuid, uuid, interval);
DROP TRIGGER text_languages_new ON document_settings;
DROP TRIGGER text_languages_changed ON document_settings;
ALTER TABLE document_settings DROP text_languages;
DROP TRIGGER file_text ON document_versions;
DROP TABLE file_texts;
DROP FUNCTION file_text_wanted(), search_text_changed(), text_languages_changed();
