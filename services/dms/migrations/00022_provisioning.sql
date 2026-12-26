-- Setting up tenants from the website for operators, and how the platform is doing (ADR-036).
-- The website only writes down what is wanted. The provisioner, which nobody can reach from
-- outside, does it.

-- +goose Up
CREATE TABLE tenant_setups (
    tenant_id   uuid PRIMARY KEY REFERENCES tenants (id),
    todo        text[] NOT NULL CHECK (todo <@ ARRAY['login', 'storage', 'administrator', 'invitation']), -- done in this order
    changes     integer NOT NULL DEFAULT 0, -- counts what operators have changed, so that work with old values is repeated
    admin_email text CHECK (char_length(admin_email) BETWEEN 3 AND 254), -- of the first administrator
    quota_gb    bigint CHECK (quota_gb >= 0),
    max_file_mb bigint CHECK (max_file_mb > 0),
    stopped     boolean NOT NULL DEFAULT false,
    begun_at    timestamptz NOT NULL DEFAULT now(), -- last change by an operator
    attempts    integer NOT NULL DEFAULT 0,         -- of the first step in todo
    problem     text NOT NULL DEFAULT '' CHECK (char_length(problem) <= 500),
    next_try_at timestamptz NOT NULL DEFAULT now(),
    lease       uuid, -- of the provisioner that works on it
    lease_until timestamptz,
    CHECK (NOT 'administrator' = ANY (todo) OR admin_email IS NOT NULL)
);

-- What needs the attention of operators, as the provisioner has found it last. Without any
-- name, title or address of a person: tenantctl problems shows more.
CREATE TABLE platform_problems (
    tenant_id uuid NOT NULL REFERENCES tenants (id),
    kind      text NOT NULL,
    count     bigint NOT NULL,
    since     timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, kind)
);

-- Every running program writes here that it is alive and what it can reach.
CREATE TABLE platform_programs (
    program  text NOT NULL CHECK (program IN ('api', 'worker', 'platform', 'provisioner')),
    instance text NOT NULL CHECK (char_length(instance) BETWEEN 1 AND 200),
    status   text NOT NULL CHECK (status IN ('ok', 'degraded', 'unavailable')),
    services jsonb NOT NULL, -- name: whether it can be reached
    seen_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (program, instance)
);

ALTER TABLE tenant_setups ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform_problems ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform_programs ENABLE ROW LEVEL SECURITY;

CREATE POLICY platform_reads ON tenant_setups FOR SELECT TO dms_platform USING (true);
CREATE POLICY platform_adds ON tenant_setups FOR INSERT TO dms_platform WITH CHECK (tenant_id = current_tenant_id());
CREATE POLICY platform_changes ON tenant_setups FOR UPDATE TO dms_platform USING (tenant_id = current_tenant_id());
GRANT SELECT, INSERT (tenant_id, todo, admin_email, quota_gb, max_file_mb),
    UPDATE (todo, changes, admin_email, stopped, begun_at, attempts, problem, next_try_at) ON tenant_setups TO dms_platform;

CREATE POLICY platform_reads ON platform_problems FOR SELECT TO dms_platform USING (true);
GRANT SELECT ON platform_problems TO dms_platform;

CREATE POLICY api_itself ON platform_programs TO dms_app USING (program = 'api');
CREATE POLICY worker_itself ON platform_programs TO dms_worker USING (program = 'worker');
CREATE POLICY platform_itself ON platform_programs TO dms_platform USING (program = 'platform');
CREATE POLICY platform_reads ON platform_programs FOR SELECT TO dms_platform USING (true);
GRANT SELECT, INSERT, UPDATE, DELETE ON platform_programs TO dms_app, dms_worker, dms_platform;

-- The website adds tenants that still have to be set up, and gives them other names.
CREATE POLICY platform_adds ON tenants FOR INSERT TO dms_platform WITH CHECK (id = current_tenant_id() AND status = 'provisioning');
GRANT INSERT (id, slug, name), UPDATE (name) ON tenants TO dms_platform;

-- Only a tenant that was never active gets its first administrator from the platform. So nobody
-- may turn an active one back into a new one to get into it.
-- +goose StatementBegin
CREATE FUNCTION tenants_are_set_up_once() RETURNS trigger
    LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    RAISE EXCEPTION 'a tenant is set up only once' USING ERRCODE = 'check_violation';
END $$;
-- +goose StatementEnd
CREATE TRIGGER tenants_are_set_up_once BEFORE UPDATE ON tenants FOR EACH ROW
    WHEN (NEW.status = 'provisioning' AND OLD.status <> 'provisioning') EXECUTE FUNCTION tenants_are_set_up_once();

-- +goose Down
DROP TRIGGER tenants_are_set_up_once ON tenants;
DROP FUNCTION tenants_are_set_up_once();
DROP POLICY platform_adds ON tenants;
REVOKE INSERT (id, slug, name), UPDATE (name) ON tenants FROM dms_platform;
DROP TABLE platform_programs, platform_problems, tenant_setups;
