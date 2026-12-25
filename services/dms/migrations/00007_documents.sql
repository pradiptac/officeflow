-- +goose Up

-- Used in document numbers. A department without one uses the code of the next one above it.
ALTER TABLE departments ADD code text CHECK (code ~ '^[A-Z0-9]{1,10}$');

-- How a tenant numbers its documents. Without a row the defaults in the code count.
CREATE TABLE document_settings (
    tenant_id            uuid PRIMARY KEY REFERENCES tenants (id),
    company_code         text NOT NULL CHECK (company_code ~ '^[A-Z0-9-]{1,20}$'),
    number_format        text NOT NULL CHECK (char_length(number_format) BETWEEN 1 AND 100),
    time_zone            text NOT NULL,
    financial_year_start integer NOT NULL CHECK (financial_year_start BETWEEN 1 AND 12),
    updated_at           timestamptz NOT NULL DEFAULT now()
);

-- The last number of every series. A series is a number without its sequence, for example
-- "ACME/FIN/2026/#". Counters never go back, so no number is used twice.
CREATE TABLE document_counters (
    tenant_id uuid NOT NULL REFERENCES tenants (id),
    series    text NOT NULL,
    last      bigint NOT NULL CHECK (last > 0),
    PRIMARY KEY (tenant_id, series)
);

CREATE TABLE documents (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants (id),
    number          text NOT NULL CHECK (char_length(number) BETWEEN 1 AND 160), -- never changes
    title           text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 500),
    description     text NOT NULL DEFAULT '' CHECK (char_length(description) <= 5000),
    classification  text NOT NULL CHECK (classification IN ('internal', 'confidential')),
    department_id   uuid, -- empty: only the owner's own document
    owner_id        uuid NOT NULL,
    current_version integer NOT NULL DEFAULT 1,
    revision        integer NOT NULL DEFAULT 1, -- counts changes of the details, against lost updates
    created_by      uuid NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    deleted_at      timestamptz, -- in the trash
    deleted_by      uuid,
    UNIQUE (tenant_id, id),
    CONSTRAINT documents_number UNIQUE (tenant_id, number),
    CONSTRAINT documents_department FOREIGN KEY (tenant_id, department_id) REFERENCES departments (tenant_id, id),
    CONSTRAINT documents_owner FOREIGN KEY (tenant_id, owner_id) REFERENCES users (tenant_id, id),
    FOREIGN KEY (tenant_id, created_by) REFERENCES users (tenant_id, id),
    FOREIGN KEY (tenant_id, deleted_by) REFERENCES users (tenant_id, id),
    CHECK ((deleted_at IS NULL) = (deleted_by IS NULL))
);
CREATE INDEX documents_newest ON documents (tenant_id, id);
CREATE INDEX documents_by_owner ON documents (tenant_id, owner_id, id);
CREATE INDEX documents_by_department ON documents (tenant_id, department_id, id);

-- Versions are only added (ADR-006). Every one has its own file.
CREATE TABLE document_versions (
    tenant_id   uuid NOT NULL,
    document_id uuid NOT NULL,
    number      integer NOT NULL CHECK (number > 0),
    file_id     uuid NOT NULL,
    name        text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 255), -- of the uploaded file
    comment     text NOT NULL DEFAULT '' CHECK (char_length(comment) <= 1000),
    created_by  uuid NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, document_id, number),
    CONSTRAINT document_versions_file UNIQUE (tenant_id, file_id),
    FOREIGN KEY (tenant_id, document_id) REFERENCES documents (tenant_id, id),
    FOREIGN KEY (tenant_id, file_id) REFERENCES files (tenant_id, id),
    FOREIGN KEY (tenant_id, created_by) REFERENCES users (tenant_id, id)
);
ALTER TABLE documents ADD CONSTRAINT documents_current_version
    FOREIGN KEY (tenant_id, id, current_version) REFERENCES document_versions (tenant_id, document_id, number) DEFERRABLE INITIALLY DEFERRED;

-- What an upload shall become once it is checked and stored. The person can close the
-- browser meanwhile: the worker finishes it.
CREATE TABLE document_requests (
    tenant_id      uuid NOT NULL,
    upload_id      uuid NOT NULL,
    user_id        uuid NOT NULL,
    name           text NOT NULL,
    document_id    uuid,          -- a new version of this document; empty: a new document
    comment        text NOT NULL, -- for a new version
    title          text NOT NULL, -- from here on for a new document
    description    text NOT NULL,
    classification text NOT NULL,
    department_id  uuid,
    owner_id       uuid NOT NULL,
    PRIMARY KEY (tenant_id, upload_id),
    FOREIGN KEY (tenant_id, upload_id) REFERENCES uploads (tenant_id, id),
    FOREIGN KEY (tenant_id, user_id) REFERENCES users (tenant_id, id),
    FOREIGN KEY (tenant_id, document_id) REFERENCES documents (tenant_id, id),
    FOREIGN KEY (tenant_id, owner_id) REFERENCES users (tenant_id, id),
    -- If the department is deleted meanwhile, only the owner gets the document.
    CONSTRAINT document_requests_department FOREIGN KEY (tenant_id, department_id) REFERENCES departments (tenant_id, id) ON DELETE SET NULL (department_id)
);

ALTER TABLE document_settings ENABLE ROW LEVEL SECURITY;
ALTER TABLE document_counters ENABLE ROW LEVEL SECURITY;
ALTER TABLE documents ENABLE ROW LEVEL SECURITY;
ALTER TABLE document_versions ENABLE ROW LEVEL SECURITY;
ALTER TABLE document_requests ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON document_settings TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON document_counters TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON documents TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON document_versions TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON document_requests TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY worker_isolation ON departments TO dms_worker USING (tenant_id = current_tenant_id());

-- Nobody can change a number, a version or who created something, and nothing can be deleted for good.
GRANT SELECT, INSERT, UPDATE ON document_settings TO dms_app;
GRANT SELECT, INSERT, UPDATE (last) ON document_counters TO dms_app, dms_worker;
GRANT SELECT, INSERT, UPDATE (current_version, updated_at) ON documents TO dms_app, dms_worker;
GRANT UPDATE (title, description, classification, department_id, owner_id, revision, deleted_at, deleted_by) ON documents TO dms_app;
GRANT SELECT, INSERT ON document_versions TO dms_app, dms_worker;
GRANT SELECT, DELETE ON document_requests TO dms_app, dms_worker;
GRANT INSERT, UPDATE ON document_requests TO dms_app;
GRANT SELECT ON document_settings, departments TO dms_worker;

-- +goose Down
DROP POLICY worker_isolation ON departments;
REVOKE ALL ON departments FROM dms_worker;
DROP TABLE document_requests;
ALTER TABLE documents DROP CONSTRAINT documents_current_version;
DROP TABLE document_versions, documents, document_counters, document_settings;
ALTER TABLE departments DROP code;
