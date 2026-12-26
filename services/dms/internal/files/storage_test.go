package files_test

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/files"
)

func (p person) storage() obj {
	p.t.Helper()
	return p.want("200", p.request("GET", "/storage", nil))
}

func (p person) showStorage() {
	p.db.Exec(p.t, `INSERT INTO role_permissions (tenant_id, role_id, permission) VALUES ($1, $1, 'storage.view')`, p.tenant.String())
}

func (p person) limit(quota, largest int) {
	p.db.Exec(p.t, `UPDATE file_platforms SET quota = $2, max_file_size = $3 WHERE tenant_id = $1`, p.tenant.String(), quota, largest)
}

func TestQuota(t *testing.T) {
	s := start(t)
	p, other, w := s.tenant("acme"), s.tenant("other"), s.worker(quick)
	p.showStorage()
	p.limit(100, 60)
	p.want("413 FILE_TOO_LARGE", p.announce("a", "a", 61))
	first := p.want("201", p.announce("a", "a", 60))["id"].(string)
	p.want("409 QUOTA_EXCEEDED", p.announce("b", "b", 41))
	other.want("201", other.announce("b", "b", 41)) // has its own quota
	p.want("200", p.announce("a", "a", 60))         // is counted already
	second := p.want("201", p.announce("c", "c", 40))["id"].(string)
	p.want("409 QUOTA_EXCEEDED", p.announce("d", "d", 1))
	p.want("201", p.announce("e", "empty", 0))
	if got := p.storage(); got["uploading"] != 100.0 || got["stored"] != 0.0 {
		t.Errorf("reserved: %v", got)
	}

	p.want("202", p.content(first, strings.Repeat("x", 60)))
	s.run(w)
	if got := p.storage(); got["uploading"] != 40.0 || got["stored"] != 60.0 || got["files"] != 1.0 {
		t.Errorf("after storing: %v", got)
	}
	// An infected file fills the staging area, so it counts until it is deleted.
	p.want("202", p.content(second, "a virus"+strings.Repeat("x", 33)))
	s.run(w)
	if got := p.storage(); got["locked"] != 40.0 || got["uploading"] != 0.0 {
		t.Errorf("infected: %v", got)
	}
	p.want("409 QUOTA_EXCEEDED", p.announce("d", "d", 1))
	s.db.Exec(t, `UPDATE uploads SET updated_at = now() - interval '31 days' WHERE state = 'infected'`)
	w.Clean(t.Context())
	third := p.want("201", p.announce("d", "d", 40))["id"].(string)
	p.want("409 QUOTA_EXCEEDED", p.announce("f", "f", 1))
	// An upload that nobody finished gives its space back.
	s.db.Exec(t, `UPDATE uploads SET created_at = now() - interval '25 hours' WHERE id = $1`, third)
	w.Clean(t.Context())
	p.want("201", p.announce("f", "f", 40))

	p.limit(10, 60) // less than is stored: everything stays, nothing is added
	p.want("409 QUOTA_EXCEEDED", p.announce("g", "g", 1))
	if n := s.db.Count(t, `SELECT count(*) FROM storage_usage u JOIN (SELECT tenant_id, count(*) n, sum(size) b FROM files GROUP BY 1) f USING (tenant_id) WHERE u.files = f.n AND u.bytes = f.b`); n != 1 {
		t.Error("the counter differs from the files")
	}
	s.db.Exec(t, `UPDATE uploads SET state = 'failed', file_id = NULL WHERE state = 'stored'`)
	s.db.Exec(t, `DELETE FROM files`)
	if got := p.storage(); got["stored"] != 0.0 || got["files"] != 0.0 {
		t.Errorf("after deleting: %v", got)
	}
}

func TestQuotaWithManyUploadsAtOnce(t *testing.T) {
	s := start(t)
	p := s.tenant("acme")
	q := p.colleague("second")
	s.db.Exec(t, `INSERT INTO role_grants (id, tenant_id, role_id, user_id) VALUES ($1, $2, $2, $1)`, q.id.String(), p.tenant.String())
	p.limit(1000, 1000)
	// Every upload takes a moment to be saved, so that the others start meanwhile.
	s.db.Exec(t, `CREATE FUNCTION wait() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN PERFORM pg_sleep(0.02); RETURN NULL; END'`)
	s.db.Exec(t, `CREATE TRIGGER wait AFTER INSERT ON uploads FOR EACH ROW EXECUTE FUNCTION wait()`)
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() { []person{p, q}[i%2].send([]person{p, q}[i%2].announce(fmt.Sprint(i), "a", 90)) })
	}
	wg.Wait()
	if n := s.db.Count(t, `SELECT count(*) FROM uploads`); n != 11 {
		t.Errorf("%d uploads of 90 bytes fit into 1000", n)
	}
}

