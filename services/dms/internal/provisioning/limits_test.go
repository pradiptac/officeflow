package provisioning_test

import "testing"

func TestLimits(t *testing.T) {
	db, _, s := setup(t)
	id := db.AddTenant(t, "acme").String()
	if err := s.SetLimits(t.Context(), "acme", 5, 100); err == nil {
		t.Error("a tenant without files got limits")
	}
	db.Exec(t, `INSERT INTO file_platforms (id, tenant_id, endpoint, space_id, check_due_at) VALUES ($1, $1, 'http://files', 's', now() + interval '1 day')`, id)
	for _, wrong := range [][2]int64{{-1, 1}, {1, 0}, {1, 1025}, {1 << 21, 1}} {
		if err := s.SetLimits(t.Context(), "acme", wrong[0], wrong[1]); err == nil {
			t.Errorf("%v was accepted", wrong)
		}
	}
	if err := s.SetLimits(t.Context(), "acme", 5, 100); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckNow(t.Context(), "acme"); err != nil {
		t.Fatal(err)
	}
	if n := db.Count(t, `SELECT count(*) FROM file_platforms WHERE quota = 5::bigint << 30 AND max_file_size = 100 << 20 AND check_due_at <= now()`); n != 1 {
		t.Error("the settings did not change")
	}
	if n := db.Count(t, `SELECT count(*) FROM audit_logs WHERE action IN ('files.limits_changed', 'files.check_requested') AND actor_kind = 'operator'`); n != 2 {
		t.Errorf("%d audit entries", n)
	}
	tenants, err := s.List(t.Context())
	if err != nil || len(tenants) != 1 || tenants[0].Quota != 5<<30 {
		t.Errorf("%+v, %v", tenants, err)
	}
}

func TestReread(t *testing.T) {
	db, _, s := setup(t)
	acme, other := db.AddTenant(t, "acme").String(), db.AddTenant(t, "other").String()
	for _, id := range []string{acme, other} {
		for _, stmt := range []string{
			`INSERT INTO users (id, tenant_id, email) VALUES ($1, $1, 'a@example.org')`,
			`INSERT INTO file_platforms (id, tenant_id, endpoint, space_id) VALUES ($1, $1, 'http://files', $1::uuid::text)`,
			`WITH d AS (INSERT INTO documents (id, tenant_id, number, title, classification, owner_id, created_by) VALUES ($1, $1, '1', 't', 'internal', $1, $1)),
				f AS (INSERT INTO files (id, tenant_id, platform_id, external_id, size, sha256, media_type) SELECT gen_random_uuid(), $1, $1, concat($1::uuid, n), 1, sha256('x'), 't' FROM generate_series(1, 3) n RETURNING id, right(external_id, 1)::int AS n)
				INSERT INTO document_versions (tenant_id, document_id, number, file_id, name, created_by) SELECT $1, $1, n, id, 'n', $1 FROM f`,
			`UPDATE file_texts x SET state = CASE v.number WHEN 1 THEN 'read' ELSE 'failed' END, problem = 'CANNOT_BE_READ', attempts = 3, finished_at = now(), next_try_at = 'infinity'
				FROM document_versions v WHERE v.file_id = x.file_id AND x.tenant_id = $1`,
		} {
			db.Exec(t, stmt, id)
		}
	}
	if _, err := s.Reread(t.Context(), "nobody"); err == nil {
		t.Error("there is no such tenant")
	}
	if n, err := s.Reread(t.Context(), "acme"); err != nil || n != 2 {
		t.Error(n, err)
	}
	if n := db.Count(t, `SELECT count(*) FROM file_texts WHERE tenant_id = $1 AND state = 'waiting' AND attempts = 0 AND next_try_at <= now()`, acme); n != 2 {
		t.Errorf("%d files will be read again", n)
	}
	if n := db.Count(t, `SELECT count(*) FROM file_texts WHERE state = 'failed' AND tenant_id = $1`, other); n != 2 {
		t.Error("files of another tenant changed")
	}
	if n := db.Count(t, `SELECT count(*) FROM audit_logs WHERE action = 'files.reread_requested' AND actor_kind = 'operator' AND details->>'files' = '2' AND tenant_id = $1`, acme); n != 1 {
		t.Errorf("%d audit entries", n)
	}
}

