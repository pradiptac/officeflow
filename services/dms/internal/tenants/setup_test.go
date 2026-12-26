package tenants_test

import (
	"fmt"
	"iter"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"uuid"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/pradiptac/officeflow/services/dms/internal/tenants"
)

const order = `{"slug":"acme","name":" Acme & Söhne ","admin_email":"Boss@acme.example","quota_gb":20,"max_file_mb":100}`

func TestCreate(t *testing.T) {
	s := start(t)
	olga := s.operator()
	globex := s.customer("globex")
	b := s.browser()
	b.login("olga")
	with := func(old, now string) string { return strings.Replace(order, old, now, 1) }
	for _, body := range []string{`{}`, with("acme", ""), with("acme", "Acme"), with("acme", "-a"), with("acme", "a.b"), with(`"acme"`, `"`+strings.Repeat("a", 64)+`"`), with(`"acme"`, `"platform"`), with(`"acme"`, `"master"`),
		with(" Acme & Söhne ", "  "), with("Acme", strings.Repeat("x", 201)), with("Acme", `A\nB`), with("Boss@", ""), with("Boss@acme.example", "Boss <a@b.example>"),
		with("20", "-1"), with("20", "1048577"), with("100", "0"), with("100", "1025"), with("20", `20,"status":"active"`)} {
		b.want(400, "POST", "/tenants", body)
	}
	b.want(409, "POST", "/tenants", with("acme", "globex"))
	if s.db.Count(t, `SELECT count(*) FROM tenants`) != 1 || s.logged("tenant.created") != 0 {
		t.Error("a refused order left something")
	}
	got := b.want(201, "POST", "/tenants", order)
	id, _ := got["id"].(string)
	setup, _ := got["setup"].(map[string]any)
	if got["name"] != "Acme & Söhne" || got["status"] != "provisioning" || got["address"] != "https://acme.dms.example" || got["quota_gb"] != 20.0 || got["connected"] != false ||
		fmt.Sprint(setup["todo"]) != "[login storage administrator]" || setup["admin_email"] != "boss@acme.example" || setup["stopped"] != false {
		t.Errorf("ordered: %v", got)
	}
	b.want(409, "POST", "/tenants", order)
	if s.db.Count(t, `SELECT count(*) FROM platform_logs WHERE action = 'tenant.created' AND operator_id = $1 AND tenant_id = $2`, olga, id) != 1 {
		t.Error("not in the log")
	}
	if other := b.want(200, "GET", "/tenants/"+globex, ""); other["setup"] != nil {
		t.Errorf("made at the command line: %v", other)
	}

	path := "/tenants/" + id
	b.want(409, "POST", path+"/invitation", "")
	b.want(400, "POST", path+"/setup/continue", `{"admin_email":"x"}`)
	if got := b.want(200, "POST", path+"/setup/stop", "")["setup"].(map[string]any); got["stopped"] != true {
		t.Errorf("stopped: %v", got)
	}
	b.want(409, "POST", path+"/setup/stop", "")
	s.db.Exec(t, `UPDATE tenant_setups SET attempts = 4, problem = 'p', next_try_at = now() + interval '1 hour'`)
	if got := b.want(200, "POST", path+"/setup/continue", `{"admin_email":"new@acme.example"}`)["setup"].(map[string]any); got["stopped"] != false || got["admin_email"] != "new@acme.example" || got["attempts"] != 0.0 || got["problem"] != "" {
		t.Errorf("continued: %v", got)
	}
	if s.db.Count(t, `SELECT count(*) FROM tenant_setups WHERE changes = 2 AND next_try_at <= now()`) != 1 {
		t.Error("the provisioner would not notice the correction")
	}
	for _, p := range []string{"/tenants/" + globex, "/tenants/" + uuid.NewV7().String()} {
		status := map[bool]int{true: 409, false: 404}[p == "/tenants/"+globex]
		b.want(status, "POST", p+"/setup/stop", "")
		b.want(status, "POST", p+"/setup/continue", `{}`)
		b.want(status, "POST", p+"/invitation", "")
	}

	// Once the first administrator was added, nobody can take this place.
	s.db.Exec(t, `UPDATE tenants SET status = 'active' WHERE slug = 'acme'`)
	s.db.Exec(t, `UPDATE tenant_setups SET todo = '{invitation}'`)
	b.want(409, "POST", path+"/setup/continue", `{"admin_email":"thief@evil.example"}`)
	b.want(409, "POST", path+"/setup/stop", "")
	b.want(200, "POST", path+"/setup/continue", `{}`)
	s.db.Exec(t, `UPDATE tenant_setups SET todo = '{}'`)
	b.want(409, "POST", path+"/setup/continue", `{}`)
	if got := b.want(200, "POST", path+"/invitation", "")["setup"].(map[string]any); fmt.Sprint(got["todo"]) != "[invitation]" || got["admin_email"] != "new@acme.example" {
		t.Errorf("invited again: %v", got)
	}
	for action, want := range map[string]int{"tenant.setup_stopped": 1, "tenant.setup_continued": 2, "tenant.invitation_repeated": 1} {
		if n := s.logged(action); n != want {
			t.Errorf("%s: %d entries, want %d", action, n, want)
		}
	}
	// No address of a person in the log that the tenant or other operators read.
	if s.db.Count(t, `SELECT count(*) FROM platform_logs WHERE details::text LIKE '%@%'`)+s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE details::text LIKE '%@%'`) != 0 {
		t.Error("addresses in the log")
	}
}

func TestRename(t *testing.T) {
	s := start(t)
	s.operator()
	acme, globex := s.customer("acme"), s.customer("globex")
	b := s.browser()
	b.login("olga")
	path := "/tenants/" + acme
	for _, body := range []string{`{}`, `{"name":""}`, `{"name":" "}`, `{"name":"x","quota_gb":1}`, `{"name":"x","slug":"y"}`} {
		b.want(400, "PATCH", path, body)
	}
	b.want(404, "PATCH", "/tenants/"+uuid.NewV7().String(), `{"name":"x"}`)
	for range 2 { // the second time nothing changes
		if got := b.want(200, "PATCH", path, `{"name":"Acme Group"}`); got["name"] != "Acme Group" || got["slug"] != "acme" || fmt.Sprint(got["setup"].(map[string]any)["todo"]) != "[login]" {
			t.Errorf("renamed: %v", got)
		}
	}
	if s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action = 'tenant.renamed' AND tenant_id = $1 AND details = '{"name": {"from": "acme", "to": "Acme Group"}}'`, acme) != 1 || s.logged("tenant.renamed") != 1 {
		t.Error("the log is wrong")
	}
	if s.db.Count(t, `SELECT count(*) FROM tenants WHERE id = $1 AND name = 'globex'`, globex) != 1 || s.db.Count(t, `SELECT count(*) FROM tenant_setups`) != 1 {
		t.Error("another tenant changed")
	}
	b.want(409, "POST", path+"/invitation", "") // the first administrator is not known
}