func TestStoragePageNeedsPermission(t *testing.T) {
	s := start(t)
	p := s.tenant("acme")
	p.want("403", p.request("GET", "/storage", nil))
	p.showStorage()
	if got := p.storage(); got["connected"] != true || got["check"] != nil || got["quota"] != float64(10<<30) || got["max_file_size"] != float64(maxSize) {
		t.Errorf("%v", got)
	}
	s.db.Exec(t, `DELETE FROM file_platforms`)
	if got := p.storage(); got["connected"] != false {
		t.Errorf("%v", got)
	}
}

// compare runs the daily check now.
func (p person) compare(w *files.Worker) {
	p.t.Helper()
	p.db.Exec(p.t, `UPDATE file_platforms SET check_due_at = now() WHERE tenant_id = $1`, p.tenant.String())
	if ran, err := w.Check(p.t.Context(), p.tenant); !ran || err != nil {
		p.t.Fatalf("check: %v %v", ran, err)
	}
}

// open lists the open differences like "missing 1, unknown 2".
func (p person) open() string {
	var out []string
	for _, kind := range []string{"missing", "changed", "unknown"} {
		if n := p.db.Count(p.t, `SELECT count(*) FROM storage_findings WHERE resolved_at IS NULL AND kind = $1 AND tenant_id = $2`, kind, p.tenant.String()); n > 0 {
			out = append(out, fmt.Sprint(kind, " ", n))
		}
	}
	return strings.Join(out, ", ")
}

var patient = files.Times{Lease: time.Minute, Attempt: time.Minute, Readable: 300 * time.Millisecond, Idle: 10 * time.Millisecond, FirstWait: time.Minute, Leftover: time.Hour, ReadBack: time.Minute}

