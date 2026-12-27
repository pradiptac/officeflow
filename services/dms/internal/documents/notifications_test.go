package documents_test

import (
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/pradiptac/officeflow/services/dms/internal/notifications"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/mailer"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/mailer/mailtest"
)

// messages returns the kinds of the messages with "*" if they are unread, the newest first.
func (p person) messages(query string) string {
	p.t.Helper()
	var out []string
	for _, m := range p.want("200", "GET", "/notifications"+query, nil)["notifications"].([]any) {
		m := m.(obj)
		text := m["kind"].(string)
		if t, ok := m["task"].(obj); ok {
			text += ":" + t["kind"].(string)
		}
		if m["unread"].(bool) {
			text += "*"
		}
		out = append(out, text)
	}
	return strings.Join(out, " ")
}

func (p person) unread() float64 {
	p.t.Helper()
	return p.want("200", "GET", "/notifications/count", nil)["unread"].(float64)
}

func (p person) address() string {
	p.t.Helper()
	var out string
	if err := p.db.Owner.QueryRow(`SELECT email FROM users WHERE id = $1`, p.id.String()).Scan(&out); err != nil {
		p.t.Fatal(err)
	}
	return out
}

// mail does what a worker does that has just started.
func (s *system) mail(server *mailtest.Server) error {
	db := s.db.As(s.t, "dms_worker", 2)
	defer db.Close()
	base, _ := url.Parse("https://dms.example")
	return notifications.NewWorker(db, mailer.Server{Host: server.Host, Port: server.Port, From: "dms@dms.example", Hello: "dms.example"}, s.keys, base, slog.New(slog.DiscardHandler)).Look(s.t.Context())
}

func (s *system) emails(state string) int {
	s.t.Helper()
	return s.db.Count(s.t, `SELECT count(*) FROM notification_emails WHERE state = $1`, state)
}

func TestMessages(t *testing.T) {
	s := start(t)
	a, server := s.tenant("acme"), mailtest.New(t)
	p := a.people("first", "second", "third", "author")
	author := p[3]
	a.grant(a.role("documents.create"), author, nil, "allow")
	w := a.admin.workflow(`[{"key": "a", "name": "Check", "type": "approval", "mode": "in_order", "people": ["$1", "$2"], "can_reject": true, "send_back": "author", "due_days": 2},
		{"key": "b", "name": "Look", "type": "review", "mode": "any", "people": ["$2", "$3"]}]`, nil, p...)
	id, number := author.document("Lease", nil, "internal")
	author.start(id, w)
	if got := p[0].messages("") + "/" + p[1].messages("") + "/" + author.messages(""); got != "task:approve*//" {
		t.Error("only those whose turn it is:", got)
	}
	m := p[0].want("200", "GET", "/notifications", nil)["notifications"].([]any)[0].(obj)
	if m["document"].(obj)["title"] != "Lease" || m["step"] != "Check" || m["due_at"] == nil || m["from"] != nil || m["state"] != "running" || m["current"] != true {
		t.Error(m)
	}
	if err := s.mail(server); err != nil {
		t.Fatal(err)
	}
	mails := server.Taken()
	if len(mails) != 1 || mails[0].To != p[0].address() || mails[0].Subject != "To approve: "+number+" Lease" || !strings.Contains(mails[0].Text, "https://acme.dms.example/documents/"+id) || !strings.HasSuffix(mails[0].ID, "@dms.example>") {
		t.Errorf("%+v", mails)
	}

	p[0].answer("204", "approve")
	if got := p[0].messages("") + "/" + p[1].messages(""); got != "task:approve/task:approve*" || p[0].unread() != 0 || p[1].unread() != 1 {
		t.Error("then the next one:", got)
	}
	p[1].answer("204", "return")
	if got := author.messages(""); got != "task:correct*" {
		t.Error("the author corrects:", got)
	}
	author.answer("204", "complete")
	p[0].answer("204", "approve")
	p[1].answer("204", "approve") // has the next step too, and sees that at once
	if got := p[1].messages("") + "/" + p[2].messages(""); got != "task:approve task:approve/task:review*" || len(p[1].tasks()) != 1 {
		t.Error(got)
	}
	p[1].answer("204", "complete")
	if got := p[2].messages("") + "/" + p[2].messages("?show=unread") + "/" + author.messages(""); got != "task:review//finished* task:correct" {
		t.Error("somebody was faster, and the author knows the end:", got)
	}
	// Everything that has been settled before the worker came needs no email.
	if err := s.mail(server); err != nil {
		t.Fatal(err)
	}
	if mails := server.Taken(); len(mails) != 1 || mailtest.To(mails, author.address()) != "Approved: "+number+" Lease" || s.emails("waiting") != 0 || s.emails("dropped") != 5 {
		t.Errorf("%+v", mails)
	}

	// Read, by document or up to one of them.
	if author.unread() != 1 {
		t.Error(author.unread())
	}
	author.want("400", "POST", "/notifications/read", obj{})
	author.want("400", "POST", "/notifications/read", obj{"document_id": id, "up_to": id})
	author.want("204", "POST", "/notifications/read", obj{"document_id": id})
	second, _ := author.document("Other", nil, "internal")
	author.start(second, w)
	p[0].answer("204", "reject")
	third, _ := author.document("Third", nil, "internal")
	author.start(third, w)
	upTo := author.want("200", "GET", "/notifications?show=unread", nil)["notifications"].([]any)[0].(obj)["id"]
	p[0].answer("204", "reject")
	author.want("204", "POST", "/notifications/read", obj{"up_to": upTo})
	if got := author.messages("?show=unread&document="+third) + "/" + author.messages("?document="+second) + "/" + author.messages("?limit=2"); got != "finished*/finished/finished* finished" {
		t.Error(got)
	}
	author.want("400", "GET", "/notifications?show=x", nil)
	author.want("400", "GET", "/notifications?document=x", nil)
}

