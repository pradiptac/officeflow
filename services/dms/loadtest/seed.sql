-- Fills the development database with many organizations for the load test (ADR-046), without
-- asking the DMS: it would take days. Only for scripts/load.py. Expects the settings load.documents
-- (about, for all), load.secret (from which the sessions are made) and an organization "load".
--
-- The triggers are off, so this file also writes what they would write.
\set ON_ERROR_STOP on
SET session_replication_role = replica;
SET synchronous_commit = off;
SET work_mem = '256MB';
SET maintenance_work_mem = '512MB';
CREATE SCHEMA load;

-- IDs grow with time, as those of the DMS do, and are the same in each run.
CREATE FUNCTION load.id(at timestamptz, seed text) RETURNS uuid LANGUAGE sql IMMUTABLE PARALLEL SAFE RETURN
    (substr(lpad(to_hex((extract(epoch FROM at) * 1000)::bigint), 12, '0') || '7' || substr(md5(seed), 1, 3) || '8' || substr(md5(seed), 4, 15), 1, 32))::uuid;
CREATE FUNCTION load.number(seed text) RETURNS integer LANGUAGE sql IMMUTABLE PARALLEL SAFE RETURN ('x' || substr(md5(seed), 1, 7))::bit(28)::integer;

-- One large organization with a third of all documents, ten of medium size with a third, and 89 small ones.
CREATE UNLOGGED TABLE load.org AS SELECT n, CASE WHEN n = 1 THEN 'load' ELSE 'load-' || n END AS slug,
    CASE WHEN n = 1 THEN 5000 WHEN n <= 11 THEN 500 ELSE 50 END AS people, CASE WHEN n = 1 THEN 200 WHEN n <= 11 THEN 40 ELSE 8 END AS departments,
    (current_setting('load.documents')::bigint / 3 / CASE WHEN n = 1 THEN 1 WHEN n <= 11 THEN 10 ELSE 89 END)::integer AS documents,
    load.id('2021-01-01', 'org' || n) AS id FROM generate_series(1, 100) n;
UPDATE load.org o SET id = t.id FROM tenants t WHERE t.slug = o.slug;
INSERT INTO tenants (id, slug, name, status) SELECT id, slug, 'Load ' || n, 'active' FROM load.org ON CONFLICT DO NOTHING;
-- A test has no storage for the others. Nobody asks for it: their files count as compared until 2100.
INSERT INTO file_platforms (id, tenant_id, endpoint, space_id, check_due_at) SELECT id, id, 'https://opencloud-' || slug || ':9200', slug, '2100-01-01' FROM load.org ON CONFLICT DO NOTHING;
UPDATE file_platforms p SET check_due_at = '2100-01-01', quota = 1::bigint << 50 FROM load.org o WHERE o.id = p.tenant_id;

-- A tree: every tenth department is at the top.
CREATE UNLOGGED TABLE load.department AS SELECT o.n AS org, o.id AS tenant, d, load.id('2021-01-02', o.n || ' department ' || d) AS id FROM load.org o, generate_series(0, o.departments - 1) d;
CREATE UNIQUE INDEX ON load.department (org, d);
INSERT INTO departments (id, tenant_id, parent_id, name, code) SELECT x.id, x.tenant, CASE WHEN x.d % 10 > 0 THEN p.id END, 'Department ' || x.d, 'D' || x.d
    FROM load.department x JOIN load.department p ON p.org = x.org AND p.d = x.d / 10 * 10;

