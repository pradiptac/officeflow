-- Plans with limits, which organization has which plan, and what each one uses per day (ADR-037).

-- +goose Up
CREATE TABLE plans (
    id          uuid PRIMARY KEY,
    name        text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    quota_gb    bigint NOT NULL CHECK (quota_gb BETWEEN 0 AND 1048576),
    max_file_mb bigint NOT NULL CHECK (max_file_mb BETWEEN 1 AND 1024),
    most_people integer CHECK (most_people BETWEEN 1 AND 1000000), -- NULL: no limit
    offered     boolean NOT NULL DEFAULT true, -- otherwise nobody else gets it
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX plans_name ON plans (lower(name));

-- The limits in force are where they are checked: here, and in file_platforms. For a tenant
-- without files they wait in tenant_setups.
ALTER TABLE tenants ADD most_people integer CHECK (most_people BETWEEN 1 AND 1000000); -- not disabled ones; NULL: no limit

CREATE TABLE tenant_subscriptions (
    tenant_id  uuid PRIMARY KEY REFERENCES tenants (id),
    plan_id    uuid NOT NULL REFERENCES plans (id),
    own_limits boolean NOT NULL DEFAULT false, -- the limits of this tenant do not follow the plan
    since      timestamptz NOT NULL DEFAULT now(), -- with this plan
    ends_on    date, -- last day; NULL: open. Nothing happens by itself after it
    reference  text NOT NULL DEFAULT '' CHECK (char_length(reference) <= 100) -- number of the customer in the system for invoices
);
CREATE INDEX tenant_subscriptions_plan ON tenant_subscriptions (plan_id);

-- The highest values of each day (UTC). The provisioner looks about every minute. A day
-- without a row was not measured.
CREATE TABLE tenant_usage_daily (
    tenant_id uuid NOT NULL REFERENCES tenants (id),
    day       date NOT NULL,
    stored    bigint NOT NULL CHECK (stored >= 0), -- bytes
    files     bigint NOT NULL CHECK (files >= 0),
    people    bigint NOT NULL CHECK (people >= 0), -- not disabled
    plan_id   uuid REFERENCES plans (id), -- the last one of the day
    PRIMARY KEY (tenant_id, day)
);
CREATE INDEX tenant_usage_daily_day ON tenant_usage_daily (day);

ALTER TABLE plans ENABLE ROW LEVEL SECURITY;
ALTER TABLE tenant_subscriptions ENABLE ROW LEVEL SECURITY;
ALTER TABLE tenant_usage_daily ENABLE ROW LEVEL SECURITY;
CREATE POLICY platform ON plans TO dms_platform USING (true);
CREATE POLICY platform_reads ON tenant_subscriptions FOR SELECT TO dms_platform USING (true);
CREATE POLICY platform_changes ON tenant_subscriptions TO dms_platform USING (tenant_id = current_tenant_id());
CREATE POLICY platform_reads ON tenant_usage_daily FOR SELECT TO dms_platform USING (true);
GRANT SELECT, INSERT, UPDATE (name, quota_gb, max_file_mb, most_people, offered, updated_at) ON plans TO dms_platform;
GRANT SELECT, INSERT, DELETE, UPDATE (plan_id, own_limits, since, ends_on, reference) ON tenant_subscriptions TO dms_platform;
GRANT SELECT ON tenant_usage_daily TO dms_platform;
GRANT INSERT (most_people), UPDATE (most_people) ON tenants TO dms_platform;
GRANT UPDATE (quota_gb, max_file_mb) ON tenant_setups TO dms_platform;

-- +goose Down
REVOKE UPDATE (quota_gb, max_file_mb) ON tenant_setups FROM dms_platform;
DROP TABLE tenant_usage_daily, tenant_subscriptions;
ALTER TABLE tenants DROP most_people;
DROP TABLE plans;