func TestDailyCheckFindsDifferences(t *testing.T) {
	s := start(t)
	p, other, w := s.tenant("acme"), s.tenant("other"), s.worker(patient)
	p.showStorage()
	other.showStorage()
	for i := range 4 {
		p.upload(fmt.Sprintf("file %d.txt", i), fmt.Sprintf("content %d", i))
	}
	other.upload("o.txt", "content")
	s.run(w)
	p.compare(w)
	if got := p.open(); got != "" || s.db.Count(t, `SELECT compared FROM storage_checks`) != 4 {
		t.Fatalf("differences without a reason: %s", got)
	}
	if got := p.storage()["check"].(obj); got["complete"] != true {
		t.Errorf("%v", got)
	}
	if ran, _ := w.Check(t.Context(), p.tenant); ran {
		t.Error("the check runs again before it is due")
	}
	if due, err := s.db.As(t, "dms_worker", 1).TenantsDueForCheck(t.Context()); err != nil || len(due) != 1 || due[0] != other.tenant {
		t.Errorf("due: %v, %v", due, err)
	}

	// Somebody works on the storage behind our back.
	ids := map[string]string{} // by content
	for id, content := range s.oc.Files {
		ids[content] = id
	}
	s.oc.Trash[ids["content 0"]] = "content 0"
	delete(s.oc.Files, ids["content 0"])
	s.oc.Files[ids["content 1"]] = "longer than before"
	s.oc.Files[ids["content 2"]] = "content X" // same size, so only reading shows it
	var folder string
	for name := range s.oc.Folders {
		if strings.Contains(name, "acme") {
			folder = name
		}
	}
	s.oc.Names[folder+"/stranger"], s.oc.Files["stranger"] = "stranger", "x"
	s.oc.Names["/dav/spaces/space$acme/top"], s.oc.Files["top"] = "top", "x"

	p.compare(w)
	if got := p.open(); got != "missing 1, changed 1, unknown 2" {
		t.Errorf("first: %s", got)
	}
	s.db.Exec(t, `UPDATE file_verifications SET verified_at = now() - interval '31 days'`)
	p.compare(w)
	p.compare(w)
	if got := p.open(); got != "missing 1, changed 2, unknown 2" {
		t.Errorf("with reading: %s", got)
	}
	if len(s.oc.Files) != 6 || len(s.oc.Trash) != 1 {
		t.Error("the check changed something in OpenCloud")
	}
	if n := s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action LIKE 'storage.%'`); n != 5 {
		t.Errorf("%d audit entries for 5 differences", n)
	}
	page := p.storage()
	if page["damaged_total"] != 3.0 || len(page["damaged"].([]any)) != 3 || !strings.Contains(fmt.Sprint(page["damaged"]), "file 0.txt") {
		t.Errorf("page: %v", page)
	}
	if page := other.storage(); page["damaged_total"] != 0.0 || page["check"] != nil {
		t.Errorf("another tenant sees: %v", page)
	}

	// Everything is repaired by hand.
	for i := range 4 {
		content := fmt.Sprintf("content %d", i)
		s.oc.Files[ids[content]] = content
	}
	delete(s.oc.Files, "stranger")
	delete(s.oc.Files, "top")
	p.compare(w)
	if got := p.open(); got != "" || p.storage()["damaged_total"] != 0.0 {
		t.Errorf("after the repair: %s", got)
	}

	// A changed file is read in every check until it is right again, not only after 30 days.
	s.oc.Files[ids["content 3"]] = "longer than before"
	p.compare(w)
	if got := p.open(); got != "changed 1" {
		t.Errorf("changed again: %s", got)
	}
	s.oc.Files[ids["content 3"]] = "content 3"
	p.compare(w)
	if got := p.open(); got != "" {
		t.Errorf("after the second repair: %s", got)
	}
}

// Files on their way are no differences.
func TestDailyCheckKnowsRunningWork(t *testing.T) {
	s := start(t)
	p, w := s.tenant("acme"), s.worker(patient)
	id := p.upload("a.txt", "something")
	s.oc.Fail = func(r *http.Request) int {
		if r.Method == "GET" {
			return 500
		}
		return 0
	}
	s.run(w) // leaves a file behind
	s.oc.Fail = nil
	p.compare(w)
	if got := p.open(); got != "" || len(s.oc.Files) != 1 {
		t.Errorf("%s, %d files", got, len(s.oc.Files))
	}
	// A file is stored while the check has read the list already.
	s.due()
	listed := false
	s.oc.Lose = func(r *http.Request) int {
		listed = listed || r.Method == "PROPFIND" && strings.Contains(r.URL.Path, "/20")
		return 0
	}
	s.run(w)
	s.db.Exec(t, `UPDATE storage_attempts SET folder = 'elsewhere' WHERE outcome = 'used'`) // so it is not in the list where it should be
	p.compare(w)
	if got := p.open(); strings.Contains(got, "missing") || !listed {
		t.Errorf("a file that can be opened was reported: %s", got)
	}
	if state, _, _ := p.look(id); state != "stored" {
		t.Error(state)
	}
}

// Only a clear answer about a file counts, everything else means "try again".
func TestDailyCheckNeverGuesses(t *testing.T) {
	s := start(t)
	p, w := s.tenant("acme"), s.worker(patient)
	p.showStorage()
	p.upload("a.txt", "something")
	p.upload("b.txt", "something else")
	s.run(w)
	s.db.Exec(t, `UPDATE file_verifications SET verified_at = now() - interval '31 days'`)
	complete := s.oc.Files
	for name, test := range map[string]struct {
		files  map[string]string
		method string
		path   string
		status int
	}{
		"OpenCloud down":      {complete, "", "", 502},
		"login refused":       {complete, "", "", 401},
		"space not found":     {complete, "PROPFIND", "", 404},
		"no list of a folder": {complete, "PROPFIND", "/20", 500},
		"no answer for files": {nil, "GET", "", 500},
		"content not ready":   {complete, "GET", "", 425},
	} {
		s.oc.Files = test.files
		s.oc.Fail = func(r *http.Request) int {
			if (test.method == "" || r.Method == test.method) && strings.Contains(r.URL.Path, test.path) {
				return test.status
			}
			return 0
		}
		p.compare(w)
		if got := p.open(); got != "" {
			t.Errorf("%s: %s", name, got)
		}
		if got := p.storage()["check"].(obj); got["complete"] != false {
			t.Errorf("%s: the check says it is complete", name)
		}
		if n := s.db.Count(t, `SELECT count(*) FROM file_platforms WHERE check_lease IS NULL AND check_due_at BETWEEN now() + interval '50 minutes' AND now() + interval '70 minutes'`); n != 1 {
			t.Errorf("%s: it is not repeated after an hour", name)
		}
	}
	// A difference that was found stays open as long as nobody can look.
	s.oc.Files, s.oc.Fail = map[string]string{}, nil
	p.compare(w)
	s.oc.Fail = func(*http.Request) int { return 502 }
	p.compare(w)
	if got := p.open(); got != "missing 2" {
		t.Errorf("after an incomplete check: %s", got)
	}
}

func TestOneCheckAtATime(t *testing.T) {
	s := start(t)
	p, w, second := s.tenant("acme"), s.worker(patient), s.worker(patient)
	p.upload("a.txt", "something")
	s.run(w)
	tries := 0
	s.oc.Fail = func(r *http.Request) int {
		if r.Method == "PROPFIND" {
			tries++
			if ran, err := second.Check(t.Context(), p.tenant); ran || err != nil {
				t.Errorf("a second check runs: %v %v", ran, err)
			}
		}
		return 0
	}
	p.compare(w)
	if tries == 0 {
		t.Error("nothing was tested")
	}
	// A worker died during its check.
	s.db.Exec(t, `UPDATE file_platforms SET check_due_at = now(), check_lease = $1, check_lease_until = now() - interval '1 second'`, uuid.NewV4().String())
	s.oc.Fail = nil
	if ran, err := second.Check(t.Context(), p.tenant); !ran || err != nil {
		t.Errorf("nobody continues: %v %v", ran, err)
	}
	// Another worker takes over while a slow one still works: the slow one reports nothing.
	s.db.Exec(t, `UPDATE file_platforms SET check_due_at = now()`)
	s.oc.Fail = func(*http.Request) int {
		s.db.Exec(t, `UPDATE file_platforms SET check_lease = $1`, uuid.NewV4().String())
		return 0
	}
	before := s.db.Count(t, `SELECT count(*) FROM storage_checks`)
	if _, err := w.Check(t.Context(), p.tenant); err == nil || s.db.Count(t, `SELECT count(*) FROM storage_checks`) != before {
		t.Errorf("the slow one finished: %v", err)
	}
}

// Files that are being destroyed or were destroyed a moment ago are no differences.
func TestDailyCheckKnowsDestruction(t *testing.T) {
	s := start(t)
	p, w := s.tenant("acme"), s.worker(patient)
	for i := range 4 {
		p.upload(fmt.Sprint(i, ".txt"), fmt.Sprint("content ", i))
	}
	s.run(w)
	tenant := p.tenant.String()
	s.db.Exec(t, `UPDATE file_verifications SET verified_at = '-infinity'`)
	s.db.Exec(t, `INSERT INTO destruction_requests (id, tenant_id, reason, requested_by) SELECT $1, $1, 'r', id FROM users WHERE tenant_id = $1 LIMIT 1`, tenant)
	s.db.Exec(t, `INSERT INTO destruction_items (tenant_id, request_id, document_id, number, title, added_at) VALUES ($1, $1, $1, '1', 't', now())`, tenant)
	s.db.Exec(t, `INSERT INTO file_destructions (tenant_id, file_id, request_id, document_id) SELECT $1, f.id, $1, $1 FROM files f JOIN uploads u ON u.file_id = f.id WHERE u.name <> '3.txt'`, tenant)
	// The first is still there, the second is changed, and the third is gone already.
	for id, content := range s.oc.Files {
		switch content {
		case "content 1":
			s.oc.Files[id] = "x"
		case "content 2":
			delete(s.oc.Files, id)
		}
	}
	p.compare(w)
	if got := p.open(); got != "" {
		t.Errorf("being destroyed: %s", got)
	}
	// The check has the list, and then the content and all that the DMS knows disappear.
	s.oc.Lose = func(r *http.Request) int {
		if r.Method == "PROPFIND" && strings.Contains(r.URL.Path, "/20") {
			for _, table := range []string{"file_destructions", "storage_attempts", "uploads", "files"} {
				s.db.Exec(t, `DELETE FROM `+table)
			}
			clear(s.oc.Files)
		}
		return 0
	}
	p.compare(w)
	s.oc.Lose = nil
	if got := p.open(); got != "" {
		t.Errorf("destroyed meanwhile: %s", got)
	}
}
