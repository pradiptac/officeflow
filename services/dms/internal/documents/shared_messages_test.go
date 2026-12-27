package documents_test

import (
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/mailer/mailtest"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/testdb"
)

// forget removes all messages, for tests that are not about those of the preparation.
func (s *system) forget() {
	s.t.Helper()
	s.db.Exec(s.t, `DELETE FROM notification_emails`)
	s.db.Exec(s.t, `DELETE FROM notifications`)
}

// ripe ends the minutes in which emails about shares wait for others.
func (s *system) ripe() {
	s.t.Helper()
	s.db.Exec(s.t, `UPDATE notification_emails SET next_try_at = now() WHERE state = 'waiting' AND notification_id = (SELECT min(notification_id::text)::uuid FROM notification_emails WHERE state = 'waiting')`)
}

func (p person) share(document string, with obj) {
	p.t.Helper()
	p.want("204", "POST", "/documents/"+document+"/shares", with)
}

func TestWhoLearnsAboutAShare(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	p := a.people("owner", "ben", "eve", "denied", "gone", "sharer", "both")
	owner, ben, eve, denied, gone, sharer, both := p[0], p[1], p[2], p[3], p[4], p[5], p[6]
	a.grant(a.role("documents.create"), owner, nil, "allow")
	a.grant(a.role("documents.manage", "documents.view"), sharer, nil, "allow")
	a.grant(a.role("documents.view"), denied, nil, "deny")
	s.db.Exec(t, `UPDATE users SET status = 'disabled' WHERE id = $1`, gone.id.String())
	id, _ := owner.document("Plan", nil, "confidential")
	all := func(who ...person) string {
		t.Helper()
		var out []string
		for _, x := range who {
			out = append(out, x.messages(""))
		}
		return strings.Join(out, "/")
	}

	owner.share(id, obj{"user_id": ben.id})
	m := ben.want("200", "GET", "/notifications", nil)["notifications"].([]any)[0].(obj)
	if m["kind"] != "shared" || m["current"] != true || m["unread"] != true || m["from"].(obj)["name"] != "owner" || m["document"].(obj)["title"] != "Plan" || m["task"] != nil || m["instance_id"] != nil {
		t.Error(m)
	}
	// A change of the share is no news, and neither is a second way to the document.
	owner.share(id, obj{"user_id": ben.id, "can_edit": true})
	sharer.share(id, obj{"group_id": a.group(ben, eve, denied, gone, owner, sharer)})
	if got := all(ben, eve, denied, owner, sharer); got != "shared*/shared*///" {
		t.Error("a group:", got)
	}
	if n := s.db.Count(t, `SELECT count(*) FROM notifications WHERE user_id = $1`, gone.id.String()); n != 0 {
		t.Error("somebody who is gone got a message")
	}
	sales := a.department("Sales", "", nil)
	below := a.department("Below", "", sales)
	a.join(both, sales, false)
	a.join(denied, below, false)
	owner.share(id, obj{"department_id": sales})
	if got := all(both); got != "shared*" {
		t.Error("a department:", got)
	}

	// Opening it settles the message; the end of the share too.
	ben.want("204", "POST", "/notifications/read", obj{"document_id": id})
	if ben.unread() != 0 || ben.messages("") != "shared" {
		t.Error(ben.messages(""))
	}
	for _, sh := range owner.want("200", "GET", "/documents/"+id+"/shares", nil)["shares"].([]any) {
		owner.want("204", "DELETE", "/documents/"+id+"/shares/"+sh.(obj)["id"].(string), nil)
	}
	m = eve.want("200", "GET", "/notifications", nil)["notifications"].([]any)[0].(obj)
	if eve.unread() != 0 || m["current"] != false || m["document"] != nil {
		t.Error("nothing is shared any more:", m)
	}
	// Shared again: news for those who have read about it, and still one message for the others.
	owner.share(id, obj{"user_id": ben.id})
	owner.share(id, obj{"user_id": eve.id, "expires_at": time.Now().Add(time.Hour)})
	if got := all(ben, eve); got != "shared* shared/shared*" {
		t.Error("again:", got)
	}
	s.db.Exec(t, `UPDATE document_shares SET expires_at = now() - interval '1 second' WHERE user_id = $1`, eve.id.String())
	if eve.unread() != 0 {
		t.Error("a share that has expired")
	}
	owner.want("204", "DELETE", "/documents/"+id, nil)
	if ben.unread() != 0 {
		t.Error("it is in the trash")
	}
}