CREATE UNLOGGED TABLE load.person AS SELECT o.n AS org, o.id AS tenant, o.departments, p, load.id('2021-01-03', o.n || ' person ' || p) AS id FROM load.org o, generate_series(0, o.people - 1) p;
CREATE UNIQUE INDEX ON load.person (org, p);
INSERT INTO users (id, tenant_id, email, display_name, status) SELECT id, tenant, 'person' || p || '@load' || org || '.example', 'Person ' || p, 'active' FROM load.person;
INSERT INTO department_members (tenant_id, department_id, user_id, manager) SELECT x.tenant, d.id, x.id, x.p < x.departments FROM load.person x JOIN load.department d ON d.org = x.org AND d.d = x.p % x.departments;
INSERT INTO department_members (tenant_id, department_id, user_id) SELECT x.tenant, d.id, x.id FROM load.person x JOIN load.department d ON d.org = x.org AND d.d = x.p / 7 % x.departments WHERE x.p % 5 = 0 ON CONFLICT DO NOTHING;
INSERT INTO groups (id, tenant_id, name) SELECT load.id('2021-01-04', n || ' group ' || g), id, CASE g WHEN 0 THEN 'Everybody' ELSE 'Group ' || g END FROM load.org, generate_series(0, departments) g;
INSERT INTO group_members (tenant_id, group_id, user_id) SELECT tenant, load.id('2021-01-04', org || ' group ' || g), id FROM load.person, unnest(ARRAY[0, 1 + p / 3 % departments]) g;

-- Person 0 is an administrator. Everybody may upload, and managers see everything in their departments.
INSERT INTO roles (id, tenant_id, name, administrator) SELECT load.id('2021-01-05', n || r), id, r, r = 'Administrator' FROM load.org, unnest(ARRAY['Administrator', 'Staff', 'Manager']) r ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (tenant_id, role_id, permission) SELECT o.id, load.id('2021-01-05', n || r), p
    FROM load.org o, (VALUES ('Staff', 'documents.create'), ('Manager', 'documents.view'), ('Manager', 'documents.edit'), ('Manager', 'documents.manage'), ('Manager', 'documents.create')) x (r, p);
INSERT INTO role_grants (id, tenant_id, role_id, group_id) SELECT load.id('2021-01-05', n || ' staff'), id, load.id('2021-01-05', n || 'Staff'), load.id('2021-01-04', n || ' group 0') FROM load.org;
INSERT INTO role_grants (id, tenant_id, role_id, user_id) SELECT load.id('2021-01-05', x.org || ' admin'), x.tenant, r.id, x.id FROM load.person x JOIN roles r ON r.tenant_id = x.tenant AND r.administrator WHERE x.p = 0;
INSERT INTO role_grants (id, tenant_id, role_id, user_id, department_id) SELECT load.id('2021-01-05', x.org || ' manager ' || p), x.tenant, load.id('2021-01-05', x.org || 'Manager'), x.id, d.id
    FROM load.person x JOIN load.department d ON d.org = x.org AND d.d = x.p WHERE x.p BETWEEN 1 AND x.departments - 1;

INSERT INTO document_templates (id, tenant_id, name, code, current_version) SELECT load.id('2021-01-06', n || ' template'), id, 'Invoice', 'INV', 1 FROM load.org;
INSERT INTO document_template_versions (tenant_id, template_id, number, definition, published_by) SELECT o.id, load.id('2021-01-06', n || ' template'), 1,
    '{"description": "", "classification": "internal", "tags": [], "workflow": null, "retention": null, "fields": [{"key": "supplier", "label": "Supplier", "type": "text"},
      {"key": "amount", "label": "Amount", "type": "currency", "decimals": 2, "currency": "EUR"}, {"key": "paid", "label": "Paid on", "type": "date"}]}', p.id FROM load.org o JOIN load.person p ON p.org = o.n AND p.p = 0;
INSERT INTO tags (id, tenant_id) SELECT load.id('2021-01-07', n || ' tag ' || t), id FROM load.org, generate_series(0, 49) t;
INSERT INTO tag_names (tenant_id, tag_id, name, main) SELECT id, load.id('2021-01-07', n || ' tag ' || t), 'Tag ' || t, true FROM load.org, generate_series(0, 49) t;
INSERT INTO retention_policies (id, tenant_id, name, starts, counts_from, amount, unit) SELECT load.id('2021-01-08', n || ' rule ' || y), id, y || ' years', 'registered', 'year', y, 'year' FROM load.org, unnest(ARRAY[2, 6, 10]) y;
INSERT INTO document_settings (tenant_id, company_code, number_format, time_zone, financial_year_start) SELECT id, 'LOAD', '{company}/{department}/{year}/{sequence}', 'Europe/Berlin', 1 FROM load.org ON CONFLICT DO NOTHING;