func TestMessagesFromPeopleAndTimers(t *testing.T) {
	s := start(t)
	a, server := s.tenant("acme"), mailtest.New(t)
	p := a.people("slow", "deputy", "boss", "owner", "helper")
	a.grant(a.role("workflows.manage"), p[4], nil, "allow")
	w := a.admin.workflow(`[{"key": "a", "name": "A", "type": "approval", "mode": "any", "people": ["$1"], "can_reject": true, "due_days": 1},
		{"key": "b", "name": "B", "type": "approval", "mode": "any", "people": ["$1"], "can_reject": true, "due_days": 1, "escalate_to": ["$3"]}]`, nil, p...)
	id, _ := a.admin.document("x", nil, "internal")
	s.db.Exec(t, `UPDATE documents SET owner_id = $2 WHERE id = $1`, id, p[3].id.String())
	a.admin.start(id, w)

	// Given to somebody else, who learns by whom.
	task := p[0].tasks()[0]["id"].(string)
	p[0].want("204", "POST", "/workflow-tasks/"+task+"/reassign", obj{"user_id": p[1].id})
	m := p[1].want("200", "GET", "/notifications", nil)["notifications"].([]any)[0].(obj)
	if m["from"].(obj)["name"] != "slow" || m["task"].(obj)["for"].(obj)["name"] != "slow" || p[0].messages("") != "task:approve" {
		t.Error(m, p[0].messages(""))
	}

	// Late: a reminder, and a word to the person who has started it.
	s.later()
	s.work()
	if got := p[1].messages("") + "/" + a.admin.messages("") + "/" + p[3].messages(""); got != "overdue:approve* task:approve*/overdue*/" {
		t.Error(got)
	}
	p[1].answer("204", "approve")
	if got := a.admin.messages(""); got != "overdue" {
		t.Error("it is not overdue any more:", got)
	}
	s.later()
	s.work()
	if got := p[0].messages("?show=unread") + "/" + p[2].messages(""); got != "/task:approve*" {
		t.Error("escalated:", got)
	}
	if err := s.mail(server); err != nil {
		t.Fatal(err)
	}
	if mails := server.Taken(); len(mails) != 1 || !strings.Contains(mails[0].Text, "others have not answered in time") {
		t.Errorf("%+v", mails)
	}
	p[2].answer("204", "approve")
	if got := a.admin.messages("") + "/" + p[3].messages(""); got != "finished* overdue/finished*" {
		t.Error("starter and owner:", got)
	}

	// Nobody is found: those who look after workflows are asked, also if they cannot open it.
	gone := a.person("gone")
	lost := a.admin.workflow(`[{"key": "a", "name": "Lost", "type": "approval", "mode": "any", "people": ["$1"], "can_reject": true}]`, nil, gone)
	s.db.Exec(t, `UPDATE users SET status = 'disabled' WHERE id = $1`, gone.id.String())
	secret, number := a.admin.document("Secret plan", nil, "confidential")
	instance := a.admin.start(secret, lost)
	m = p[4].want("200", "GET", "/notifications", nil)["notifications"].([]any)[0].(obj)
	if m["kind"] != "stuck" || m["document"].(obj)["title"] != "Secret plan" || a.admin.messages("?show=unread&document="+secret) != "" {
		t.Error(m)
	}
	if err := s.mail(server); err != nil {
		t.Fatal(err)
	}
	mails := server.Taken()
	if got := mailtest.To(mails, p[4].address()); got != "Nobody found: "+number {
		t.Error("a confidential title is not in emails:", got)
	}
	for _, m := range mails {
		if strings.Contains(m.Text, "Secret") {
			t.Error(m.Text)
		}
	}
	step := a.admin.want("200", "GET", "/workflow-instances/"+instance, nil)["steps"].([]any)[0].(obj)["id"].(string)
	p[4].want("204", "POST", "/workflow-instances/"+instance+"/steps/"+step+"/people", obj{"user_id": p[0].id})
	if got := p[4].messages("") + "/" + p[0].messages("?show=unread"); got != "stuck/task:approve*" {
		t.Error("solved:", got)
	}
	// Whoever may not see it any more does not learn what it was, and gets no email.
	a.grant(a.role("documents.view"), p[0], nil, "deny")
	if m := p[0].want("200", "GET", "/notifications", nil)["notifications"].([]any)[0].(obj); m["document"] != nil {
		t.Error(m)
	}
	if err := s.mail(server); err != nil || len(server.Taken()) != 0 {
		t.Error("an email about a document that they may not see", err)
	}
}

