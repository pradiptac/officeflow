-- Seals make it visible if somebody changes the logs afterwards (ADR-042).

-- +goose Up
-- The number of the seal that an entry is under; NULL: it waits for the next one.
ALTER TABLE audit_logs ADD seal bigint;
ALTER TABLE platform_logs ADD seal bigint;
CREATE INDEX audit_logs_seal ON audit_logs (seal, id);
CREATE INDEX platform_logs_seal ON platform_logs (seal, id);
-- Programs add entries, but only the provisioner and tenantctl can put them under a seal.
REVOKE INSERT ON audit_logs FROM dms_app, dms_worker, dms_platform;
REVOKE INSERT ON platform_logs FROM dms_platform;
GRANT INSERT (id, tenant_id, occurred_at, actor_kind, actor_user_id, action, resource_type, resource_id, outcome, request_id, details) ON audit_logs TO dms_app, dms_worker, dms_platform;
GRANT INSERT (id, occurred_at, actor_kind, operator_id, action, tenant_id, outcome, request_id, details) ON platform_logs TO dms_platform;

-- Each seal signs what is under it and the seal before it.
CREATE TABLE audit_seals (
    number    bigint PRIMARY KEY CHECK (number > 0),
    chain     uuid NOT NULL, -- a new one begins after a restore, because numbers are used again then
    sealed_at timestamptz NOT NULL,
    entries   bigint NOT NULL CHECK (entries > 0),
    content   bytea NOT NULL CHECK (octet_length(content) = 32), -- SHA-256 of the entries
    signature bytea NOT NULL CHECK (octet_length(signature) = 64) -- Ed25519
);
-- One row: how far sealing and checking are.
CREATE TABLE audit_state (
    only_one    boolean PRIMARY KEY DEFAULT true CHECK (only_one),
    chain       uuid NOT NULL DEFAULT gen_random_uuid(),
    last_seal   bigint NOT NULL DEFAULT 0,
    sealed_at   timestamptz NOT NULL DEFAULT now(), -- everything until then is under a seal
    next_check  bigint NOT NULL DEFAULT 1, -- seal
    check_begun timestamptz NOT NULL DEFAULT now(), -- of this round, in which all seals are checked
    checked_at  timestamptz -- end of the last complete round
);
INSERT INTO audit_state DEFAULT VALUES;
-- What does not fit to its seal.
CREATE TABLE audit_findings (
    seal        bigint PRIMARY KEY,
    problem     text NOT NULL CHECK (problem IN ('entries', 'signature', 'missing', 'unknown')),
    found       bytea NOT NULL, -- hash of what was there, to notice another change
    found_at    timestamptz NOT NULL DEFAULT now(),
    accepted_at timestamptz -- an operator knows about it
);
-- What the program for backups has stored outside of this server, and whether it still fits.
CREATE TABLE audit_copies (
    only_one  boolean PRIMARY KEY DEFAULT true CHECK (only_one),
    copied_at timestamptz NOT NULL,
    last_seal bigint NOT NULL,
    differs   boolean NOT NULL DEFAULT false -- then nothing more is copied until tenantctl log-accept
);
ALTER TABLE audit_seals ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_state ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_findings ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_copies ENABLE ROW LEVEL SECURITY;
CREATE POLICY platform_reads ON audit_seals FOR SELECT TO dms_platform USING (true);
CREATE POLICY platform_reads ON audit_state FOR SELECT TO dms_platform USING (true);
CREATE POLICY platform_reads ON audit_findings FOR SELECT TO dms_platform USING (true);
CREATE POLICY platform_reads ON audit_copies FOR SELECT TO dms_platform USING (true);
GRANT SELECT ON audit_seals, audit_state, audit_findings, audit_copies TO dms_platform;
GRANT INSERT, UPDATE ON audit_copies TO dms_backup;

-- +goose Down
DROP TABLE audit_copies, audit_findings, audit_state, audit_seals;
REVOKE INSERT (id, tenant_id, occurred_at, actor_kind, actor_user_id, action, resource_type, resource_id, outcome, request_id, details) ON audit_logs FROM dms_app, dms_worker, dms_platform;
REVOKE INSERT (id, occurred_at, actor_kind, operator_id, action, tenant_id, outcome, request_id, details) ON platform_logs FROM dms_platform;
GRANT INSERT ON audit_logs TO dms_app, dms_worker, dms_platform;
GRANT INSERT ON platform_logs TO dms_platform;
ALTER TABLE platform_logs DROP seal;
ALTER TABLE audit_logs DROP seal;
