package tenants_test

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"uuid"
)

func (b *browser) plan(name string, quota, largest int, people any) string {
	b.t.Helper()
	b.want(201, "POST", "/plans", fmt.Sprintf(`{"name":%q,"quota_gb":%d,"max_file_mb":%d,"most_people":%v}`, name, quota, largest, people))
	var id string
	if err := b.db.Owner.QueryRow(`SELECT id::text FROM plans WHERE name = $1`, name).Scan(&id); err != nil {
		b.t.Fatal(err)
	}
	return id
}

func limitsOf(t map[string]any) string {
	return fmt.Sprint(t["quota_gb"], t["max_file_mb"], t["most_people"])
}

func TestLimits(t *testing.T) {
	s := start(t)
	s.operator()
	acme, globex := s.customer("acme"), s.customer("globex")
	b := s.browser()
	b.login("olga")
	limits := func(quota, largest, people any) string {
		return fmt.Sprintf(`{"quota_gb":%v,"max_file_mb":%v,"most_people":%v}`, quota, largest, people)
	}
	path := "/tenants/" + acme + "/limits"
	for _, body := range []string{limits(-1, 1, "null"), limits(1, 0, "null"), limits(1, 1025, "null"), limits(1<<20+1, 1, "null"), limits(1.5, 1, "null"), limits(1, 1, 0), limits(1, 1, -1), limits(1, 1, 1_000_001), `{}`, `{"quota_gb":0}`, `{"status":"active"}`} {
		b.want(400, "PUT", path, body)
	}
	b.want(404, "PUT", "/tenants/"+uuid.NewV7().String()+"/limits", limits(1, 1, 1))
	for range 2 { // the second time changes nothing
		if got := b.want(200, "PUT", path, limits(25, 100, 7)); limitsOf(got) != "25 100 7" {
			t.Errorf("limits: %v", got)
		}
	}
	if s.logged("files.limits_changed") != 1 || s.db.Count(t, `SELECT count(*) FROM file_platforms WHERE quota = 25::bigint << 30`) != 1 || s.db.Count(t, `SELECT count(*) FROM tenants WHERE most_people = 7`) != 1 {
		t.Error("not exactly one tenant and one entry changed")
	}
	if s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action = 'files.limits_changed' AND details = '{"quota_gb": 25, "max_file_mb": 100, "most_people": 7}'`) != 1 {
		t.Error("the log of the tenant is wrong")
	}
	if got := b.want(200, "PUT", path, limits(25, 100, "null")); limitsOf(got) != "25 100 <nil>" {
		t.Errorf("without a limit for people: %v", got)
	}

	// Without files they wait for the storage.
	s.db.Exec(t, `DELETE FROM file_platforms WHERE tenant_id = $1`, globex)
	if got := b.want(200, "GET", "/tenants/"+globex, ""); got["quota_gb"] != nil || got["connected"] != false {
		t.Errorf("without files: %v", got)
	}
	if got := b.want(200, "PUT", "/tenants/"+globex+"/limits", limits(3, 4, 5)); limitsOf(got) != "3 4 5" || got["connected"] != false {
		t.Errorf("without files: %v", got)
	}
}

func TestPlans(t *testing.T) {
	s := start(t)
	s.operator()
	acme, globex, initech := s.customer("acme"), s.customer("globex"), s.customer("initech")
	b := s.browser()
	b.login("olga")
	for _, body := range []string{`{}`, `{"name":" ","quota_gb":1,"max_file_mb":1}`, `{"name":"A\nB","quota_gb":1,"max_file_mb":1}`, `{"name":"` + strings.Repeat("x", 101) + `","quota_gb":1,"max_file_mb":1}`, `{"name":"x","quota_gb":1}`, `{"name":"x","quota_gb":1,"max_file_mb":1,"most_people":0}`} {
		b.want(400, "POST", "/plans", body)
	}
	small, large := b.plan("Small", 10, 100, 5), b.plan("Large", 500, 1024, "null")
	b.want(409, "POST", "/plans", `{"name":" small ","quota_gb":1,"max_file_mb":1}`)

	subscribe := func(status int, tenant, body string) map[string]any {
		t.Helper()
		return b.want(status, "PUT", "/tenants/"+tenant+"/subscription", body)
	}
	with := func(plan, more string) string { return `{"plan_id":"` + plan + `"` + more + `}` }
	for _, body := range []string{with("x", ""), with(uuid.NewV7().String(), ""), with(small, `,"ends_on":"2027-02-30"`), with(small, `,"ends_on":"soon"`), with(small, `,"ends_on":""`), with(small, `,"reference":"`+strings.Repeat("x", 101)+`"`), with(small, `,"reference":"a\u0000"`)} {
		subscribe(400, acme, body)
	}
	subscribe(404, uuid.NewV7().String(), with(small, ""))
	if s.logged("tenant.subscription_changed") != 0 {
		t.Error("a refused change is in the log")
	}
	for range 2 { // the second time changes nothing
		got := subscribe(200, acme, with(small, `,"ends_on":"2027-03-31","reference":" C-1 "`))
		sub, _ := got["subscription"].(map[string]any)
		if limitsOf(got) != "10 100 5" || sub["plan_name"] != "Small" || sub["ends_on"] != "2027-03-31" || sub["reference"] != "C-1" || sub["own_limits"] != false {
			t.Errorf("with a plan: %v", got)
		}
	}
	if s.logged("tenant.subscription_changed") != 1 || s.logged("files.limits_changed") != 1 {
		t.Error("not one entry for each change")
	}
	// The tenant learns which plan it has, but not the notes of the operators.
	if s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action = 'tenant.subscription_changed' AND tenant_id = $1 AND details = '{"plan": "Small"}'`, acme) != 1 {
		t.Error("the log of the tenant is wrong")
	}
	subscribe(200, globex, with(small, ""))
	// Its own limits stay, whatever happens to the plan.
	if got := b.want(200, "PUT", "/tenants/"+globex+"/limits", `{"quota_gb":11,"max_file_mb":100,"most_people":5}`); got["subscription"].(map[string]any)["own_limits"] != true {
		t.Errorf("own limits: %v", got)
	}

	change := func(status int, body string) map[string]any {
		t.Helper()
		return b.want(status, "PUT", "/plans/"+small, body)
	}
	change(400, `{"name":"Small","quota_gb":-1,"max_file_mb":1,"offered":true}`)
	change(409, `{"name":"LARGE","quota_gb":1,"max_file_mb":1,"offered":true}`)
	b.want(404, "PUT", "/plans/"+uuid.NewV7().String(), `{"name":"x","quota_gb":1,"max_file_mb":1,"offered":true}`)
	plans := change(200, `{"name":"Mini","quota_gb":20,"max_file_mb":200,"most_people":6,"offered":false}`)["plans"].([]any)
	if p := plans[1].(map[string]any); len(plans) != 2 || p["name"] != "Mini" || p["offered"] != false || p["tenants"] != 2.0 || p["follow"] != 1.0 {
		t.Errorf("plans: %v", plans)
	}
	for tenant, want := range map[string]string{acme: "20 200 6", globex: "11 100 5", initech: "10 1024 <nil>"} {
		if got := limitsOf(b.want(200, "GET", "/tenants/"+tenant, "")); got != want {
			t.Errorf("limits %s, want %s", got, want)
		}
	}
	if s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action = 'files.limits_changed' AND details @> '{"quota_gb": 20}' AND tenant_id = $1`, acme) != 1 || s.logged("plan.changed") != 1 || s.logged("files.limits_changed") != 4 {
		t.Error("the logs are wrong")
	}

	// Nobody else gets it; who has it can keep it and go back to its limits.
	subscribe(409, initech, with(small, ""))
	if got := subscribe(200, globex, with(small, "")); limitsOf(got) != "20 200 6" {
		t.Errorf("back to the plan: %v", got)
	}
	if got := subscribe(200, globex, with(large, `,"own_limits":true`)); limitsOf(got) != "20 200 6" || got["subscription"].(map[string]any)["plan_name"] != "Large" {
		t.Errorf("another plan with the old limits: %v", got)
	}
	names := []string{}
	for _, x := range b.want(200, "GET", "/tenants?plan="+large, "")["tenants"].([]any) {
		names = append(names, x.(map[string]any)["slug"].(string))
	}
	if fmt.Sprint(names) != "[globex]" {
		t.Errorf("with this plan: %v", names)
	}
	b.want(400, "GET", "/tenants?plan=x", "")
	if got := subscribe(200, acme, `{"plan_id":null}`); got["subscription"] != nil || limitsOf(got) != "20 200 6" {
		t.Errorf("without a plan: %v", got)
	}

	// A new tenant with a plan.
	order := func(more string) string {
		return `{"slug":"new","name":"New","admin_email":"a@new.example",` + more + `}`
	}
	b.want(400, "POST", "/tenants", order(`"plan_id":"`+large+`","quota_gb":1,"max_file_mb":1`))
	b.want(409, "POST", "/tenants", order(`"plan_id":"`+small+`"`))
	entries := s.logged("files.limits_changed")
	got := b.want(201, "POST", "/tenants", order(`"plan_id":"`+large+`"`))
	if limitsOf(got) != "500 1024 <nil>" || got["subscription"].(map[string]any)["plan_name"] != "Large" || s.logged("files.limits_changed") != entries {
		t.Errorf("ordered with a plan: %v", got)
	}
}

// While a plan changes, tenants begin and stop to follow it. In the end everybody who follows it
// has its limits.
func TestPlansAtTheSameTime(t *testing.T) {
	s := start(t)
	s.operator()
	b := s.browser()
	b.login("olga")
	plan := b.plan("Busy", 1, 1, 1)
	var ids []string
	for i := range 4 {
		ids = append(ids, s.customer(fmt.Sprintf("t%d", i)))
	}
	var wg sync.WaitGroup
	do := func(method, path, body string) {
		c := s.browser()
		for name, cookie := range b.cookies {
			c.cookies[name] = cookie
		}
		if w := c.do(method, home, "/api/v1/platform"+path, body); w.Code != 200 {
			t.Errorf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
	}
	for n := range 6 {
		wg.Go(func() {
			do("PUT", "/plans/"+plan, fmt.Sprintf(`{"name":"Busy","quota_gb":%d,"max_file_mb":1,"offered":true}`, 10+n))
		})
		for i, id := range ids {
			wg.Go(func() {
				if (n+i)%3 == 0 {
					do("PUT", "/tenants/"+id+"/limits", fmt.Sprintf(`{"quota_gb":%d,"max_file_mb":2}`, 100+n))
				} else {
					do("PUT", "/tenants/"+id+"/subscription", `{"plan_id":"`+plan+`"}`)
				}
			})
		}
	}
	wg.Wait()
	if s.db.Count(t, `SELECT count(*) FROM tenant_subscriptions s JOIN file_platforms f USING (tenant_id) JOIN plans p ON p.id = s.plan_id
		WHERE CASE WHEN s.own_limits THEN f.quota >> 30 < 100 ELSE f.quota >> 30 <> p.quota_gb OR f.max_file_size >> 20 <> 1 END`) != 0 {
		t.Error("a tenant has limits that are neither its own nor those of the plan")
	}
}

func TestUsage(t *testing.T) {
	s := start(t)
	s.operator()
	acme, globex := s.customer("acme"), s.customer("globex")
	b := s.browser()
	b.login("olga")
	plan := b.plan("=Plan", 1, 1, "null")
	s.db.Exec(t, `INSERT INTO tenant_usage_daily (tenant_id, day, stored, files, people, plan_id) VALUES
		($1, (now() AT TIME ZONE 'UTC')::date, 10, 1, 2, NULL), ($1, (now() AT TIME ZONE 'UTC')::date - 2, 30, 3, 4, NULL), ($1, (now() AT TIME ZONE 'UTC')::date - 9, 1, 1, 1, NULL),
		($2, (now() AT TIME ZONE 'UTC')::date, 100, 5, 6, NULL), ($1, '2024-02-01', 10, 1, 9, $3), ($1, '2024-02-29', 21, 1, 3, NULL), ($1, '2024-03-01', 5000, 1, 1, NULL), ($2, '2024-02-02', 7, 1, 1, NULL)`, acme, globex, plan)
	days := func(query string) (out string) {
		t.Helper()
		for _, x := range b.want(200, "GET", "/usage/days?"+query, "")["days"].([]any) {
			d := x.(map[string]any)
			out += fmt.Sprint(d["stored"], " ", d["files"], " ", d["people"], " ", d["tenants"], ";")
		}
		return out
	}
	for query, want := range map[string]string{"days=9": "30 3 4 1;110 6 8 2;", "days=1&tenant=" + acme: "10 1 2 1;", "days=10&tenant=" + acme: "1 1 1 1;30 3 4 1;10 1 2 1;", "days=9&tenant=" + uuid.NewV7().String(): ""} {
		if got := days(query); got != want {
			t.Errorf("%s: %q, want %q", query, got, want)
		}
	}
	for _, query := range []string{"", "days=0", "days=367", "days=x", "days=1&tenant=x"} {
		b.want(400, "GET", "/usage/days?"+query, "")
	}

	got := b.want(200, "GET", "/usage/month?month=2024-02&limit=1", "")
	first := got["tenants"].([]any)[0].(map[string]any)
	if first["slug"] != "acme" || fmt.Sprint(first["plans"], first["days"], first["stored_average"], first["stored_most"], first["people_most"]) != "[=Plan] 2 16 21 9" {
		t.Errorf("February: %v", first)
	}
	rest := b.want(200, "GET", "/usage/month?month=2024-02&cursor="+got["next_cursor"].(string), "")
	if x := rest["tenants"].([]any); len(x) != 1 || x[0].(map[string]any)["slug"] != "globex" || rest["next_cursor"] != nil {
		t.Errorf("second page: %v", rest)
	}
	for _, path := range []string{"month", "export"} {
		for _, month := range []string{"", "2024", "2024-13", "x"} {
			b.want(400, "GET", "/usage/"+path+"?month="+month, "")
		}
	}
	w := b.do("GET", home, "/api/v1/platform/usage/export?month=2024-02", "")
	want := "\ufeffday_utc,short_name,name,reference,plan,stored_bytes,files,people\n2024-02-01,acme,acme,,'=Plan,10,1,9\n2024-02-29,acme,acme,,,21,1,3\n2024-02-02,globex,globex,,,7,1,1\n"
	if w.Code != 200 || w.Body.String() != want || !strings.Contains(w.Header().Get("Content-Disposition"), `"usage-2024-02.csv"`) {
		t.Errorf("table: %d %s", w.Code, w.Body)
	}
	if s.logged("usage.exported") != 1 {
		t.Error("the export is not in the log")
	}
}

func TestOverview(t *testing.T) {
	s := start(t)
	s.operator()
	b := s.browser()
	b.login("olga")
	if got := b.want(200, "GET", "/overview", ""); got["active"] != 0.0 || got["stored"] != 0.0 || len(got["notices"].([]any)) != 0 {
		t.Errorf("nobody yet: %v", got)
	}
	ids := map[string]string{}
	for _, slug := range []string{"almost", "calm", "ended", "ending", "full", "last-day", "people", "sleeps"} {
		ids[slug] = s.customer(slug)
		s.db.Exec(t, `INSERT INTO storage_usage VALUES ($1, 1, 1::bigint << 30)`, ids[slug])
	}
	plan := b.plan("P", 1, 1, "null")
	for slug, days := range map[string]int{"ended": -1, "last-day": 0, "ending": 30, "calm": 31, "sleeps": -5} {
		s.db.Exec(t, `INSERT INTO tenant_subscriptions (tenant_id, plan_id, ends_on) VALUES ($1, $2, (now() AT TIME ZONE 'UTC')::date + $3::integer)`, ids[slug], plan, days)
	}
	s.db.Exec(t, `UPDATE storage_usage SET bytes = (10::bigint << 30) * 9 / 10 WHERE tenant_id = $1`, ids["almost"])
	s.db.Exec(t, `UPDATE storage_usage SET bytes = 10::bigint << 30 WHERE tenant_id = ANY ($1::uuid[])`, "{"+ids["full"]+","+ids["sleeps"]+"}")
	s.db.Exec(t, `UPDATE tenants SET status = 'suspended' WHERE slug = 'sleeps'`)
	s.db.Exec(t, `UPDATE tenants SET most_people = 5 WHERE slug IN ('people', 'calm')`)
	s.db.Exec(t, `INSERT INTO tenant_usage_daily (tenant_id, day, stored, files, people) VALUES ($1, '2024-01-02', 1, 1, 5), ($2, '2024-01-01', 1, 1, 5), ($2, '2024-01-02', 1, 1, 4)`, ids["people"], ids["calm"])
	s.db.Exec(t, `INSERT INTO platform_problems (tenant_id, kind, count, since) VALUES ($1, 'text_failed', 3, now())`, ids["calm"])
	got := b.want(200, "GET", "/overview", "")
	var notices string
	for _, x := range got["notices"].([]any) {
		n := x.(map[string]any)
		notices += fmt.Sprint(n["tenant_name"], "=", n["kind"], n["ends_on"] != nil, " ")
	}
	if notices != "full=storage_fullfalse ended=subscription_endedtrue almost=storage_almost_fullfalse people=people_fullfalse last-day=subscription_endingtrue ending=subscription_endingtrue " || got["notices_total"] != 6.0 {
		t.Errorf("notices: %s", notices)
	}
	if fmt.Sprint(got["active"], got["suspended"], got["provisioning"], got["quota_gb"], got["people"], got["problems"], got["programs_down"]) != "7 1 0 80 9 1 4" {
		t.Errorf("overview: %v", got)
	}
}