func TestEmailSettings(t *testing.T) {
	s := start(t)
	a, server := s.tenant("acme"), mailtest.New(t)
	p := a.people("tasks", "results", "nothing", "read", "gone")
	if got := p[0].want("200", "GET", "/notification-settings", nil); got["email_tasks"] != true || got["email_results"] != true || got["email_comments"] != true || got["email_shares"] != true {
		t.Error("at first everything:", got)
	}
	p[0].want("400", "PUT", "/notification-settings", obj{"email_tasks": true, "email_results": true, "email_comments": true})
	p[0].want("204", "PUT", "/notification-settings", obj{"email_tasks": true, "email_results": false, "email_comments": true, "email_shares": true})
	p[1].want("204", "PUT", "/notification-settings", obj{"email_tasks": false, "email_results": true, "email_comments": true, "email_shares": true})
	p[2].want("204", "PUT", "/notification-settings", obj{"email_tasks": true, "email_results": true, "email_comments": true, "email_shares": true})
	p[2].want("204", "PUT", "/notification-settings", obj{"email_tasks": false, "email_results": false, "email_comments": true, "email_shares": true})
	if got := p[2].want("200", "GET", "/notification-settings", nil); got["email_tasks"] != false || got["email_results"] != false || got["email_comments"] != true {
		t.Error(got)
	}
	w := a.admin.workflow(`[{"key": "a", "name": "A", "type": "approval", "mode": "any", "people": ["$1", "$2", "$3", "$4", "$5"], "can_reject": true}]`, nil, p...)
	id, _ := a.admin.document("x", nil, "internal")
	a.admin.start(id, w)
	p[3].want("204", "POST", "/notifications/read", obj{"document_id": id})
	s.db.Exec(t, `UPDATE users SET status = 'disabled' WHERE id = $1`, p[4].id.String())
	if err := s.mail(server); err != nil {
		t.Fatal(err)
	}
	if mails := server.Taken(); len(mails) != 1 || mails[0].To != p[0].address() {
		t.Errorf("%+v", mails)
	}
	for i := range 2 { // owners learn the result, but only one of them wants an email
		id, _ := a.admin.document("y", nil, "internal")
		s.db.Exec(t, `UPDATE documents SET owner_id = $2 WHERE id = $1`, id, p[i].id.String())
		a.admin.start(id, w)
		p[3].want("204", "POST", "/workflow-tasks/"+p[3].tasks()[1]["id"].(string)+"/approve", obj{})
	}
	if err := s.mail(server); err != nil {
		t.Fatal(err)
	}
	mails := server.Taken()
	if got := []string{mailtest.To(mails, p[0].address()), mailtest.To(mails, p[1].address())}; got[0] != "" || !strings.HasPrefix(got[1], "Approved: ") {
		t.Error(got)
	}
}