-- Words as unequal as in real texts: few are everywhere, most are rare.
CREATE UNLOGGED TABLE load.word AS SELECT w, (SELECT string_agg(substr('bcdfghklmnprstvz', 1 + load.number(w || 'c' || s) % 16, 1) || substr('aeiou', 1 + load.number(w || 'v' || s) % 5, 1), '') FROM generate_series(1, 2 + w % 3) s) AS word FROM generate_series(1, 20000) w;
CREATE UNIQUE INDEX ON load.word (w) INCLUDE (word);
CREATE UNLOGGED TABLE load.paragraph AS SELECT p, (SELECT string_agg(word, ' ') FROM generate_series(1, 60) i JOIN load.word ON w = 1 + floor(20000 * power(load.number(p || ' ' || i) / 268435456.0, 4))::integer) AS text FROM generate_series(0, 19999) p;
CREATE UNIQUE INDEX ON load.paragraph (p) INCLUDE (text);
ANALYZE load.word, load.paragraph, load.person, load.department;

CREATE UNLOGGED TABLE load.document AS
    SELECT o.n AS org, o.id AS tenant, i, x.at, load.id(x.at, o.n || ' document ' || i) AS id, load.id(x.at, o.n || ' file ' || i) AS file, h.h, p.id AS owner,
        CASE WHEN h.h % 10 < 8 THEN d.id END AS department, h.h / 11 % 10 < 4 AS filled
    FROM load.org o CROSS JOIN LATERAL generate_series(1, o.documents) i
    CROSS JOIN LATERAL (SELECT load.number(o.n || ' ' || i) AS h) h
    CROSS JOIN LATERAL (SELECT now() - interval '5 years' + interval '5 years' * i / (o.documents + 1) AS at) x
    JOIN load.person p ON p.org = o.n AND p.p = h.h / 7 % o.people
    JOIN load.department d ON d.org = o.n AND d.d = p.p % o.departments;
ANALYZE load.document;
INSERT INTO files (id, tenant_id, platform_id, external_id, size, sha256, media_type, stored_at)
    SELECT x.file, x.tenant, p.id, x.org || '!' || x.file, 10000 + x.h % 400000, sha256(int4send(x.h)), CASE x.h % 5 WHEN 0 THEN 'image/png' WHEN 1 THEN 'text/plain' ELSE 'application/pdf' END, x.at
    FROM load.document x JOIN file_platforms p ON p.tenant_id = x.tenant;
