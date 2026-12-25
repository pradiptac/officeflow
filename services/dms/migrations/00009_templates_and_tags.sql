-- +goose Up

-- A template says which fields a kind of document has. Only its draft can be changed.
CREATE TABLE document_templates (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants (id),
    name            text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
    code            text CHECK (code ~ '^[A-Z0-9]{1,10}$'), -- for document numbers
    active          boolean NOT NULL DEFAULT true, -- false: not for new documents
    current_version integer, -- empty: never published
    draft           jsonb,   -- empty: nothing has changed since the last publication
    revision        integer NOT NULL DEFAULT 1, -- against lost updates
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, id),
    CHECK (current_version IS NOT NULL OR draft IS NOT NULL)
);
CREATE UNIQUE INDEX document_templates_name ON document_templates (tenant_id, lower(name));

-- What was published stays as it is: documents point to the version that they were made with.
CREATE TABLE document_template_versions (
    tenant_id    uuid NOT NULL,
    template_id  uuid NOT NULL,
    number       integer NOT NULL CHECK (number > 0),
    definition   jsonb NOT NULL,
    published_by uuid NOT NULL,
    published_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, template_id, number),
    FOREIGN KEY (tenant_id, template_id) REFERENCES document_templates (tenant_id, id),
    FOREIGN KEY (tenant_id, published_by) REFERENCES users (tenant_id, id)
);
ALTER TABLE document_templates ADD CONSTRAINT document_templates_current_version
    FOREIGN KEY (tenant_id, id, current_version) REFERENCES document_template_versions (tenant_id, template_id, number);

CREATE TABLE tags (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants (id),
    department_id uuid, -- only for documents of this department and those below; empty: for all
    restricted    boolean NOT NULL DEFAULT false, -- only people who manage tags add and remove it
    active        boolean NOT NULL DEFAULT true,  -- false: stays where it is, but cannot be added
    merged_into   uuid, -- kept because drafts and templates may still name the old tag
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, id),
    CONSTRAINT tags_department FOREIGN KEY (tenant_id, department_id) REFERENCES departments (tenant_id, id),
    CONSTRAINT tags_merged_into FOREIGN KEY (tenant_id, merged_into) REFERENCES tags (tenant_id, id) ON DELETE CASCADE,
    CHECK (merged_into <> id)
);

-- Names and synonyms together, so that a word means one tag only.
CREATE TABLE tag_names (
    tenant_id uuid NOT NULL,
    tag_id    uuid NOT NULL,
    name      text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    main      boolean NOT NULL, -- false: a synonym
    FOREIGN KEY (tenant_id, tag_id) REFERENCES tags (tenant_id, id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX tag_names_name ON tag_names (tenant_id, lower(name));
CREATE UNIQUE INDEX tag_names_main ON tag_names (tenant_id, tag_id) WHERE main;
CREATE INDEX tag_names_by_tag ON tag_names (tenant_id, tag_id);

CREATE TABLE document_tags (
    tenant_id   uuid NOT NULL,
    document_id uuid NOT NULL,
    tag_id      uuid NOT NULL,
    PRIMARY KEY (tenant_id, document_id, tag_id),
    FOREIGN KEY (tenant_id, document_id) REFERENCES documents (tenant_id, id),
    CONSTRAINT document_tags_tag FOREIGN KEY (tenant_id, tag_id) REFERENCES tags (tenant_id, id)
);
CREATE INDEX document_tags_by_tag ON document_tags (tenant_id, tag_id, document_id);

ALTER TABLE documents
    ADD template_id uuid,
    ADD template_version integer,
    ADD fields jsonb NOT NULL DEFAULT '{}',
    ADD CONSTRAINT documents_template FOREIGN KEY (tenant_id, template_id, template_version) REFERENCES document_template_versions (tenant_id, template_id, number),
    ADD CHECK ((template_id IS NULL) = (template_version IS NULL)),
    ADD CHECK (template_id IS NOT NULL OR fields = '{}');
CREATE INDEX documents_by_template ON documents (tenant_id, template_id, id) WHERE template_id IS NOT NULL;

ALTER TABLE document_requests
    ADD template_id uuid,
    ADD template_version integer,
    ADD fields jsonb NOT NULL DEFAULT '{}',
    ADD tags uuid[] NOT NULL DEFAULT '{}',
    ADD FOREIGN KEY (tenant_id, template_id, template_version) REFERENCES document_template_versions (tenant_id, template_id, number);

ALTER TABLE document_templates ENABLE ROW LEVEL SECURITY;
ALTER TABLE document_template_versions ENABLE ROW LEVEL SECURITY;
ALTER TABLE tags ENABLE ROW LEVEL SECURITY;
ALTER TABLE tag_names ENABLE ROW LEVEL SECURITY;
ALTER TABLE document_tags ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON document_templates TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON document_template_versions TO dms_app USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON tags TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON tag_names TO dms_app USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON document_tags TO dms_app, dms_worker USING (tenant_id = current_tenant_id());

GRANT SELECT, INSERT, UPDATE, DELETE ON document_templates, tags, tag_names TO dms_app;
GRANT SELECT, INSERT ON document_template_versions TO dms_app; -- nobody can change a published version
GRANT SELECT, INSERT, DELETE ON document_tags TO dms_app;
GRANT UPDATE (template_id, template_version, fields) ON documents TO dms_app;
GRANT SELECT ON document_templates, tags TO dms_worker;
GRANT SELECT, INSERT ON document_tags TO dms_worker;

-- +goose Down
ALTER TABLE document_requests DROP template_id, DROP template_version, DROP fields, DROP tags;
ALTER TABLE documents DROP template_id, DROP template_version, DROP fields;
DROP TABLE document_tags, tag_names, tags;
ALTER TABLE document_templates DROP CONSTRAINT document_templates_current_version;
DROP TABLE document_template_versions, document_templates;