// numbers yields what a monitoring system gets.
func (s *system) numbers() iter.Seq[string] {
	base, _ := url.Parse("https://dms.example")
	registry := prometheus.NewPedanticRegistry()
	registry.MustRegister(tenants.Numbers{Service: tenants.New(s.db.As(s.t, "dms_platform", 1), base)})
	w := httptest.NewRecorder()
	promhttp.HandlerFor(registry, promhttp.HandlerOpts{}).ServeHTTP(w, httptest.NewRequestWithContext(s.t.Context(), "GET", "/", nil))
	if w.Code != 200 {
		s.t.Errorf("%d %s", w.Code, w.Body)
	}
	return strings.SplitSeq(w.Body.String(), "\n")
}

func TestHealth(t *testing.T) {
	s := start(t)
	s.operator()
	acme := s.customer("acme")
	b := s.browser()
	b.login("olga")
	s.db.Exec(t, `INSERT INTO platform_programs (program, instance, status, services, seen_at) VALUES
		('api', 'a', 'degraded', '{"solr": false, "postgres": true}', now()), ('api', 'b', 'ok', '{}', now() - interval '2 minutes'), ('worker', 'c', 'ok', '{}', now())`)
	s.db.Exec(t, `INSERT INTO platform_problems (tenant_id, kind, count, since) VALUES ($1, 'text_failed', 3, now() - interval '1 day'), ($1, 'check_late', 1, now())`, acme)
	got := b.want(200, "GET", "/health", "")
	var states []string
	for _, p := range got["programs"].([]any) {
		p := p.(map[string]any)
		states = append(states, fmt.Sprint(p["name"], p["instance"], "=", p["status"]))
	}
	if fmt.Sprint(states) != "[apia=degraded apib=silent workerc=ok provisioner=silent platform=silent]" {
		t.Errorf("programs: %v", states)
	}
	problems := got["problems"].([]any)
	if len(problems) != 2 || got["problems_total"] != 2.0 {
		t.Fatalf("problems: %v", problems)
	}
	if p := problems[1].(map[string]any); p["tenant_id"] != acme || p["kind"] != "text_failed" || p["count"] != 3.0 {
		t.Errorf("the older problem: %v", p)
	}

	// What they measured counts while they live. Then: queues, warnings, emails.
	s.db.Exec(t, `UPDATE platform_programs SET measures = '{"requests": 40, "failed": 2, "disk_used": 0.5}'`)
	s.db.Exec(t, `INSERT INTO platform_queues (queue, waiting, oldest) VALUES ('texts', 4, now()), ('pages', 0, NULL)`)
	s.db.Exec(t, `INSERT INTO platform_alerts (id, kind, program, tenant_id, facts, ended_at) VALUES (gen_random_uuid(), 'slow', 'api', NULL, '{"count": 20}', NULL), (gen_random_uuid(), 'slow', 'worker', NULL, '{}', now()), (gen_random_uuid(), 'check_late', '', $1, '{}', NULL), (gen_random_uuid(), 'disk_full', '', NULL, '{}', NULL)`, acme)
	s.db.Exec(t, `UPDATE platform_alerts SET seen_at = now() - interval '3 minutes' WHERE kind = 'disk_full'`) // over, or nearly
	got = b.want(200, "GET", "/health", "")
	var numbers []any
	for _, p := range got["programs"].([]any)[:2] {
		numbers = append(numbers, p.(map[string]any)["measures"].(map[string]any)["requests"], p.(map[string]any)["measures"].(map[string]any)["failed"])
	}
	if fmt.Sprint(numbers) != "[40 2 0 0]" {
		t.Errorf("numbers: %v", numbers)
	}
	if q := got["queues"].([]any); len(q) != 2 || fmt.Sprint(q[0]) != "map[name:pages oldest:<nil> waiting:0]" || q[1].(map[string]any)["waiting"] != 4.0 {
		t.Errorf("queues: %v", q)
	}
	if w := got["warnings"].([]any); len(w) != 1 || w[0].(map[string]any)["kind"] != "slow" || fmt.Sprint(w[0].(map[string]any)["facts"]) != "map[count:20]" {
		t.Errorf("warnings: %v", w)
	}
	if n := b.want(200, "GET", "/overview", "")["warnings"]; n != 1.0 {
		t.Errorf("the overview has %v warnings", n)
	}
	if e := got["emails"].(map[string]any); fmt.Sprint(e) != "map[last_at:<nil> people:1 watching:false]" {
		t.Errorf("emails: %v", e)
	}
	s.db.Exec(t, `UPDATE platform_watch SET looked_at = now(), mailed_at = now()`)
	if e := b.want(200, "GET", "/health", "")["emails"].(map[string]any); e["watching"] != true || e["last_at"] == nil {
		t.Errorf("emails: %v", e)
	}
	found := map[string]string{}
	for m := range s.numbers() {
		name, value, _ := strings.Cut(m, " ")
		found[name] = value
	}
	for name, want := range map[string]string{`dms_tenants{status="active"}`: "1", `dms_problems{kind="text_failed"}`: "3", `dms_queue_waiting{queue="texts"}`: "4", `dms_queue_oldest_seconds{queue="pages"}`: "0", `dms_alerts{kind="slow"}`: "1",
		`dms_programs{name="api",status="silent"}`: "1", `dms_programs{name="api",status="degraded"}`: "1", "dms_stored_bytes": "0", "dms_quota_bytes": "", "dms_backup_age_seconds": "missing"} {
		value, there := found[name]
		if want == "missing" && there || want != "missing" && !there || want != "" && want != "missing" && value != want {
			t.Errorf("%s = %q, %t", name, value, there)
		}
	}
	for name := range found {
		if strings.Contains(name, "acme") {
			t.Errorf("%s names a customer", name)
		}
	}

	// Backups: none, fresh ones, old ones.
	for _, c := range []struct {
		change, want string
		late         bool
	}{
		{`SELECT 1`, "true true 0", true},
		{`INSERT INTO destruction_notes (noted_at) VALUES (now())`, "true false 0", true},
		{`INSERT INTO backups (id, begun_at, ended_at, files, bytes, new_bytes) VALUES ('20260101T000000Z', now() - interval '3 days', now() - interval '3 days', 1, 1, 1), ('20260102T000000Z', now() - interval '26 hours', now() - interval '25 hours', 7, 70, 1)`, "false false 7", false},
		{`UPDATE destruction_notes SET noted_at = now() - interval '2 hours'`, "false true 7", true},
		{`UPDATE backups SET begun_at = begun_at - interval '2 hours'`, "true true 7", true},
	} {
		s.db.Exec(t, c.change)
		b2 := b.want(200, "GET", "/health", "")["backups"].(map[string]any)
		if got := fmt.Sprint(b2["late"], b2["note_late"], b2["files"]); got != c.want || (b2["begun_at"] == nil) != (b2["files"] == 0.0) {
			t.Errorf("%s: %v", c.change, b2)
		}
		if got := b.want(200, "GET", "/overview", "")["backups_late"]; got != c.late {
			t.Errorf("%s: overview says %v", c.change, got)
		}
	}

	// The seals of the logs. The list of destroyed documents is two hours old here, so copies are expected.
	for _, c := range []struct {
		change        string
		changed, late bool
	}{
		{`UPDATE audit_state SET sealed_at = now()`, false, true}, // never copied
		{`INSERT INTO audit_copies (last_seal, copied_at) VALUES (0, now() - interval '3 hours')`, false, false},
		{`UPDATE audit_copies SET differs = true`, true, false},
		{`UPDATE audit_copies SET differs = false, copied_at = now() - interval '4 hours'`, false, true},
		{`UPDATE audit_copies SET copied_at = now()`, false, false},
		{`UPDATE audit_state SET sealed_at = now() - interval '20 minutes'`, false, true},
	} {
		s.db.Exec(t, c.change)
		l := b.want(200, "GET", "/health", "")["logs"].(map[string]any)
		if l["changed"] != c.changed || l["late"] != c.late || l["sealed_at"] == nil {
			t.Errorf("%s: %v", c.change, l)
		}
	}
}
