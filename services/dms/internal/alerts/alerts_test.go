package alerts

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/encrypt"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/mailer"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/mailer/mailtest"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/testdb"
	"github.com/pradiptac/officeflow/services/dms/internal/provisioning"
	"github.com/pradiptac/officeflow/services/dms/internal/tenants"
)

type system struct {
	t    *testing.T
	db   testdb.DB
	mail *mailtest.Server
	*Watcher
	certificates Certificates
}

// start is a platform on which everything works, with two operators and one who has left.
func start(t *testing.T) *system {
	s := &system{t: t, db: testdb.Migrated(t), mail: mailtest.New(t)}
	s.Watcher = s.watcher()
	s.db.Exec(t, `INSERT INTO operators (id, email, subject, active) VALUES (gen_random_uuid(), 'olga@host.example', 'o', true), (gen_random_uuid(), 'omar@host.example', 'm', true), (gen_random_uuid(), 'left@host.example', 'l', false)`)
	s.db.Exec(t, `INSERT INTO platform_programs (program, instance, status, services) SELECT p, '1', 'ok', '{"postgres": true}' FROM unnest(ARRAY['api', 'worker', 'provisioner', 'platform']) p`)
	s.db.Exec(t, `INSERT INTO backups (id, begun_at, ended_at, files, bytes, new_bytes) VALUES ('20260101T000000Z', now(), now(), 1, 1, 1)`)
	s.db.Exec(t, `INSERT INTO destruction_notes (noted_at) VALUES (now())`)
	s.db.Exec(t, `INSERT INTO audit_copies (copied_at, last_seal) VALUES (now(), 1)`)
	return s
}

func (s *system) watcher() *Watcher {
	base, _ := url.Parse("https://dms.example")
	return NewWatcher(s.db.As(s.t, "dms_platform", 3), mailer.Server{Host: s.mail.Host, Port: s.mail.Port, From: "dms@dms.example", Hello: "dms.example"}, base, nil, s.certificates, slog.New(slog.DiscardHandler))
}

// later lets time pass. What is wrong stays wrong, and programs go on.
func (s *system) later(interval string) {
	s.t.Helper()
	s.db.Exec(s.t, `UPDATE platform_alerts SET begun_at = begun_at - $1::interval, seen_at = seen_at - $1::interval, told_at = told_at - $1::interval, ended_at = ended_at - $1::interval`, interval)
	s.db.Exec(s.t, `UPDATE platform_watch SET lease_until = lease_until - $1::interval, mailed_at = mailed_at - $1::interval, collected_at = collected_at - $1::interval`, interval)
}

// look returns the subject of the email to each operator, and its text; both get the same.
func (s *system) look() (subject, text string) {
	s.t.Helper()
	if err := s.Look(s.t.Context()); err != nil {
		s.t.Error(err)
	}
	return s.taken()
}

func (s *system) taken() (subject, text string) {
	s.t.Helper()
	mails := s.mail.Taken()
	if len(mails) == 0 {
		return "", ""
	}
	if len(mails) != 2 || mails[0].To == mails[1].To || mails[0].Text != mails[1].Text || mails[0].ID == mails[1].ID || strings.Contains(mails[0].To+mails[1].To, "left") {
		s.t.Fatalf("%+v", mails)
	}
	return mails[0].Subject, mails[0].Text
}

func (s *system) want(when, subject string, parts ...string) {
	s.t.Helper()
	got, text := s.look()
	if got != subject {
		s.t.Errorf("%s: %q instead of %q\n%s", when, got, subject, text)
	}
	for _, p := range parts {
		if !strings.Contains(text, p) {
			s.t.Errorf("%s: no %q in\n%s", when, p, text)
		}
	}
}

