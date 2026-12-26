-- +goose Up

-- How long documents are kept (ADR-032). A change counts for all documents with the rule. A
-- rule is never deleted, only switched off: then no document gets it any more.
CREATE TABLE retention_policies (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants (id),
    name        text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
    description text NOT NULL DEFAULT '' CHECK (char_length(description) <= 1000),
    -- What the period begins with. A field is a date in documents with one template.
    starts      text NOT NULL CHECK (starts IN ('registered', 'archived', 'field')),
    template_id uuid,
    field       text,
    counts_from text NOT NULL CHECK (counts_from IN ('day', 'year', 'financial_year')), -- that day, or the end of its year
    amount      integer CHECK (amount BETWEEN 1 AND 36500), -- empty: forever
    unit        text CHECK (unit IN ('day', 'month', 'year')),
    active      boolean NOT NULL DEFAULT true,
    revision    integer NOT NULL DEFAULT 1,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, id),
    FOREIGN KEY (tenant_id, template_id) REFERENCES document_templates (tenant_id, id),
    CHECK ((starts = 'field') = (template_id IS NOT NULL) AND (starts = 'field') = (field IS NOT NULL)),
    CHECK ((amount IS NULL) = (unit IS NULL))
);
CREATE UNIQUE INDEX retention_policies_name ON retention_policies (tenant_id, lower(name));

-- For new documents of a department and those below it, unless their template has a rule.
ALTER TABLE departments ADD retention_policy_id uuid;
ALTER TABLE departments ADD CONSTRAINT departments_retention_policy FOREIGN KEY (tenant_id, retention_policy_id) REFERENCES retention_policies (tenant_id, id);

-- The rule of a document. It stays when the document moves or gets another template.
CREATE TABLE document_retention (
    tenant_id   uuid NOT NULL,
    document_id uuid NOT NULL,
    policy_id   uuid NOT NULL,
    assigned_by uuid, -- empty: from the template or the department
    assigned_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, document_id),
    FOREIGN KEY (tenant_id, document_id) REFERENCES documents (tenant_id, id),
    FOREIGN KEY (tenant_id, policy_id) REFERENCES retention_policies (tenant_id, id),
    FOREIGN KEY (tenant_id, assigned_by) REFERENCES users (tenant_id, id)
);
CREATE INDEX document_retention_by_policy ON document_retention (tenant_id, policy_id, document_id);

-- An archived document is finished: only who can reach it still changes.
ALTER TABLE documents ADD archived_at timestamptz, ADD archived_by uuid; -- empty: the DMS, after a workflow
ALTER TABLE documents ADD FOREIGN KEY (tenant_id, archived_by) REFERENCES users (tenant_id, id);
ALTER TABLE documents ADD CHECK (archived_at IS NOT NULL OR archived_by IS NULL);
CREATE INDEX documents_archived ON documents (tenant_id, id) WHERE archived_at IS NOT NULL;

-- A legal hold is a case, such as a lawsuit, with all documents that nobody may destroy
-- until it is released. Its rows stay as evidence.
CREATE TABLE legal_holds (
    id             uuid PRIMARY KEY,
    tenant_id      uuid NOT NULL REFERENCES tenants (id),
    name           text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
    reason         text NOT NULL CHECK (char_length(reason) BETWEEN 1 AND 2000),
    created_by     uuid NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    released_at    timestamptz,
    released_by    uuid,
    release_reason text NOT NULL DEFAULT '' CHECK (char_length(release_reason) <= 2000),
    UNIQUE (tenant_id, id),
    FOREIGN KEY (tenant_id, created_by) REFERENCES users (tenant_id, id),
    FOREIGN KEY (tenant_id, released_by) REFERENCES users (tenant_id, id),
    CHECK ((released_at IS NULL) = (released_by IS NULL) AND (released_at IS NULL) = (release_reason = ''))
);
CREATE TABLE legal_hold_documents (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL,
    hold_id     uuid NOT NULL,
    document_id uuid NOT NULL,
    added_by    uuid NOT NULL,
    added_at    timestamptz NOT NULL DEFAULT now(),
    removed_at  timestamptz, -- taken out before the hold was released
    removed_by  uuid,
    FOREIGN KEY (tenant_id, hold_id) REFERENCES legal_holds (tenant_id, id),
    FOREIGN KEY (tenant_id, document_id) REFERENCES documents (tenant_id, id),
    FOREIGN KEY (tenant_id, added_by) REFERENCES users (tenant_id, id),
    FOREIGN KEY (tenant_id, removed_by) REFERENCES users (tenant_id, id),
    CHECK ((removed_at IS NULL) = (removed_by IS NULL))
);
CREATE UNIQUE INDEX legal_hold_documents_once ON legal_hold_documents (tenant_id, document_id, hold_id) WHERE removed_at IS NULL;
CREATE INDEX legal_hold_documents_by_hold ON legal_hold_documents (tenant_id, hold_id, document_id) WHERE removed_at IS NULL;

