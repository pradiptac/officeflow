-- +goose Up

-- Visitors have no account. Their entries name the link in the details.
ALTER TABLE audit_logs DROP CONSTRAINT audit_logs_actor_kind_check;
ALTER TABLE audit_logs ADD CONSTRAINT audit_logs_actor_kind_check CHECK (actor_kind IN ('user', 'operator', 'system', 'visitor'));

-- What a tenant allows. Without a row the defaults count.
CREATE TABLE external_link_settings (
    tenant_id  uuid PRIMARY KEY REFERENCES tenants (id),
    enabled    boolean NOT NULL DEFAULT true, -- false stops all links at once
    max_days   integer NOT NULL DEFAULT 30 CHECK (max_days BETWEEN 1 AND 365),
    protected  boolean NOT NULL DEFAULT false, -- new links need a password or email addresses
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Lets people outside the organization load a document (ADR-029). A link works only as long
-- as the person who made it could make it again; that is checked at every use.
CREATE TABLE external_links (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL,
    document_id     uuid NOT NULL,
    version         integer, -- empty: always the newest one
    name            text NOT NULL DEFAULT '' CHECK (char_length(name) <= 200), -- for whom; visitors do not see it
    token_hash      bytea NOT NULL CHECK (octet_length(token_hash) = 32),
    password        bytea, -- salt and key, see internal/links/password.go
    emails          text[] NOT NULL DEFAULT '{}', -- who can get a code by email
    expires_at      timestamptz NOT NULL,
    max_loads       integer CHECK (max_loads BETWEEN 1 AND 10000),
    loads           integer NOT NULL DEFAULT 0, -- visits in which the file was loaded
    failures        integer NOT NULL DEFAULT 0, -- wrong passwords since failures_since
    failures_since  timestamptz NOT NULL DEFAULT now(),
    denied_at       timestamptz, -- last entry about it in the audit log
    created_by      uuid NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    revoked_by      uuid,
    revoked_at      timestamptz,
    UNIQUE (tenant_id, id),
    UNIQUE (tenant_id, token_hash),
    FOREIGN KEY (tenant_id, document_id) REFERENCES documents (tenant_id, id),
    FOREIGN KEY (tenant_id, document_id, version) REFERENCES document_versions (tenant_id, document_id, number),
    FOREIGN KEY (tenant_id, created_by) REFERENCES users (tenant_id, id),
    FOREIGN KEY (tenant_id, revoked_by) REFERENCES users (tenant_id, id),
    CHECK ((revoked_at IS NULL) = (revoked_by IS NULL)),
    CHECK (password IS NULL OR emails = '{}'),
    CHECK (max_loads IS NULL OR loads <= max_loads)
);
CREATE INDEX external_links_by_document ON external_links (tenant_id, document_id, id);

-- Somebody opened a link. It is the access log, and for a short time also their session.
CREATE TABLE external_link_visits (
    id         uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL,
    link_id    uuid NOT NULL,
    token_hash bytea NOT NULL CHECK (octet_length(token_hash) = 32),
    email      text NOT NULL DEFAULT '', -- confirmed with a code
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    views      integer NOT NULL DEFAULT 0,
    downloads  integer NOT NULL DEFAULT 0,
    last_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, id),
    FOREIGN KEY (tenant_id, link_id) REFERENCES external_links (tenant_id, id)
);
CREATE INDEX external_link_visits_by_link ON external_link_visits (tenant_id, link_id, id);