func TestUrgent(t *testing.T) {
	s := start(t)
	s.want("everything works", "")
	silent := func(yes bool) {
		s.db.Exec(t, `UPDATE platform_programs SET seen_at = now() - CASE WHEN $1 THEN interval '2 minutes' ELSE '0' END WHERE program = 'worker'`, yes)
	}
	silent(true)
	s.want("just begun", "")
	s.later("1 minute")
	s.want("perhaps it only starts again", "")
	s.later("90 seconds")
	s.want("still there", "Urgent: The program “worker” gives no sign of life", "New:\r\n- The program “worker”", "https://platform.dms.example/health")
	s.later("1 hour")
	s.want("already told", "")
	s.later("24 hours")
	s.want("a day later", "Urgent: The program “worker” gives no sign of life", "Still there:\r\n- The program")

	// Another problem soon after that has to wait a little.
	s.db.Exec(t, `UPDATE platform_programs SET status = 'degraded', services = '{"solr": false, "valkey": false, "postgres": true}' WHERE program = 'api'`)
	s.want("new", "")
	s.later("3 minutes")
	s.want("not so many emails", "")
	s.later("8 minutes")
	s.want("another one", "Urgent: 2 problems", "New:\r\n- The program “website” cannot reach: search, cache (since", "Still there:\r\n- The program “worker”")

	silent(false)
	s.later("2 minutes")
	s.want("gone for two minutes", "")
	s.later("4 minutes")
	s.look()
	silent(true)
	s.later("4 minutes")
	s.db.Exec(t, `UPDATE platform_programs SET status = 'ok', services = '{}'`)
	s.want("over, and new again", "Urgent: 2 problems", "Over:\r\n- The program “worker”")
	silent(false)
	s.later("6 minutes")
	s.want("everything is over, but an email was just sent", "")
	s.later("6 minutes")
	s.want("over", "Everything works again", "Over:\r\n- The program")
	s.later("1 day")
	s.want("silence", "")
	s.later("91 days")
	s.look()
	if n := s.db.Count(t, `SELECT count(*) FROM platform_alerts`); n != 0 {
		t.Errorf("%d old ones are kept", n)
	}
}

// A program that is replaced by a new version is missing for a moment.
func TestShortInterruption(t *testing.T) {
	s := start(t)
	s.db.Exec(t, `UPDATE platform_programs SET seen_at = now() - interval '2 minutes' WHERE program = 'worker'`)
	s.want("it stops", "")
	s.db.Exec(t, `UPDATE platform_programs SET seen_at = now()`)
	for range 5 {
		s.later("90 seconds")
		s.want("it is back", "")
	}
	// Nor is it mentioned when something else is told.
	s.db.Exec(t, `UPDATE platform_programs SET seen_at = now() - interval '2 minutes' WHERE program = 'worker'`)
	s.db.Exec(t, `DELETE FROM platform_programs WHERE program = 'api'`)
	s.want("two are missing", "")
	s.db.Exec(t, `UPDATE platform_programs SET seen_at = now()`)
	s.later("3 minutes")
	if _, text := s.look(); !strings.Contains(text, "“website”") || strings.Contains(text, "“worker”") {
		t.Errorf("only one is still missing:\n%s", text)
	}
}

func TestOthersOnceADay(t *testing.T) {
	s := start(t)
	acme, globex := s.db.AddTenant(t, "acme"), s.db.AddTenant(t, "globex")
	problem := func(tenant uuid.UUID, kind string, n int) {
		s.db.Exec(t, `INSERT INTO platform_problems (tenant_id, kind, count, since) VALUES ($1, $2, $3, now())`, tenant, kind, n)
	}
	problem(acme, "text_failed", 3)
	s.want("the first one", "To look at: acme: The text of 3 files could not be read", "- acme: The text of 3 files")
	problem(globex, "text_failed", 1)
	s.later("23 hours")
	s.want("the same day", "")
	s.later("2 hours")
	s.want("the next day", "To look at: 2 things", "New:\r\n- globex: The text of 1 file could", "Still there:\r\n- acme")
	s.later("6 days")
	s.want("nothing new", "")
	s.later("2 days")
	s.want("a week later", "To look at: 2 things")
	s.db.Exec(t, `DELETE FROM platform_problems WHERE tenant_id = $1`, acme)
	s.later("6 hours")
	s.want("one is over, which can wait", "")
	problem(globex, "upload_waiting", 2)
	s.want("urgent", "")
	s.later("3 minutes")
	s.want("urgent", "Urgent: globex: 2 uploads wait to be stored", "Still there:\r\n- globex: The text of 1 file", "Over:\r\n- acme")
	s.db.Exec(t, `DELETE FROM platform_problems WHERE kind = 'upload_waiting'`)
	s.later("11 minutes")
	s.want("only the other one is left", "Nothing urgent any more")
}

