package provisioning_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/pradiptac/officeflow/services/dms/internal/provisioning"
)

func TestProblems(t *testing.T) {
	db, _, s := setup(t)
	id := db.AddTenant(t, "acme").String()
	for _, stmt := range []string{
		`INSERT INTO users (id, tenant_id, email) VALUES ($1, $1, 'a@example.org')`,
		`INSERT INTO uploads (id, tenant_id, user_id, idempotency_key, name, size, state, reason, sha256, staging_key, received_at, next_attempt_at)
			SELECT gen_random_uuid(), $1, $1, n || state || reason, 'n', 1, state, reason, sha256('x'), n || state || reason, now() - n * interval '2 hours', now()
			FROM (VALUES (0, 'checking', ''), (1, 'checking', ''), (0, 'infected', 'EICAR'), (0, 'failed', 'STORAGE_UNAVAILABLE'), (0, 'failed', 'CANNOT_BE_CHECKED')) v (n, state, reason)`,
		`INSERT INTO storage_attempts (id, tenant_id, upload_id, folder, outcome, tries)
			SELECT gen_random_uuid(), $1, (SELECT id FROM uploads LIMIT 1), 'f', outcome, tries FROM (VALUES ('removing', 3), ('removing', 2), ('used', 0)) v (outcome, tries)`,
	} {
		db.Exec(t, stmt, id)
	}
	db.Exec(t, `INSERT INTO file_platforms (id, tenant_id, endpoint, space_id, check_due_at) VALUES ($1, $1, 'http://files', 's', now() - interval '2 days')`, id)
	db.Exec(t, `INSERT INTO files (id, tenant_id, platform_id, external_id, size, sha256, media_type, stored_at) VALUES ($1, $1, $1, 'x', 1, sha256('x'), 't', now() - interval '50 days')`, id)
	db.Exec(t, `INSERT INTO storage_checks (id, tenant_id, started_at, finished_at, compared, read_back, error)
		VALUES (gen_random_uuid(), $1, now(), now() - interval '1 day', 0, 0, 'solved long ago'), (gen_random_uuid(), $1, now(), now(), 0, 0, 'no answer')`, id)
	db.Exec(t, `INSERT INTO storage_findings (id, tenant_id, kind, external_id, path, check_id, resolved_at)
		VALUES (gen_random_uuid(), $1, 'unknown', 'e1', 'day/strange', $1, NULL), (gen_random_uuid(), $1, 'unknown', 'e2', 'day/old', $1, now())`, id)
	for _, stmt := range []string{
		`WITH d AS (INSERT INTO documents (id, tenant_id, number, title, classification, owner_id, created_by) VALUES ($1, $1, '1', 't', 'internal', $1, $1))
			INSERT INTO document_versions (tenant_id, document_id, number, file_id, name, created_by) VALUES ($1, $1, 1, $1, 'n', $1)`,
		`INSERT INTO workflow_templates (id, tenant_id, name, draft) VALUES ($1, $1, 'w', '{}')`,
		`INSERT INTO workflow_template_versions (tenant_id, template_id, number, definition, published_by) VALUES ($1, $1, 1, '{}', $1)`,
		`INSERT INTO workflow_instances (id, tenant_id, document_id, template_id, template_version, document_version, started_by) VALUES ($1, $1, $1, $1, 1, 1, $1)`,
		`WITH s AS (INSERT INTO workflow_steps (id, tenant_id, instance_id, round, key, name, type) SELECT gen_random_uuid(), $1, $1, 1, 's' || n, 'S', 'wait' FROM generate_series(2, 3) n RETURNING id)
			INSERT INTO workflow_timers (tenant_id, step_id, instance_id, fires_at, attempts) SELECT $1, id, $1, now(), 1 + row_number() OVER () FROM s`,
		`INSERT INTO notifications (id, tenant_id, user_id, kind, document_id, instance_id, created_at) SELECT gen_random_uuid(), $1, $1, 'finished', $1, $1, now() - n * interval '2 hours' FROM generate_series(0, 3) n`,
		`INSERT INTO notification_emails (tenant_id, notification_id, state, problem, ended_at)
			SELECT $1, id, state, problem, CASE state WHEN 'failed' THEN now() END FROM (SELECT id, row_number() OVER (ORDER BY created_at DESC) AS n FROM notifications) m
			JOIN (VALUES (1, 'waiting', ''), (2, 'waiting', ''), (3, 'waiting', ''), (4, 'failed', 'the mail server answered 550')) v (n, state, problem) USING (n)`,
	} {
		db.Exec(t, stmt, id)
	}
	db.Exec(t, `UPDATE search_entries SET attempts = 3, problem = 'the search index answered 400' WHERE tenant_id = $1`, id)
	db.Exec(t, `INSERT INTO search_checks VALUES ($1, 1, now() - interval '2 days')`, id)
	db.Exec(t, `WITH d AS (INSERT INTO documents (id, tenant_id, number, title, classification, owner_id, created_by) SELECT gen_random_uuid(), $1, n, 't', 'internal', $1, $1 FROM generate_series(2, 3) n RETURNING id),
		f AS (INSERT INTO files (id, tenant_id, platform_id, external_id, size, sha256, media_type, stored_at) SELECT id, $1, $1, id::text, 1, sha256('x'), 't', now() FROM d)
		INSERT INTO document_versions (tenant_id, document_id, number, file_id, name, created_by) SELECT $1, id, 1, id, 'n', $1 FROM d`, id)
	db.Exec(t, `UPDATE search_entries SET next_try_at = now() - interval '2 hours' WHERE tenant_id = $1 AND attempts = 0`, id)
	db.Exec(t, `UPDATE file_texts SET state = 'failed', problem = 'HAS_PASSWORD', finished_at = now() WHERE file_id = $1`, id)
	db.Exec(t, `UPDATE file_texts SET next_try_at = now() - interval '2 hours' WHERE state = 'waiting'`)
	db.Exec(t, `INSERT INTO file_pages (tenant_id, file_id, state, problem, finished_at, requested_at) SELECT $1, file_id, CASE n WHEN 3 THEN 'waiting' ELSE 'failed' END, CASE n WHEN 1 THEN 'DRAWING_STOPPED' WHEN 2 THEN 'HAS_PASSWORD' ELSE '' END, now(), now() - interval '2 hours'
		FROM (SELECT file_id, row_number() OVER (ORDER BY file_id = $1 DESC) AS n FROM document_versions) v`, id)
	db.Exec(t, `WITH second AS (INSERT INTO users (id, tenant_id, email) VALUES (gen_random_uuid(), $1, 'b@example.org') RETURNING id) INSERT INTO destruction_requests (id, tenant_id, reason, requested_by, approved_by, approved_at, state, due_at) VALUES ($1, $1, 'r', $1, (SELECT id FROM second), now(), 'approved', now() - interval '2 days')`, id)
	db.Exec(t, `INSERT INTO destruction_items (tenant_id, request_id, document_id, number, title, added_at, state, begun_at) VALUES ($1, $1, $1, '2026/7', 'secret title', now(), 'destroying', now()), ($1, $1, gen_random_uuid(), '2026/8', 't', now(), 'waiting', NULL)`, id)
	db.Exec(t, `INSERT INTO file_destructions (tenant_id, file_id, request_id, document_id, attempts, next_try_at, problem) SELECT $1, id, $1, $1, 3, CASE WHEN id = $1 THEN 'infinity' ELSE now() END, 'the storage is away' FROM files WHERE tenant_id = $1 ORDER BY id = $1 DESC LIMIT 2`, id)
	problems, err := s.Problems(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// What waits, of all tenants together. One task is overdue, one is not, one is done.
	db.Exec(t, `UPDATE workflow_steps SET due_at = CASE key WHEN 's2' THEN now() - interval '1 day' ELSE now() + interval '1 day' END`)
	db.Exec(t, `INSERT INTO workflow_tasks (id, tenant_id, instance_id, step_id, kind, user_id, for_user_id, position, state, ended_at)
		SELECT gen_random_uuid(), $1, $1, s.id, 'approve', $1, $1, v.position, v.state, v.ended FROM workflow_steps s, (VALUES (1, 'open', NULL::timestamptz), (2, 'closed', now())) v (position, state, ended)`, id)
	// The website gets one row for each kind, without the texts.
	if err := s.NoteProblems(t.Context()); err != nil {
		t.Fatal(err)
	}
	for queue, waiting := range map[string]int{"uploads": 2, "texts": 2, "pages": 1, "search": 3, "emails": 3, "timers": 2, "destruction": 1, "setups": 0, "tasks": 2, "tasks_overdue": 1} {
		if db.Count(t, `SELECT count(*) FROM platform_queues WHERE queue = $1 AND waiting = $2 AND (oldest IS NULL) = ($2 = 0)`, queue, waiting) != 1 || !slices.Contains(provisioning.Queues, queue) {
			t.Errorf("queue %s: %d instead of %d", queue, db.Count(t, `SELECT coalesce(max(waiting), -1) FROM platform_queues WHERE queue = $1`, queue), waiting)
		}
	}
	for _, kind := range provisioning.ProblemKinds {
		if kind != "setup_waiting" && db.Count(t, `SELECT count(*) FROM platform_problems WHERE kind = $1`, kind) != 1 {
			t.Errorf("no problem of the kind %s", kind)
		}
	}
	if db.Count(t, `SELECT count(*) FROM platform_problems WHERE count < 1 OR NOT kind = ANY (string_to_array($1, ','))`, strings.Join(provisioning.ProblemKinds, ",")) != 0 {
		t.Error("unknown kinds of problems")
	}
	var text strings.Builder
	for _, p := range problems {
		text.WriteString(p.Tenant + " " + p.Text + "\n")
	}
	for _, want := range []string{"acme", "waiting to be stored", "infected: EICAR", "STORAGE_UNAVAILABLE", "does not let go",
		"unknown file in OpenCloud: day/strange", "not complete: no answer", "no storage check since", "1 files were not read back", "cannot go on by itself, 3 tries",
		"2 emails are waiting", "1 emails to user", "answered 550", "refuses 1 documents, such as " + id + ": the search index answered 400", "2 documents are waiting for the search index", "was not compared since",
		"the text of 1 files could not be read, such as file " + id + ": HAS_PASSWORD", "2 files are waiting for their text",
		"did not confirm that file " + id + " of the destroyed document 2026/7 is gone", "x (the storage is away)", "1 files of destroyed documents could not be destroyed yet", "1 documents should be destroyed since",
		"the pages of 1 files could not be drawn, such as file " + id + ": DRAWING_STOPPED", "1 files are waiting for their pages"} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("%q is missing", want)
		}
	}
	if len(problems) != 21 || strings.Contains(text.String(), "secret title") {
		t.Errorf("got:\n%s", &text)
	}
}
