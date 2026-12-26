package provisioning_test

import "testing"

func TestLimits(t *testing.T) {
	db, _, s := setup(t)
	id := db.AddTenant(t, "acme").String()
	if err := s.SetLimits(t.Context(), "nobody", 5, 100); err == nil {
		t.Error("there is no such tenant")
	}
	// For the time when it gets its storage.
	if err := s.SetLimits(t.Context(), "acme", 7, 70); err != nil || db.Count(t, `SELECT count(*) FROM tenant_setups WHERE todo = '{}' AND quota_gb = 7 AND max_file_mb = 70`) != 1 {
		t.Errorf("before it has files: %v", err)
	}
	db.Exec(t, `UPDATE tenants SET most_people = 9`)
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
	if n := db.Count(t, `SELECT count(*) FROM audit_logs WHERE action IN ('files.limits_changed', 'files.check_requested') AND actor_kind = 'operator'`); n != 3 || db.Count(t, `SELECT count(*) FROM tenants WHERE most_people = 9`) != 1 {
		t.Errorf("%d audit entries", n)
	}
	tenants, err := s.List(t.Context())
	if err != nil || len(tenants) != 1 || tenants[0].Quota != 5<<30 {
		t.Errorf("%+v, %v", tenants, err)
	}
}

func TestSubscribeAndUsage(t *testing.T) {
	db, _, s := setup(t)
	acme, other := db.AddTenant(t, "acme").String(), db.AddTenant(t, "other").String()
	db.Exec(t, `INSERT INTO plans (id, name, quota_gb, max_file_mb, most_people) VALUES ($1, 'Basic', 20, 30, 40)`, acme)
	if plans, err := s.Plans(t.Context()); err != nil || len(plans) != 1 || plans[0].Name != "Basic" || *plans[0].MostPeople != 40 {
		t.Errorf("plans: %+v, %v", plans, err)
	}
	for _, wrong := range [][3]string{{"nobody", "Basic", ""}, {"acme", "Gold", ""}, {"acme", "Basic", "tomorrow"}, {"acme", "Basic", "2027-02-30"}} {
		if s.Subscribe(t.Context(), wrong[0], wrong[1], wrong[2]) == nil {
			t.Errorf("%v was accepted", wrong)
		}
	}
	has := func(what string) bool {
		return db.Count(t, `SELECT count(*) FROM tenant_subscriptions WHERE tenant_id = $1 AND `+what, acme) == 1
	}
	if err := s.Subscribe(t.Context(), "acme", "basic", "2027-03-31"); err != nil || !has(`ends_on = '2027-03-31' AND NOT own_limits`) || db.Count(t, `SELECT count(*) FROM tenants WHERE most_people = 40 AND slug = 'acme'`) != 1 {
		t.Errorf("with a plan: %v", err)
	}
	// A longer time keeps what was agreed with this customer.
	db.Exec(t, `UPDATE tenant_subscriptions SET reference = '=C-7', own_limits = true`)
	if err := s.Subscribe(t.Context(), "acme", "Basic", ""); err != nil || !has(`ends_on IS NULL AND own_limits AND reference = '=C-7'`) {
		t.Errorf("without an end: %v", err)
	}

	// The highest of the day counts. Who is disabled does not.
	db.Exec(t, `INSERT INTO users (id, tenant_id, email, status) SELECT gen_random_uuid(), $1, n || '@example.org', (ARRAY['invited', 'active', 'disabled'])[n] FROM generate_series(1, 3) n`, acme)
	db.Exec(t, `INSERT INTO tenants (id, slug, name) VALUES (gen_random_uuid(), 'new', 'New')`)
	db.Exec(t, `INSERT INTO storage_usage VALUES ($1, 5, 500)`, acme)
	note := func(want string) {
		t.Helper()
		for range 2 {
			if err := s.NoteUsage(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		if db.Count(t, `SELECT count(*) FROM tenant_usage_daily WHERE day = (now() AT TIME ZONE 'UTC')::date AND tenant_id = $1 AND `+want, acme) != 1 || db.Count(t, `SELECT count(*) FROM tenant_usage_daily`) != 2 {
			t.Errorf("not %s", want)
		}
	}
	note(`(stored, files, people, plan_id) = (500, 5, 2, tenant_id)`)
	db.Exec(t, `UPDATE storage_usage SET files = 9, bytes = 100 WHERE tenant_id = $1`, acme)
	db.Exec(t, `UPDATE users SET status = 'disabled'`)
	if err := s.Subscribe(t.Context(), "acme", "", ""); err != nil || has("true") || db.Count(t, `SELECT count(*) FROM tenants WHERE most_people = 40`) != 1 {
		t.Errorf("without a plan its limits stay: %v", err)
	}
	note(`(stored, files, people) = (500, 9, 2) AND plan_id IS NULL`)

	db.Exec(t, `DELETE FROM tenant_usage_daily`)
	db.Exec(t, `INSERT INTO tenant_usage_daily (tenant_id, day, stored, files, people, plan_id) VALUES ($1, '2026-12-31', 1, 2, 3, $1), ($1, '2027-01-01', 4, 5, 6, NULL), ($2, '2026-12-01', 7, 8, 9, NULL)`, acme, other)
	db.Exec(t, `UPDATE tenants SET name = '=1+1, "x"' WHERE slug = 'other'`)
	table, err := s.Usage(t.Context(), "2026-12")
	if want := "day_utc,short_name,name,reference,plan,stored_bytes,files,people\n2026-12-31,acme,acme,,Basic,1,2,3\n2026-12-01,other,\"'=1+1, \"\"x\"\"\",,,7,8,9\n"; err != nil || string(table) != want {
		t.Errorf("table: %v\n%s", err, table)
	}
	for _, month := range []string{"", "2026", "2026-13", "12-2026"} {
		if _, err := s.Usage(t.Context(), month); err == nil {
			t.Errorf("month %q", month)
		}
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

func TestAfterRestore(t *testing.T) {
	db, _, s := setup(t)
	id := db.AddTenant(t, "acme").String()
	db.AddTenant(t, "other")
	db.Exec(t, `INSERT INTO users (id, tenant_id, email) VALUES ($1, $1, 'a@example.org')`, id)
	db.Exec(t, `INSERT INTO sessions (id, tenant_id, user_id, token_hash, refresh_token, expires_at, next_check_at) VALUES ($1::uuid, $1::uuid, $1::uuid, sha256('x'), 'x', now() + interval '1 hour', now())`, id)
	db.Exec(t, `INSERT INTO file_platforms (id, tenant_id, endpoint, space_id) VALUES ($1, $1, 'http://files', 's')`, id)
	db.Exec(t, `INSERT INTO platform_programs (program, instance, status, services) VALUES ('api', 'old', 'ok', '{}')`)
	var chain string
	if err := db.Owner.QueryRow(`SELECT chain FROM audit_state`).Scan(&chain); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if n, err := s.AfterRestore(t.Context(), nil); err != nil || n != 0 {
			t.Fatal(n, err)
		}
	}
	if n := db.Count(t, `SELECT count(*) FROM sessions`); n != 0 {
		t.Error("somebody is still signed in")
	}
	if n := db.Count(t, `SELECT count(*) FROM platform_programs`); n != 0 {
		t.Error("the programs of the old server are still shown")
	}
	if n := db.Count(t, `SELECT count(*) FROM search_checks WHERE format = 0 AND due_at <= now()`); n != 2 {
		t.Errorf("%d indexes will be written", n)
	}
	if n := db.Count(t, `SELECT count(*) FROM platform_logs WHERE action = 'backup.restored'`); n != 2 {
		t.Errorf("%d entries", n)
	}
	if n := db.Count(t, `SELECT count(*) FROM audit_state WHERE chain::text = $1`, chain); n != 0 {
		t.Error("the copies of the seals would not fit")
	}
	// Nothing can be compared before OpenCloud runs again.
	if n := db.Count(t, `SELECT count(*) FROM file_platforms WHERE check_due_at > now()`); n != 1 {
		t.Error("the files are compared too early")
	}
	if n, err := s.CheckAll(t.Context()); err != nil || n != 1 || db.Count(t, `SELECT count(*) FROM file_platforms WHERE check_due_at <= now()`) != 1 {
		t.Error(n, err)
	}
}

func TestAcceptLog(t *testing.T) {
	db, _, s := setup(t)
	if n, err := s.AcceptLog(t.Context(), "nothing"); err != nil || n != 0 {
		t.Error(n, err)
	}
	db.Exec(t, `INSERT INTO audit_findings (seal, problem, found) VALUES (1, 'entries', 'x')`)
	if _, err := s.AcceptLog(t.Context(), " "); err == nil {
		t.Error("accepted without a reason")
	}
	if n, err := s.AcceptLog(t.Context(), "A test"); err != nil || n != 1 {
		t.Error(n, err)
	}
	if n := db.Count(t, `SELECT count(*) FROM platform_logs WHERE action = 'log.accepted' AND details->>'reason' = 'A test'`); n != 1 {
		t.Errorf("%d entries", n)
	}
}