INSERT INTO file_verifications (file_id, tenant_id, verified_at) SELECT file, tenant, now() FROM load.document;
INSERT INTO storage_usage SELECT tenant_id, count(*), sum(size) FROM files WHERE tenant_id IN (SELECT id FROM load.org) GROUP BY tenant_id ON CONFLICT (tenant_id) DO UPDATE SET files = excluded.files, bytes = excluded.bytes;
INSERT INTO uploads (id, tenant_id, user_id, idempotency_key, name, size, state, sha256, file_id, created_at, updated_at, received_at) SELECT file, tenant, owner, file::text, 'file ' || i, 1, 'stored', sha256(int4send(h)), file, at, at, at FROM load.document;
INSERT INTO storage_attempts (id, tenant_id, upload_id, folder, outcome, created_at) SELECT file, tenant, file, to_char(at, 'YYYY-MM'), 'used', at FROM load.document;
INSERT INTO documents (id, tenant_id, number, title, description, classification, department_id, owner_id, created_by, created_at, updated_at, template_id, template_version, fields, archived_at, deleted_at, deleted_by)
    SELECT x.id, x.tenant, 'LOAD/' || to_char(x.at, 'YYYY') || '/' || lpad(i::text, 6, '0'), initcap(array_to_string((string_to_array(p.text, ' '))[1:4], ' ')) || ' ' || i, CASE WHEN h % 3 = 0 THEN substr(p.text, 1, 200) ELSE '' END,
        CASE WHEN h / 13 % 10 = 0 THEN 'confidential' ELSE 'internal' END, department, owner, owner, at, at,
        CASE WHEN filled THEN load.id('2021-01-06', org || ' template') END, CASE WHEN filled THEN 1 END,
        CASE WHEN filled THEN jsonb_build_object('supplier', 'Supplier ' || h % 500, 'amount', to_char(h % 100000 / 100.0, 'FM99990.00'), 'paid', to_char(at + interval '14 days', 'YYYY-MM-DD')) ELSE '{}' END,
        CASE WHEN h / 17 % 10 = 0 THEN at + interval '1 day' END, CASE WHEN h / 19 % 50 = 0 THEN at + interval '2 days' END, CASE WHEN h / 19 % 50 = 0 THEN owner END
    FROM load.document x JOIN load.paragraph p ON p.p = x.h % 20000;
INSERT INTO document_versions (tenant_id, document_id, number, file_id, name, created_by, created_at) SELECT tenant, id, 1, file, 'file ' || i || '.pdf', owner, at FROM load.document;
INSERT INTO file_texts (tenant_id, file_id, state, text, finished_at) SELECT x.tenant, x.file, 'read', a.text || ' ' || b.text || ' ' || c.text || ' unique' || x.org || 'x' || x.i, x.at
    FROM load.document x JOIN load.paragraph a ON a.p = x.h / 3 % 20000 JOIN load.paragraph b ON b.p = x.h / 7 % 20000 JOIN load.paragraph c ON c.p = x.h / 11 % 20000;
INSERT INTO document_tags (tenant_id, document_id, tag_id) SELECT DISTINCT tenant, id, load.id('2021-01-07', org || ' tag ' || t) FROM load.document, unnest(ARRAY[h % 50, h / 50 % 50]) t;
INSERT INTO document_retention (tenant_id, document_id, policy_id, assigned_at) SELECT tenant, id, load.id('2021-01-08', org || ' rule ' || (ARRAY[2, 6, 10])[1 + h / 23 % 3]), at FROM load.document WHERE h / 5 % 10 < 6;
INSERT INTO search_entries (tenant_id, document_id) SELECT tenant, id FROM load.document;
INSERT INTO document_shares (id, tenant_id, document_id, user_id, can_edit, created_by, created_at) SELECT load.id(x.at, x.org || ' share ' || i), x.tenant, x.id, p.id, h % 2 = 0, owner, at
    FROM load.document x JOIN load.org o ON o.n = x.org JOIN load.person p ON p.org = x.org AND p.p = h / 29 % o.people WHERE h % 25 = 0;
INSERT INTO document_shares (id, tenant_id, document_id, group_id, can_edit, created_by, created_at) SELECT load.id(x.at, x.org || ' share with group ' || i), x.tenant, x.id, load.id('2021-01-04', x.org || ' group ' || 1 + h / 31 % o.departments), false, owner, at
    FROM load.document x JOIN load.org o ON o.n = x.org WHERE h % 100 = 1;

-- Finished workflows for every 20th document, and one that waits for every person.
INSERT INTO workflow_templates (id, tenant_id, name, current_version) SELECT load.id('2021-01-09', n || ' workflow'), id, 'Approval', 1 FROM load.org;
INSERT INTO workflow_template_versions (tenant_id, template_id, number, definition, published_by) SELECT o.id, load.id('2021-01-09', n || ' workflow'), 1,
    jsonb_build_object('description', '', 'template_id', NULL, 'archive', false, 'steps', jsonb_build_array(jsonb_build_object('key', 'ok', 'name', 'Approve', 'type', 'approval', 'mode', 'any', 'can_reject', true,
        'people', jsonb_build_array(jsonb_build_object('type', 'user', 'id', p.id))))), p.id FROM load.org o JOIN load.person p ON p.org = o.n AND p.p = 0;