ALTER TABLE retention_policies ENABLE ROW LEVEL SECURITY;
ALTER TABLE document_retention ENABLE ROW LEVEL SECURITY;
ALTER TABLE legal_holds ENABLE ROW LEVEL SECURITY;
ALTER TABLE legal_hold_documents ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON retention_policies TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON document_retention TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON legal_holds TO dms_app USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON legal_hold_documents TO dms_app USING (tenant_id = current_tenant_id());

GRANT SELECT, INSERT, UPDATE (name, description, starts, template_id, field, counts_from, amount, unit, active, revision, updated_at) ON retention_policies TO dms_app;
GRANT SELECT, INSERT, DELETE, UPDATE (policy_id, assigned_by, assigned_at) ON document_retention TO dms_app;
GRANT SELECT, INSERT, UPDATE (released_at, released_by, release_reason) ON legal_holds TO dms_app;
GRANT SELECT, INSERT, UPDATE (removed_at, removed_by) ON legal_hold_documents TO dms_app;
-- The worker registers documents, and archives them at the end of a workflow.
GRANT SELECT ON retention_policies TO dms_worker;
GRANT SELECT, INSERT ON document_retention TO dms_worker;
GRANT UPDATE (archived_at, archived_by) ON documents TO dms_app;
GRANT UPDATE (archived_at, archived_by, revision) ON documents TO dms_worker;

-- The day on which the period of a document begins; empty while it has not begun, for example
-- because the date is not filled in.
CREATE FUNCTION retention_start(starts text, registered timestamptz, archived timestamptz, zone text, field text) RETURNS date
    LANGUAGE sql STABLE
    AS $$
        SELECT CASE starts
            WHEN 'registered' THEN (registered AT TIME ZONE zone)::date
            WHEN 'archived' THEN (archived AT TIME ZONE zone)::date
            WHEN 'field' THEN CASE WHEN field ~ '^\d{4}-\d{2}-\d{2}$' AND pg_input_is_valid(field, 'date') THEN field::date END
        END
    $$;
-- The last day on which it must be kept; empty if it never ends or has not begun.
CREATE FUNCTION retention_end(begins date, counts_from text, year_start integer, amount integer, unit text) RETURNS date
    LANGUAGE sql STABLE
    AS $$
        SELECT CASE counts_from
            WHEN 'day' THEN begins + amount * CASE unit WHEN 'year' THEN interval '1 year' WHEN 'month' THEN interval '1 month' ELSE interval '1 day' END
            -- From the first day of the next year, and then back by one day, so that no February comes out too short.
            ELSE make_date(extract(year FROM begins)::int + (extract(month FROM begins) >= CASE counts_from WHEN 'year' THEN 1 ELSE year_start END)::int, CASE counts_from WHEN 'year' THEN 1 ELSE year_start END, 1)
                + amount * CASE unit WHEN 'year' THEN interval '1 year' WHEN 'month' THEN interval '1 month' ELSE interval '1 day' END - interval '1 day'
        END::date
    $$;

-- +goose Down
DROP FUNCTION retention_end(date, text, integer, integer, text);
DROP FUNCTION retention_start(text, timestamptz, timestamptz, text, text);
DROP TABLE legal_hold_documents, legal_holds, document_retention;
REVOKE UPDATE (archived_at, archived_by, revision) ON documents FROM dms_worker;
ALTER TABLE documents DROP archived_at, DROP archived_by;
ALTER TABLE departments DROP retention_policy_id;
DROP TABLE retention_policies;
