-- What programs measure, work that is waiting, and what operators are told by email (ADR-039).

-- +goose Up
-- Of the last five minutes, see package measure.
ALTER TABLE platform_programs ADD measures jsonb NOT NULL DEFAULT '{}';

-- How much work is waiting in all tenants together, as the provisioner has found it last.
CREATE TABLE platform_queues (
    queue   text PRIMARY KEY,
    waiting bigint NOT NULL CHECK (waiting >= 0),
    oldest  timestamptz -- since when the first one could be done; NULL: nothing waits
);

-- Everything that operators should know, from the moment it was seen until it is over. Without
-- any name or address of a person.
CREATE TABLE platform_alerts (
    id        uuid PRIMARY KEY,
    kind      text NOT NULL,
    program   text NOT NULL DEFAULT '', -- that it is about, if any
    tenant_id uuid REFERENCES tenants (id),
    facts     jsonb NOT NULL DEFAULT '{}',
    begun_at  timestamptz NOT NULL DEFAULT now(),
    seen_at   timestamptz NOT NULL DEFAULT now(), -- last time
    told_at   timestamptz, -- last email about it
    ended_at  timestamptz, -- it was not seen any more for a while
    over_told boolean NOT NULL DEFAULT false -- an email has said that it is over
);
CREATE UNIQUE INDEX platform_alerts_open ON platform_alerts (kind, program, tenant_id) NULLS NOT DISTINCT WHERE ended_at IS NULL;

-- One row: which copy of the program looks, and how the last emails went.
CREATE TABLE platform_watch (
    only_one     boolean PRIMARY KEY DEFAULT true CHECK (only_one),
    looked_at    timestamptz,
    lease_until  timestamptz, -- somebody sends at the moment
    mailed_at    timestamptz, -- last email that the mail server has taken
    collected_at timestamptz -- last email about what can wait
);
INSERT INTO platform_watch DEFAULT VALUES;

ALTER TABLE platform_queues ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform_alerts ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform_watch ENABLE ROW LEVEL SECURITY;
CREATE POLICY platform_reads ON platform_queues FOR SELECT TO dms_platform USING (true);
CREATE POLICY platform ON platform_alerts TO dms_platform USING (true);
CREATE POLICY platform ON platform_watch TO dms_platform USING (true);
GRANT SELECT ON platform_queues TO dms_platform;
GRANT SELECT, INSERT, DELETE, UPDATE (facts, seen_at, told_at, ended_at, over_told) ON platform_alerts TO dms_platform;
GRANT SELECT, UPDATE (looked_at, lease_until, mailed_at, collected_at) ON platform_watch TO dms_platform;

-- +goose Down
DROP TABLE platform_watch, platform_alerts, platform_queues;
ALTER TABLE platform_programs DROP measures;