func TestReindex(t *testing.T) {
	db, _, s := setup(t)
	id := db.AddTenant(t, "acme").String()
	if err := s.Reindex(t.Context(), "nobody"); err == nil {
		t.Error("there is no such tenant")
	}
	for range 2 {
		if err := s.Reindex(t.Context(), "acme"); err != nil {
			t.Fatal(err)
		}
		if n := db.Count(t, `SELECT count(*) FROM search_checks WHERE tenant_id = $1 AND format = 0 AND due_at <= now()`, id); n != 1 {
			t.Error("the worker will not do it")
		}
		db.Exec(t, `UPDATE search_checks SET format = 1, due_at = now() + interval '1 hour'`)
	}
	if n := db.Count(t, `SELECT count(*) FROM audit_logs WHERE action = 'search.reindex_requested' AND actor_kind = 'operator'`); n != 2 {
		t.Errorf("%d audit entries", n)
	}
}

func TestConfirmDestroyed(t *testing.T) {
	db, _, s := setup(t)
	acme, other := db.AddTenant(t, "acme").String(), db.AddTenant(t, "other").String()
	for _, id := range []string{acme, other} {
		for _, stmt := range []string{
			`INSERT INTO users (id, tenant_id, email) VALUES ($1, $1, 'a@example.org')`,
			`INSERT INTO file_platforms (id, tenant_id, endpoint, space_id) VALUES ($1, $1, 'http://files', $1::uuid::text)`,
			`INSERT INTO files (id, tenant_id, platform_id, external_id, size, sha256, media_type) VALUES ($1, $1, $1, $1::uuid::text, 1, sha256('x'), 't')`,
			`INSERT INTO uploads (id, tenant_id, user_id, idempotency_key, name, size, state, file_id) VALUES ($1, $1, $1, 'k', 'n', 1, 'stored', $1)`,
			`INSERT INTO destruction_requests (id, tenant_id, reason, requested_by) VALUES ($1, $1, 'r', $1)`,
			`INSERT INTO destruction_items (tenant_id, request_id, document_id, number, title, added_at) VALUES ($1, $1, $1, '1', 't', now())`,
			`INSERT INTO file_destructions (tenant_id, file_id, request_id, document_id) VALUES ($1, $1, $1, $1)`,
		} {
			db.Exec(t, stmt, id)
		}
	}
	try := func(slug, file string) bool { return s.ConfirmDestroyed(t.Context(), slug, file) == nil }
	if try("acme", acme) {
		t.Error("the worker has not even tried it")
	}
	db.Exec(t, `UPDATE file_destructions SET next_try_at = 'infinity'`)
	if try("acme", other) || try("nobody", acme) || try("acme", "x") || try("acme", "") {
		t.Error("a wrong file was accepted")
	}
	if err := s.ConfirmDestroyed(t.Context(), "acme", acme); err != nil {
		t.Fatal(err)
	}
	if try("acme", acme) {
		t.Error("confirmed twice")
	}
	if n := db.Count(t, `SELECT count(*) FROM files WHERE tenant_id = $1`, other); n != 1 || db.Count(t, `SELECT count(*) FROM files`) != 1 {
		t.Error("the wrong files were forgotten")
	}
	if n := db.Count(t, `SELECT count(*) FROM audit_logs WHERE action = 'file.destruction_confirmed' AND actor_kind = 'operator' AND tenant_id = $1`, acme); n != 1 {
		t.Errorf("%d audit entries", n)
	}
}