func TestEmailsAboutShares(t *testing.T) {
	s := start(t)
	a, server := s.tenant("acme"), mailtest.New(t)
	p := a.people("ada", "ben", "eve", "silent")
	ada, ben, eve, silent := p[0], p[1], p[2], p[3]
	a.grant(a.role("documents.create"), ada, nil, "allow")
	mail := func(want int) []mailtest.Mail {
		t.Helper()
		if err := s.mail(server); err != nil {
			t.Fatal(err)
		}
		mails := server.Taken()
		if len(mails) != want {
			t.Fatalf("want %d emails: %+v", want, mails)
		}
		return mails
	}
	lease, one := ada.document("Lease", nil, "internal")
	secret, two := ada.document("Secret plan", nil, "confidential")
	third, three := ada.document("Third", nil, "internal")

	// One alone, after some minutes.
	ada.share(lease, obj{"user_id": ben.id})
	mail(0)
	s.ripe()
	if m := mail(1)[0]; m.To != ben.address() || m.Subject != "Shared with you: "+one+" Lease" || !strings.Contains(m.Text, "ada has shared") || !strings.Contains(m.Text, "https://acme.dms.example/documents/"+lease) {
		t.Errorf("%+v", m)
	}

	// Several in one, each person their own. What was read or taken back is not in it.
	for _, id := range []string{lease, secret, third} {
		ada.share(id, obj{"user_id": eve.id})
	}
	eve.want("204", "POST", "/notifications/read", obj{"document_id": lease})
	ada.share(secret, obj{"user_id": ben.id})
	ada.share(third, obj{"user_id": ben.id})
	s.db.Exec(t, `UPDATE notification_emails SET next_try_at = now() WHERE state = 'waiting'`)
	mails := mail(2)
	for _, m := range mails {
		if m.Subject != "2 documents were shared with you" || strings.Contains(m.Text, "Secret") || !strings.Contains(m.Text, "- "+two+", by ada\r\n- "+three+" Third, by ada") || strings.Contains(m.Text, one+" ") {
			t.Errorf("%+v", m)
		}
	}
	if mails[0].To == mails[1].To || s.emails("waiting") != 0 || s.emails("failed") != 0 {
		t.Error("one for each person")
	}

	// The connection breaks after the first try: the second one names the same documents, and
	// what was shared in between gets an email of its own.
	s.forget()
	for _, id := range []string{lease, third} {
		s.db.Exec(t, `DELETE FROM document_shares WHERE document_id = $1`, id)
		ada.share(id, obj{"user_id": ben.id})
	}
	s.ripe()
	server.Respond(func(string) int { return -1 })
	if err := s.mail(server); err == nil {
		t.Error("a broken connection")
	}
	first := server.Taken()
	server.Respond(func(string) int { return 0 })
	s.db.Exec(t, `DELETE FROM document_shares WHERE document_id = $1`, secret)
	ada.share(secret, obj{"user_id": ben.id})
	s.db.Exec(t, `UPDATE notification_emails SET next_try_at = now() WHERE state = 'waiting'`)
	mails = mail(2)
	var again mailtest.Mail
	for _, m := range mails {
		if m.Subject == "2 documents were shared with you" {
			again = m
		} else if m.Subject != "Shared with you: "+two {
			t.Errorf("%+v", m)
		}
	}
	if !strings.Contains(again.Text, one) || !strings.Contains(again.Text, three) || len(first) == 1 && first[0].ID != again.ID {
		t.Errorf("%+v %+v", first, again)
	}

	// Nobody gets one who does not want it, or cannot see the document any more.
	silent.want("204", "PUT", "/notification-settings", obj{"email_tasks": true, "email_results": true, "email_comments": true, "email_shares": false})
	if got := silent.want("200", "GET", "/notification-settings", nil); got["email_shares"] != false || got["email_comments"] != true {
		t.Error(got)
	}
	s.db.Exec(t, `DELETE FROM document_shares`)
	s.forget()
	ada.share(lease, obj{"user_id": silent.id})
	ada.share(lease, obj{"user_id": eve.id})
	a.grant(a.role("documents.view"), eve, nil, "deny")
	s.db.Exec(t, `UPDATE notification_emails SET next_try_at = now()`)
	mail(0)
	if silent.unread() != 1 || s.emails("dropped") != 2 {
		t.Error("the message stays in the DMS")
	}
}

