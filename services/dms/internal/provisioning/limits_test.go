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