-- A code for a visitor, and the email with it. The row exists also if the address is not on
-- the list, so that nobody can find out who is; then it has no address and nothing is sent.
CREATE TABLE external_link_codes (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL,
    link_id     uuid NOT NULL,
    address     text NOT NULL,
    code        bytea NOT NULL, -- encrypted; the worker can open it
    guesses     integer NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT now(),
    expires_at  timestamptz NOT NULL,
    used_at     timestamptz,
    state       text NOT NULL CHECK (state IN ('waiting', 'sent', 'dropped', 'failed')),
    attempts    integer NOT NULL DEFAULT 0, -- to send it; also tells which worker has it now
    next_try_at timestamptz NOT NULL DEFAULT now(),
    problem     text NOT NULL DEFAULT '',
    ended_at    timestamptz,
    UNIQUE (tenant_id, id),
    FOREIGN KEY (tenant_id, link_id) REFERENCES external_links (tenant_id, id),
    CHECK ((state = 'waiting') = (ended_at IS NULL)),
    CHECK (address <> '' OR state = 'dropped')
);
CREATE INDEX external_link_codes_by_link ON external_link_codes (tenant_id, link_id, created_at);
CREATE INDEX external_link_codes_next ON external_link_codes (tenant_id, next_try_at) WHERE state = 'waiting';

ALTER TABLE external_link_settings ENABLE ROW LEVEL SECURITY;
ALTER TABLE external_links ENABLE ROW LEVEL SECURITY;
ALTER TABLE external_link_visits ENABLE ROW LEVEL SECURITY;
ALTER TABLE external_link_codes ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON external_link_settings TO dms_app USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON external_links TO dms_app USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON external_link_visits TO dms_app USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON external_link_codes TO dms_app, dms_worker USING (tenant_id = current_tenant_id());

-- A link never gets another document, end, password or list of addresses. It is revoked instead.
GRANT SELECT, INSERT, UPDATE ON external_link_settings TO dms_app;
GRANT SELECT, INSERT, UPDATE (loads, failures, failures_since, denied_at, revoked_by, revoked_at) ON external_links TO dms_app;
GRANT SELECT, INSERT, UPDATE (views, downloads, last_at) ON external_link_visits TO dms_app;
GRANT SELECT, INSERT, DELETE, UPDATE (guesses, used_at) ON external_link_codes TO dms_app;
GRANT SELECT (tenant_id, id, state, attempts), UPDATE (state, next_try_at, problem, ended_at) ON external_link_codes TO dms_worker;

-- As for the other emails (ADR-025): the worker gets an address only when it sends to it.
-- Codes that nobody can use any more are not sent.
CREATE FUNCTION external_link_codes_due() RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
        SELECT EXISTS (SELECT FROM public.external_link_codes c JOIN public.tenants t ON t.id = c.tenant_id AND t.status = 'active'
            WHERE c.state = 'waiting' AND c.next_try_at <= now() AND c.expires_at > now())
    $$;

CREATE FUNCTION claim_external_link_code(after_tenant uuid, lease interval)
    RETURNS TABLE (tenant uuid, slug text, tenant_name text, id uuid, attempt integer, address text, code bytea)
    LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
        WITH next AS (
            SELECT c.tenant_id, c.id FROM public.external_link_codes c
            JOIN public.tenants t ON t.id = c.tenant_id AND t.status = 'active'
            WHERE c.state = 'waiting' AND c.next_try_at <= now() AND c.expires_at > now()
            ORDER BY c.tenant_id > after_tenant DESC, c.tenant_id, c.next_try_at LIMIT 1
            FOR UPDATE OF c SKIP LOCKED
        )
        UPDATE public.external_link_codes c SET attempts = c.attempts + 1, next_try_at = now() + lease
        FROM next, public.tenants t
        WHERE c.tenant_id = next.tenant_id AND c.id = next.id AND t.id = c.tenant_id
        RETURNING c.tenant_id, t.slug, t.name, c.id, c.attempts, c.address, c.code
    $$;
REVOKE EXECUTE ON FUNCTION external_link_codes_due(), claim_external_link_code(uuid, interval) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION external_link_codes_due(), claim_external_link_code(uuid, interval) TO dms_worker;

-- +goose Down
DROP FUNCTION external_link_codes_due(), claim_external_link_code(uuid, interval);
DROP TABLE external_link_codes, external_link_visits, external_links, external_link_settings;
ALTER TABLE audit_logs DROP CONSTRAINT audit_logs_actor_kind_check;
ALTER TABLE audit_logs ADD CONSTRAINT audit_logs_actor_kind_check CHECK (actor_kind IN ('user', 'operator', 'system')) NOT VALID;