func TestSharesWithVeryManyPeople(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	all := a.department("Everybody", "", nil)
	s.db.Exec(t, `INSERT INTO users (id, tenant_id, email) SELECT gen_random_uuid(), $1, 'n' || i || '@acme.example' FROM generate_series(1, 200) i`, a.id.String())
	s.db.Exec(t, `INSERT INTO department_members (tenant_id, department_id, user_id, manager) SELECT tenant_id, $2, id, false FROM users WHERE tenant_id = $1 AND email LIKE 'n%'`, a.id.String(), all.String())
	for i, want := range []int{200, 200} { // the second time one more: messages for all, but no emails
		id, _ := a.admin.document(fmt.Sprint(i), nil, "internal")
		a.admin.share(id, obj{"department_id": all})
		if n := s.db.Count(t, `SELECT count(*) FROM notifications WHERE document_id = $1`, id); n != 200+i || s.emails("waiting") != want {
			t.Error(i, n, s.emails("waiting"))
		}
		a.join(a.person(fmt.Sprint("more", i)), all, false)
	}
}

// Several workers and a new share at the same time: every document is in exactly one email.
func TestManyWorkersAndShares(t *testing.T) {
	s := start(t)
	a, server := s.tenant("acme"), mailtest.New(t)
	ben := a.person("ben")
	var numbers, ids []string
	for i := range 24 {
		id, number := a.admin.document(fmt.Sprint("d", i), nil, "internal")
		ids, numbers = append(ids, id), append(numbers, number)
	}
	for _, id := range ids[:12] {
		a.admin.share(id, obj{"user_id": ben.id})
	}
	s.db.Exec(t, `UPDATE notification_emails SET next_try_at = now()`)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := s.mail(server); err != nil {
				t.Error(err)
			}
		})
	}
	for _, id := range ids[12:] {
		wg.Go(func() { a.admin.share(id, obj{"user_id": ben.id}) })
	}
	wg.Wait()
	s.db.Exec(t, `UPDATE notification_emails SET next_try_at = now() WHERE state = 'waiting'`)
	if err := s.mail(server); err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	mails := server.Taken()
	for _, m := range mails {
		text.WriteString(m.Text)
	}
	for i, number := range numbers {
		if n := strings.Count(text.String(), number+" d"+fmt.Sprint(i)); n != 1 {
			t.Errorf("%s: %d times in %d emails", number, n, len(mails))
		}
	}
}

func TestSharedMessagesOfOthersAreOutOfReach(t *testing.T) {
	s := start(t)
	a, b := s.tenant("acme"), s.tenant("other")
	ben := a.person("ben")
	id, _ := a.admin.document("x", nil, "internal")
	a.admin.share(id, obj{"user_id": ben.id})
	b.admin.want("404", "POST", "/documents/"+id+"/shares", obj{"user_id": b.person("eve").id})
	for _, p := range []person{a.admin, b.admin} {
		p.want("204", "POST", "/notifications/read", obj{"document_id": id})
		if p.messages("") != "" {
			t.Error(p.messages(""))
		}
	}
	if ben.unread() != 1 {
		t.Error("somebody else has read it")
	}
}

// The version before this one does not say that it knows these messages. It must not fail (ADR-047).
func TestOlderVersionDoesNotSeeSharedMessages(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	ben := a.person("ben")
	id, _ := a.admin.document("x", nil, "internal")
	a.admin.share(id, obj{"user_id": ben.id})
	app := testdb.Connect(t, s.db.URL("dms_app"))
	count := func(knows string) (n int) {
		t.Helper()
		tx, err := app.BeginTx(t.Context(), &sql.TxOptions{})
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback() //nolint:errcheck // nothing to keep
		for _, q := range []string{`SET LOCAL app.tenant_id = '` + a.id.String() + `'`, `SET LOCAL dms.knows = '` + knows + `'`} {
			if _, err := tx.ExecContext(t.Context(), q); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.QueryRowContext(t.Context(), `SELECT count(*) FROM notifications`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count("") != 0 || count("shared") != 1 {
		t.Error(count(""), count("shared"))
	}
}