func TestLimits(t *testing.T) {
	programs := func(change func(api, api2, platform *tenants.Program)) string {
		all := []tenants.Program{{Name: "api", Status: "ok"}, {Name: "api", Status: "ok"}, {Name: "worker", Status: "ok"}, {Name: "platform", Status: "ok"}, {Name: "platform", Status: "ok"}}
		change(&all[0], &all[1], &all[3])
		all[4].Measures.FailedLogins = all[3].Measures.FailedLogins
		var out []string
		for _, f := range inPrograms(all) {
			out = append(out, fmt.Sprint(f.kind, " ", f.program, f.facts))
		}
		return strings.Join(out, ", ")
	}
	for _, c := range []struct {
		change func(a, b, p *tenants.Program)
		want   string
	}{
		{func(_, _, _ *tenants.Program) {}, ""},
		{func(a, _, _ *tenants.Program) { a.Status = "silent" }, ""}, // another one works
		{func(a, b, _ *tenants.Program) { a.Status, b.Status = "silent", "silent" }, "program_silent apimap[]"},
		{func(a, b, _ *tenants.Program) {
			a.Status, a.Services = "silent", map[string]bool{"solr": false}
			b.Services = map[string]bool{"valkey": false, "staging": false, "postgres": true}
		}, "program_degraded apimap[services:[staging valkey]]"},
		{func(a, b, _ *tenants.Program) {
			a.Measures, b.Measures = measure.Recent{Requests: 100, Failed: 5}, measure.Recent{Requests: 100, Failed: 4}
		}, ""},
		{func(a, b, _ *tenants.Program) {
			a.Measures, b.Measures = measure.Recent{Requests: 100, Failed: 5}, measure.Recent{Requests: 100, Failed: 5}
		}, "many_errors apimap[count:10 requests:200]"},
		{func(a, _, _ *tenants.Program) {
			a.Measures = measure.Recent{Requests: 1000, Failed: 49, Slow: 99}
		}, ""},
		{func(a, _, _ *tenants.Program) { a.Measures = measure.Recent{Requests: 200, Slow: 20} }, "slow apimap[count:20 requests:200]"},
		{func(a, _, p *tenants.Program) { a.Measures.DiskUsed, p.Measures.DiskUsed = 0.5, 0.899 }, ""},
		{func(a, _, p *tenants.Program) { a.Measures.DiskUsed, p.Measures.DiskUsed = 0.5, 0.931 }, "disk_full map[percent:93]"},
		{func(_, _, p *tenants.Program) { p.Measures.FailedLogins = 49 }, ""}, // both copies ask the same Keycloak
		{func(_, _, p *tenants.Program) { p.Measures.FailedLogins = 50 }, "failed_logins map[count:50]"},
		{func(a, b, _ *tenants.Program) { a.Measures.RefusedLinks, b.Measures.RefusedLinks = 25, 25 }, "refused_links map[count:50]"},
	} {
		if got := programs(c.change); got != c.want {
			t.Errorf("%q instead of %q", got, c.want)
		}
	}
}

func TestBackups(t *testing.T) {
	s := start(t)
	s.db.Exec(t, `UPDATE backups SET begun_at = now() - interval '2 days', ended_at = now() - interval '2 days'`)
	s.db.Exec(t, `DELETE FROM destruction_notes`)
	s.look()
	s.later("3 minutes")
	s.want("both are late", "Urgent: 2 problems", "The last complete backup is older than a day", "The list of destroyed documents")
}