CREATE UNLOGGED TABLE load.workflow AS SELECT x.*, load.id(at, org || ' instance ' || i) AS instance, load.id(at, org || ' step ' || i) AS step, load.id(at, org || ' task ' || i) AS task, r.running
    FROM load.document x JOIN load.org o ON o.n = x.org CROSS JOIN LATERAL (SELECT i > o.documents - o.people AS running) r WHERE h / 19 % 50 <> 0 AND h / 17 % 10 <> 0 AND (r.running OR h % 20 = 3);
INSERT INTO workflow_instances (id, tenant_id, document_id, template_id, template_version, document_version, state, started_by, started_at, ended_at)
    SELECT instance, tenant, id, load.id('2021-01-09', org || ' workflow'), 1, 1, CASE WHEN running THEN 'running' ELSE 'approved' END, owner, at, CASE WHEN NOT running THEN at + interval '1 day' END FROM load.workflow;
INSERT INTO workflow_steps (id, tenant_id, instance_id, round, key, name, type, state, mode, quorum, started_at, ended_at)
    SELECT step, tenant, instance, 1, 'ok', 'Approve', 'approval', CASE WHEN running THEN 'active' ELSE 'done' END, 'any', 1, at, CASE WHEN NOT running THEN at + interval '1 day' END FROM load.workflow;
INSERT INTO workflow_tasks (id, tenant_id, instance_id, step_id, kind, user_id, for_user_id, position, state, created_at, ended_at)
    SELECT x.task, x.tenant, instance, step, 'approve', p.id, p.id, 1, CASE WHEN running THEN 'open' ELSE 'approved' END, at, CASE WHEN NOT running THEN at + interval '1 day' END
    FROM load.workflow x JOIN load.org o ON o.n = x.org JOIN load.person p ON p.org = x.org AND p.p = x.i % o.people;
INSERT INTO notifications (id, tenant_id, user_id, kind, document_id, instance_id, step_id, task_id, created_at, read_at)
    SELECT x.task, x.tenant, p.id, 'task', x.id, instance, step, x.task, at, CASE WHEN NOT running THEN at + interval '1 day' END FROM load.workflow x JOIN load.org o ON o.n = x.org JOIN load.person p ON p.org = x.org AND p.p = x.i % o.people;

-- Two entries for each document. The provisioner has to seal them all.
INSERT INTO audit_logs (id, tenant_id, occurred_at, actor_kind, actor_user_id, action, resource_type, resource_id, outcome, request_id, details)
    SELECT load.id(at, org || ' ' || a || i), tenant, at, 'user', owner, a, 'document', id::text, 'success', load.id(at, org || ' request ' || i)::text, jsonb_build_object('number', 'LOAD/' || i) FROM load.document, unnest(ARRAY['document.created', 'document.viewed']) a;
INSERT INTO tenant_usage_daily (tenant_id, day, stored, files, people) SELECT u.tenant_id, current_date - d, u.bytes, u.files, o.people FROM storage_usage u JOIN load.org o ON o.id = u.tenant_id, generate_series(1, 365) d;

-- People who are signed in. Keycloak would be asked again after a year.
INSERT INTO sessions (id, tenant_id, user_id, token_hash, refresh_token, expires_at, verified_at, next_check_at)
    SELECT load.id(now(), org || ' session ' || p), tenant, id, sha256(convert_to(encode(sha256(convert_to(current_setting('load.secret') || org || ' ' || p, 'UTF8')), 'hex'), 'UTF8')), '', now() + interval '1 year', now() + interval '1 year', now() + interval '1 year' FROM load.person;
DROP TABLE load.word, load.paragraph, load.workflow;
SET session_replication_role = origin;