func TestEmailsDuringFailures(t *testing.T) {
	s := start(t)
	a, b, server := s.tenant("acme"), s.tenant("other"), mailtest.New(t)
	var addresses []string
	ask := func(t *tenant, count int) {
		for range count {
			p := t.person(fmt.Sprint("p", len(addresses)))
			addresses = append(addresses, p.address())
			id, _ := t.admin.document("x", nil, "internal")
			t.admin.start(id, t.admin.workflow(`[{"key": "a", "name": "A", "type": "approval", "mode": "any", "people": ["$1"], "can_reject": true}]`, nil, p))
		}
	}
	now := func() { s.db.Exec(t, `UPDATE notification_emails SET next_try_at = now() WHERE state = 'waiting'`) }
	ask(a, 6)
	ask(b, 2)

	// The mail server is away: nothing changes, and afterwards everything leaves at once.
	server.Off()
	if err := s.mail(server); err == nil || s.db.Count(t, `SELECT count(*) FROM notification_emails WHERE attempts > 0`) != 0 {
		t.Error("no attempt counts while the server is away", err)
	}
	server.On()
	if err := s.mail(server); err != nil {
		t.Fatal(err)
	}
	mails := server.Taken()
	var order []string
	for _, m := range mails {
		order = append(order, strings.Split(m.To, "@")[1])
	}
	if want := "acme.example other.example acme.example other.example"; len(mails) != 8 || !strings.HasPrefix(strings.Join(order, " "), want) {
		t.Error("the tenants take turns:", order)
	}
	if err := s.mail(server); err != nil || len(server.Taken()) != 0 {
		t.Error("sent twice", err)
	}

	// Several workers share the work.
	ask(a, 10)
	ask(b, 10)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := s.mail(server); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	mails = server.Taken()
	slices.SortFunc(mails, func(a, b mailtest.Mail) int { return strings.Compare(a.ID, b.ID) })
	if len(slices.CompactFunc(mails, func(a, b mailtest.Mail) bool { return a.ID == b.ID })) != 20 || len(mails) != 20 || s.emails("waiting") != 0 {
		t.Errorf("%d emails", len(mails))
	}

	// One address is refused: the others get theirs. After some tries it is given up.
	ask(a, 3)
	bad := addresses[len(addresses)-2]
	server.Respond(func(to string) int { return map[bool]int{true: 550}[to == bad] })
	for i := range 3 {
		if err := s.mail(server); err != nil {
			t.Fatal(err)
		}
		if n := len(server.Taken()); n != []int{2, 0, 0}[i] {
			t.Error(i, n)
		}
		now()
	}
	if n := s.db.Count(t, `SELECT count(*) FROM notification_emails WHERE state = 'failed' AND attempts = 3 AND problem = 'the mail server answered 550'`); n != 1 {
		t.Error("it was not given up")
	}

	// The connection breaks just after the server has taken one. It comes again with the same ID.
	ask(a, 1)
	server.Respond(func(string) int { return -1 })
	if err := s.mail(server); err == nil || s.emails("waiting") != 1 {
		t.Error("a broken connection", err)
	}
	server.Respond(func(string) int { return 0 })
	if err := s.mail(server); err != nil || s.emails("waiting") != 1 {
		t.Error("not before the pause is over", err)
	}
	now()
	if err := s.mail(server); err != nil {
		t.Fatal(err)
	}
	if mails = server.Taken(); len(mails) != 2 || mails[0].ID != mails[1].ID {
		t.Errorf("%+v", mails)
	}

	// A worker dies while it has one: another one takes it when the time is over.
	ask(a, 1)
	s.db.Exec(t, `UPDATE notification_emails SET attempts = 1, next_try_at = now() + interval '2 minutes' WHERE state = 'waiting'`)
	if err := s.mail(server); err != nil || len(server.Taken()) != 0 {
		t.Error("it belongs to somebody else", err)
	}
	now()
	// The emails of a suspended tenant wait.
	s.db.Exec(t, `UPDATE tenants SET status = 'suspended' WHERE id = $1`, a.id.String())
	if err := s.mail(server); err != nil || len(server.Taken()) != 0 {
		t.Error("suspended", err)
	}
	s.db.Exec(t, `UPDATE tenants SET status = 'active' WHERE id = $1`, a.id.String())
	if err := s.mail(server); err != nil || len(server.Taken()) != 1 {
		t.Error("nobody takes it", err)
	}
}

func TestMessagesOfOthersAreOutOfReach(t *testing.T) {
	s := start(t)
	a, b := s.tenant("acme"), s.tenant("other")
	mine, colleague := a.person("p"), a.person("q")
	id, _ := a.admin.document("x", nil, "internal")
	a.admin.start(id, a.admin.workflow(`[{"key": "a", "name": "A", "type": "approval", "mode": "any", "people": ["$1"], "can_reject": true}]`, nil, mine))
	message := mine.want("200", "GET", "/notifications", nil)["notifications"].([]any)[0].(obj)["id"]
	for _, p := range []person{a.admin, colleague, b.admin} {
		if got := p.messages("") + p.messages("?document="+id); got != "" || p.unread() != 0 {
			t.Error(got)
		}
		p.want("204", "POST", "/notifications/read", obj{"document_id": id}) // only their own
		p.want("204", "POST", "/notifications/read", obj{"up_to": message})
		p.want("204", "PUT", "/notification-settings", obj{"email_tasks": false, "email_results": false, "email_comments": true, "email_shares": true})
	}
	if mine.unread() != 1 || mine.want("200", "GET", "/notification-settings", nil)["email_tasks"] != true {
		t.Error("somebody else has changed it")
	}
}