func TestMailServerIsAway(t *testing.T) {
	s := start(t)
	if s.CheckMail(t.Context()) != nil || s.Check(t.Context()) != nil {
		t.Error("nothing has happened yet")
	}
	s.db.Exec(t, `DELETE FROM platform_programs WHERE program = 'api'`)
	s.look()
	s.later("3 minutes")
	s.mail.Off()
	for range 2 {
		if s.Look(t.Context()) == nil || s.CheckMail(t.Context()) == nil || s.Check(t.Context()) != nil {
			t.Error("nobody notices that the mail server is away")
		}
	}
	s.mail.On()
	// One address is refused, the other one is not.
	s.mail.Respond(func(to string) int { return map[string]int{"omar@host.example": 550}[to] })
	if err := s.Look(t.Context()); err != nil || s.CheckMail(t.Context()) != nil {
		t.Error(err)
	}
	if mails := s.mail.Taken(); len(mails) != 1 || mails[0].To != "olga@host.example" {
		t.Errorf("%+v", mails)
	}
	s.mail.Respond(func(string) int { return 0 })
	s.later("1 hour")
	s.want("told once", "")

	// Nobody is there.
	s.db.Exec(t, `UPDATE operators SET active = false`)
	s.later("2 days")
	s.want("nobody", "")
	s.db.Exec(t, `UPDATE operators SET active = true WHERE email <> 'left@host.example'`)
	s.want("they are back", "Urgent: The program “website” gives no sign of life")

	// The server is asked without an email as well.
	s.mail.Off()
	s.checked = time.Time{}
	if s.look(); s.CheckMail(t.Context()) == nil {
		t.Error("nobody notices that the mail server is away before it is needed")
	}
}

func TestNobodyLooks(t *testing.T) {
	s := start(t)
	s.begun = s.begun.Add(-6 * time.Minute)
	if s.Check(t.Context()) == nil {
		t.Error("nobody has looked since the start")
	}
	s.look()
	if err := s.Check(t.Context()); err != nil {
		t.Error(err)
	}
}

func TestSeveralAtOnce(t *testing.T) {
	s := start(t)
	s.db.Exec(t, `DELETE FROM platform_programs WHERE program = 'api'`)
	s.look()
	s.later("3 minutes")
	var all sync.WaitGroup
	for range 4 {
		w := s.watcher()
		all.Go(func() {
			if err := w.Look(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	if subject, _ := s.taken(); subject == "" {
		t.Error("nobody has sent it")
	}

	// One that has stopped while sending does not stop the others for long.
	s.later("2 days")
	s.db.Exec(t, `UPDATE platform_watch SET lease_until = now() + interval '1 minute'`)
	s.want("somebody else sends", "")
	s.later("2 minutes")
	s.want("not any more", "Urgent: The program “website” gives no sign of life")
}

func TestWords(t *testing.T) {
	seen := map[string]bool{}
	for _, list := range [][]string{tenants.WarningKinds, provisioning.ProblemKinds, tenants.NoticeKinds} {
		for _, kind := range list {
			seen[kind] = true
			for _, n := range []int64{1, 12} {
				a := alert{kind: kind, program: "api", tenant: "A & B", facts: facts{Count: n, Requests: 40, Percent: 91, Services: []string{"solr", "new"}, EndsOn: map[bool]string{true: "2027-01-03"}[strings.HasPrefix(kind, "subscription")]}}
				if got := a.line(); strings.ContainsAny(got, "@#*") || !strings.HasPrefix(got, "A & B: ") || strings.Contains(kind, "_") && strings.Contains(got, kind) || strings.HasSuffix(got, " ") {
					t.Errorf("%s: %s", kind, got)
				}
			}
		}
	}
	for kind := range sentences {
		if !seen[kind] {
			t.Errorf("words for %s, which does not exist", kind)
		}
	}
	for _, kind := range urgent {
		if !seen[kind] {
			t.Errorf("%s is urgent, but does not exist", kind)
		}
	}
	for want, a := range map[string]alert{
		"The disk is almost full: 91 % of it is used":                                 {kind: "disk_full", facts: facts{Percent: 91}},
		"The program “website” cannot reach: search, new":                             {kind: "program_degraded", program: "api", facts: facts{Services: []string{"solr", "new"}}},
		"The program “worker” answers with errors: 12 of 40 requests in five minutes": {kind: "many_errors", program: "worker", facts: facts{Count: 12, Requests: 40}},
		"Acme: The subscription has ended on 3 January 2027":                          {kind: "subscription_ended", tenant: "Acme", facts: facts{EndsOn: "2027-01-03"}},
	} {
		if got := a.line(); got != want {
			t.Errorf("%q instead of %q", got, want)
		}
	}
	m := message{}
	for range 60 {
		m.alerts = append(m.alerts, alert{kind: "slow", program: "api"})
	}
	if subject, text := m.words("x"); subject != "Urgent: 60 problems" || !strings.Contains(text, "- and 10 more\r\n") {
		t.Error(subject, text)
	}
}

func TestLogs(t *testing.T) {
	s := start(t)
	kinds := func() string {
		var kinds []string
		if err := s.Watcher.db.InPlatform(t.Context(), func(tx pgx.Tx) error {
			all, err := find(t.Context(), tx)
			for _, f := range all {
				kinds = append(kinds, f.kind)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return strings.Join(kinds, " ")
	}
	for _, c := range []struct{ change, want string }{
		{`UPDATE audit_state SET sealed_at = now() - interval '20 minutes'`, "log_late"},
		{`UPDATE audit_state SET sealed_at = now(), check_begun = now() - interval '4 days'`, "log_late"},
		{`UPDATE audit_state SET check_begun = now()`, ""},
		{`UPDATE audit_copies SET copied_at = now() - interval '2 hours'`, "log_late"},
		{`UPDATE audit_copies SET copied_at = now(), differs = true`, "log_changed"},
		{`UPDATE audit_copies SET differs = false`, ""},
		{`INSERT INTO audit_findings (seal, problem, found) VALUES (3, 'entries', 'x')`, "log_changed"},
		{`UPDATE audit_findings SET accepted_at = now()`, ""},
	} {
		s.db.Exec(t, c.change)
		if got := kinds(); got != c.want {
			t.Errorf("%s: %q instead of %q", c.change, got, c.want)
		}
	}
}

func TestCertificatesEnd(t *testing.T) {
	s := start(t)
	folder := t.TempDir()
	s.certificates = Certificates{folder, folder}
	w := s.watcher()
	if len(w.ending(t.Context())) > 0 {
		t.Error("a folder without certificates is no reason to warn everybody every day")
	}
	a := encrypt.Authority{Private: t.TempDir(), Shared: folder, Owner: func(string, int) error { return nil }}
	if err := errors.Join(a.Open(false), a.Ensure(encrypt.Program{Name: "solr"})); err != nil {
		t.Fatal(err)
	}
	w.certificates = Certificates{filepath.Join(folder, encrypt.Issued), filepath.Join(folder, encrypt.Issued)}
	if len(w.ending(t.Context())) > 0 {
		t.Error("a new certificate does not end soon")
	}
	defer func(programs, website time.Duration) { certificatesEnd, websiteEnds = programs, website }(certificatesEnd, websiteEnds)
	certificatesEnd = encrypt.Validity + time.Hour
	if found := w.ending(t.Context()); len(found) != 1 || found[0].kind != "certificates_ending" {
		t.Error("the one of the website has a limit of its own", found)
	}
	websiteEnds = certificatesEnd
	if err := w.Look(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := s.db.Count(t, `SELECT count(*) FROM platform_alerts WHERE kind IN ('certificates_ending', 'website_certificate_ending') AND facts->>'ends_on' = to_char(now() + interval '397 days', 'YYYY-MM-DD')`); n != 2 {
		t.Error("no warning")
	}
}
