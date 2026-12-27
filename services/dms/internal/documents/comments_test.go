package documents_test

import (
	"strings"
	"testing"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/mailer/mailtest"
)

func (p person) comment(document, words string) string {
	p.t.Helper()
	return p.want("201", "POST", "/documents/"+document+"/comments", obj{"text": words})["id"].(string)
}

// comments returns the authors and texts, the newest first. "-" are removed ones.
func (p person) comments(document string) string {
	p.t.Helper()
	var out []string
	for _, c := range p.want("200", "GET", "/documents/"+document+"/comments", nil)["comments"].([]any) {
		c := c.(obj)
		words := c["text"].(string)
		if c["removed_at"] != nil {
			words += "-" + c["removed_by"].(obj)["name"].(string)
		}
		if c["can_remove"].(bool) {
			words += "!"
		}
		out = append(out, c["author"].(obj)["name"].(string)+":"+words)
	}
	return strings.Join(out, " ")
}

func TestComments(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	owner, ben, eve := a.person("Olga"), a.person("Ben"), a.person("Eve")
	a.grant(a.role("documents.create"), owner, nil, "allow")
	id, _ := owner.document("Plan", nil, "confidential")
	other, _ := owner.document("Other", nil, "internal")
	path := "/documents/" + id
	owner.want("204", "POST", path+"/shares", obj{"user_id": ben.id})
	owner.want("204", "POST", path+"/shares", obj{"user_id": eve.id, "can_comment": false})

	for _, wrong := range []obj{{}, {"text": " \n\u00a0\u200d "}, {"text": strings.Repeat("ä", 4001)}, {"text": "a\u202eb"}, {"text": "a\x00"}, {"text": "x", "version": 2}, {"text": "x", "version": 0}, {"text": 1}} {
		ben.want("400", "POST", path+"/comments", wrong)
	}
	if got := ben.comments(id); got != "" {
		t.Fatal(got)
	}
	// Texts from word processors, and scripts that need invisible joiners.
	words := "Page 2:\u00a0wrong\r\n\r\n\tक्\u200dष 👩\u200d⚖️ <b>" + strings.Repeat("ä", 3960)
	out := ben.want("201", "POST", path+"/comments", obj{"text": "  " + words + "\n"})
	want := strings.NewReplacer("\u00a0", " ", "\r\n", "\n").Replace(words)
	if out["text"] != want || out["version"] != 1.0 || out["author"].(obj)["name"] != "Ben" || out["removed_at"] != nil || out["removed_by"] != nil || out["can_remove"] != true || out["created_at"] == nil {
		t.Errorf("%.200v", out)
	}
	eve.want("403", "POST", path+"/comments", obj{"text": "x"})
	if d := eve.get(id); d["can_comment"] != false || d["can_download"] != true || ben.get(id)["can_comment"] != true {
		t.Error("flags:", d["can_comment"], d["can_download"])
	}
	first := out["id"].(string)

	// It stays with its version. An older one can be named.
	owner.want("201", "POST", path+"/versions", obj{"upload_id": owner.upload("b", "stored")})
	if c := owner.want("201", "POST", path+"/comments", obj{"text": "new"}); c["version"] != 2.0 {
		t.Error(c)
	}
	if c := owner.want("201", "POST", path+"/comments", obj{"text": "old", "version": 1}); c["version"] != 1.0 {
		t.Error(c)
	}

	// People remove their own, and whoever manages the document all. The text is gone.
	mine := owner.want("200", "GET", path+"/comments?limit=1", nil)["comments"].([]any)[0].(obj)["id"].(string)
	ben.want("403", "DELETE", path+"/comments/"+mine, nil)
	eve.want("403", "DELETE", path+"/comments/"+first, nil)
	owner.want("404", "DELETE", "/documents/"+other+"/comments/"+first, nil) // of another document
	owner.want("404", "DELETE", path+"/comments/"+id, nil)
	owner.want("404", "DELETE", path+"/comments/x", nil)
	owner.want("204", "DELETE", path+"/comments/"+first, nil)
	ben.want("204", "DELETE", path+"/comments/"+first, nil) // already done, and by whom does not change
	if got := ben.comments(id); got != "Olga:old Olga:new Ben:-Olga" {
		t.Error(got)
	}
	if got := owner.comments(id); got != "Olga:old! Olga:new! Ben:-Olga" {
		t.Error(got)
	}
	if n := s.db.Count(t, `SELECT count(*) FROM document_comments WHERE text LIKE '%wrong%'`); n != 0 {
		t.Error("the text is still there")
	}
	last := ben.comment(id, "mine")
	owner.want("204", "POST", path+"/shares", obj{"user_id": ben.id, "can_comment": false})
	ben.want("403", "POST", path+"/comments", obj{"text": "x"})
	ben.want("204", "DELETE", path+"/comments/"+last, nil) // they can still take theirs back

	// The audit log says who did what, but not what was written.
	if got := s.one(`SELECT string_agg(action || ' ' || (details->>'version') , ',' ORDER BY id) FROM audit_logs WHERE action = 'document.commented'`); got != "document.commented 1,document.commented 2,document.commented 1,document.commented 2" {
		t.Error(got)
	}
	if got := s.one(`SELECT string_agg(concat(u.display_name, '>', a.display_name), ',' ORDER BY l.id) FROM audit_logs l JOIN users u ON u.id = l.actor_user_id JOIN users a ON a.id::text = l.details->>'author_id' WHERE action = 'document.comment_removed'`); got != "Olga>Ben,Ben>Ben" {
		t.Error(got)
	}
	if n := s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE details::text ~ 'wrong|mine'`); n != 0 {
		t.Error("texts in the audit log")
	}

	// In pages, and only to be read in the trash.
	page := owner.want("200", "GET", path+"/comments?limit=3", nil)
	rest := owner.want("200", "GET", path+"/comments?limit=3&cursor="+page["next_cursor"].(string), nil)
	if len(page["comments"].([]any)) != 3 || len(rest["comments"].([]any)) != 1 || rest["next_cursor"] != nil {
		t.Error(page, rest)
	}
	owner.want("400", "GET", path+"/comments?cursor=x", nil)
	owner.want("204", "DELETE", path, nil)
	owner.want("409", "POST", path+"/comments", obj{"text": "x"})
	owner.want("409", "DELETE", path+"/comments/"+mine, nil)
	if got := owner.comments(id); strings.Contains(got, "!") || !strings.Contains(got, "Olga:old") {
		t.Error(got)
	}
	ben.want("404", "GET", path+"/comments", nil)
}

// Reading needs only the right to see a document. Writing comes with everything but a share
// that does not allow it.
func TestWhoMayComment(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	finance := a.department("Finance", "FIN", nil)
	owner := a.person("Olga")
	a.grant(a.role("documents.create"), owner, nil, "allow")
	id, _ := owner.document("Offer", finance, "internal")
	path := "/documents/" + id
	owner.comment(id, "hello")
	share := func(with obj) {
		t.Helper()
		owner.want("204", "POST", path+"/shares", with)
	}
	for name, test := range map[string]struct {
		more func(p person)
		want string // write, read or nothing
	}{
		"only the share":     {func(person) {}, "read"},
		"a member":           {func(p person) { a.join(p, finance, false) }, "write"},
		"a role":             {func(p person) { a.grant(a.role("documents.view"), p, nil, "allow") }, "write"},
		"a role to edit":     {func(p person) { a.grant(a.role("documents.edit"), p, nil, "allow") }, "write"},
		"a role that denies": {func(p person) { a.grant(a.role("documents.view"), p, finance, "deny") }, "nothing"},
		"a share of a group": {func(p person) { share(obj{"group_id": a.group(p)}) }, "write"},
		"the same of a group": {func(p person) {
			share(obj{"group_id": a.group(p), "can_comment": false, "can_download": false})
		}, "read"},
		"a reader who may comment": {func(p person) { share(obj{"user_id": p.id, "can_download": false, "can_comment": true}) }, "write"},
		"an ended share": {func(p person) {
			group := a.group(p)
			share(obj{"group_id": group})
			s.db.Exec(t, `UPDATE document_shares SET expires_at = now() - interval '1 second' WHERE group_id = $1`, group)
		}, "read"},
		"a task": {func(p person) {
			o, _ := owner.document("Other", nil, "confidential")
			a.admin.start(o, a.admin.workflow(`[{"key": "a", "name": "A", "type": "approval", "mode": "any", "people": ["$1"], "can_reject": true}]`, nil, p))
			p.comment(o, "from a workflow")
		}, "read"},
	} {
		p := a.person(strings.ReplaceAll(name, " ", "-"))
		share(obj{"user_id": p.id, "can_comment": false})
		test.more(p)
		switch test.want {
		case "nothing":
			p.want("404", "GET", path+"/comments", nil)
			p.want("404", "POST", path+"/comments", obj{"text": "x"})
			continue
		case "read":
			p.want("403", "POST", path+"/comments", obj{"text": name})
		case "write":
			p.comment(id, name)
		}
		if got := p.comments(id); !strings.HasSuffix(got, "Olga:hello") || strings.Contains(got, ":"+name) != (test.want == "write") {
			t.Errorf("%s: %s", name, got)
		}
		if d := p.get(id); d["can_comment"] != (test.want == "write") {
			t.Errorf("%s: %v", name, d["can_comment"])
		}
	}
	owner.want("400", "POST", path+"/shares", obj{"user_id": a.admin.id, "can_edit": true, "can_comment": false})
	told := map[any]int{}
	for _, sh := range owner.want("200", "GET", path+"/shares", nil)["shares"].([]any) {
		told[sh.(obj)["can_comment"]]++
	}
	if told[true] != 2 || told[false] != 10 || s.one(`SELECT details->>'can_comment' FROM audit_logs WHERE action = 'document.shared' ORDER BY id LIMIT 1`) != "false" {
		t.Error(told)
	}
}

func TestMessagesAboutComments(t *testing.T) {
	s := start(t)
	a, server := s.tenant("acme"), mailtest.New(t)
	p := a.people("owner", "ben", "eve", "silent", "quiet")
	owner, ben, eve, silent, quiet := p[0], p[1], p[2], p[3], p[4]
	a.grant(a.role("documents.create"), owner, nil, "allow")
	id, number := owner.document("Lease", nil, "confidential")
	for _, x := range p[1:] {
		owner.want("204", "POST", "/documents/"+id+"/shares", obj{"user_id": x.id})
	}
	s.forget()
	all := func() string {
		t.Helper()
		var out []string
		for _, x := range p {
			out = append(out, x.messages(""))
		}
		return strings.Join(out, "/")
	}
	first := ben.comment(id, "please look")
	if got := all(); got != "comment*////" {
		t.Error("the owner, not the author, and nobody who has not written:", got)
	}
	eve.comment(id, "me too")
	m := owner.want("200", "GET", "/notifications", nil)["notifications"].([]any)
	if got := all(); got != "comment*/comment*///" || len(m) != 1 {
		t.Error("one message for all that is new:", got)
	}
	if m := m[0].(obj); m["comments"] != 2.0 || m["from"].(obj)["name"] != "ben" || m["instance_id"] != nil || m["workflow"] != "" || m["state"] != "" || m["task"] != nil || m["document"].(obj)["title"] != "Lease" {
		t.Error(m)
	}
	if err := s.mail(server); err != nil {
		t.Fatal(err)
	}
	mails := server.Taken()
	if got := mailtest.To(mails, owner.address()) + "/" + mailtest.To(mails, ben.address()); got != "New comment: "+number+"/New comment: "+number || len(mails) != 2 {
		t.Error("emails:", got, len(mails))
	}
	for _, m := range mails {
		if strings.Contains(m.Text, "Lease") || strings.Contains(m.Text, "look") || strings.Contains(m.Text, "me too") || strings.Contains(m.Text, "eve") || !strings.Contains(m.Text, "/documents/"+id) {
			t.Error("an email says too much, or too little:", m.Text)
		}
	}

	// The first one is removed. The message stands for the second.
	ben.want("204", "DELETE", "/documents/"+id+"/comments/"+first, nil)
	if m := owner.want("200", "GET", "/notifications", nil)["notifications"].([]any)[0].(obj); m["comments"] != 1.0 || m["from"].(obj)["name"] != "eve" || m["unread"] != true {
		t.Error(m)
	}
	// After reading, a new one makes a new message, and the old one does not grow.
	owner.want("204", "POST", "/notifications/read", obj{"document_id": id})
	ben.comment(id, "again")
	last := ben.comment(id, "and again")
	m = owner.want("200", "GET", "/notifications", nil)["notifications"].([]any)
	if len(m) != 2 || m[0].(obj)["comments"] != 2.0 || m[1].(obj)["comments"] != 1.0 || m[1].(obj)["unread"] != false || owner.unread() != 1 {
		t.Error(m)
	}
	// Nothing is left to read: no message, no email.
	ben.want("204", "DELETE", "/documents/"+id+"/comments/"+last, nil)
	ben.want("204", "DELETE", "/documents/"+id+"/comments/"+ben.want("200", "GET", "/documents/"+id+"/comments?limit=2", nil)["comments"].([]any)[1].(obj)["id"].(string), nil)
	if m := owner.want("200", "GET", "/notifications", nil)["notifications"].([]any)[0].(obj); owner.unread() != 0 || m["current"] != false || m["from"] != nil || m["comments"] != 0.0 {
		t.Error(m)
	}
	// Somebody who does not want these emails, and one who may no longer see it.
	silent.comment(id, "silent")
	quiet.comment(id, "quiet")
	silent.want("204", "PUT", "/notification-settings", obj{"email_tasks": true, "email_results": true, "email_comments": false, "email_shares": true})
	if err := s.mail(server); err != nil {
		t.Fatal(err)
	}
	server.Taken()
	for _, x := range p {
		x.want("204", "POST", "/notifications/read", obj{"document_id": id})
	}
	a.grant(a.role("documents.view"), eve, nil, "deny")
	before := eve.messages("")
	s.db.Exec(t, `UPDATE users SET status = 'disabled' WHERE id = $1`, quiet.id.String())
	owner.comment(id, "from the owner")
	if silent.messages("?show=unread") != "comment*" || ben.messages("?show=unread") != "comment*" || eve.messages("") != before || owner.messages("?show=unread") != "" {
		t.Error("who gets it:", all())
	}
	if n := s.db.Count(t, `SELECT count(*) FROM notifications WHERE user_id = $1 AND read_at IS NULL`, quiet.id.String()); n != 0 {
		t.Error("somebody who is gone got a message")
	}
	if err := s.mail(server); err != nil {
		t.Fatal(err)
	}
	if mails := server.Taken(); len(mails) != 1 || mails[0].To != ben.address() {
		t.Errorf("%+v", mails)
	}
	if m := eve.want("200", "GET", "/notifications", nil)["notifications"].([]any)[0].(obj); m["document"] != nil || m["from"] != nil || m["comments"] != 0.0 {
		t.Error("what happens there now is not for them:", m)
	}
}

// Many write at once, and everybody gets exactly one message.
func TestCommentsAtTheSameTime(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	id, _ := a.admin.document("Busy", nil, "internal")
	p := a.people("a", "b", "c", "d")
	for _, x := range p {
		a.admin.want("204", "POST", "/documents/"+id+"/shares", obj{"user_id": x.id})
		x.comment(id, "first")
	}
	for _, x := range append(p, a.admin) {
		x.want("204", "POST", "/notifications/read", obj{"document_id": id})
	}
	if got := many(16, func(i int) int { return p[i%4].send("POST", "/documents/"+id+"/comments", obj{"text": "x"}).Code }); got[201] != 16 {
		t.Fatal(got)
	}
	for i, x := range append(p, a.admin) {
		want := 12.0
		if i == 4 {
			want = 16
		}
		m := x.want("200", "GET", "/notifications?show=unread", nil)["notifications"].([]any)
		if len(m) != 1 || m[0].(obj)["comments"].(float64) > 16 || i == 4 && m[0].(obj)["comments"] != want || i < 4 && m[0].(obj)["comments"].(float64) > want {
			t.Error(i, len(m), m)
		}
	}
	// held stops all at the same place in the middle, so that it does not depend on luck.
	held := func(lock, row string, f func(i int) int) map[int]int {
		t.Helper()
		hold, err := s.db.Owner.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer hold.Rollback() //nolint:errcheck // only after a failure
		if _, err := hold.Exec(lock, row); err != nil {
			t.Fatal(err)
		}
		done := make(chan map[int]int, 1)
		go func() { done <- many(3, f) }()
		s.waiting(3)
		if err := hold.Rollback(); err != nil {
			t.Fatal(err)
		}
		return <-done
	}
	for _, x := range append(p, a.admin) {
		x.want("204", "POST", "/notifications/read", obj{"document_id": id})
	}
	if got := held(`SELECT FROM documents WHERE id = $1 FOR NO KEY UPDATE`, id, func(i int) int {
		return p[i].send("POST", "/documents/"+id+"/comments", obj{"text": "x"}).Code
	}); got[201] != 3 {
		t.Error(got)
	}
	if n := len(strings.Fields(a.admin.messages("?show=unread"))); n != 1 {
		t.Error("messages for the owner:", n)
	}
	// Several people remove the same one: it happened once.
	last := a.admin.comment(id, "last")
	if got := held(`SELECT FROM document_comments WHERE id = $1 FOR UPDATE`, last, func(int) int {
		return a.admin.send("DELETE", "/documents/"+id+"/comments/"+last, nil).Code
	}); got[204] != 3 {
		t.Error(got)
	}
	if n := s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action = 'document.comment_removed'`); n != 1 {
		t.Error("removed", n, "times")
	}
}

func TestCommentsOfOthersAreOutOfReach(t *testing.T) {
	s := start(t)
	a, b := s.tenant("acme"), s.tenant("other")
	id, _ := a.admin.document("Secret", nil, "internal")
	c := a.admin.comment(id, "secret")
	mine, _ := b.admin.document("Mine", nil, "internal")
	b.admin.want("404", "GET", "/documents/"+id+"/comments", nil)
	b.admin.want("404", "POST", "/documents/"+id+"/comments", obj{"text": "x"})
	b.admin.want("404", "DELETE", "/documents/"+id+"/comments/"+c, nil)
	b.admin.want("404", "DELETE", "/documents/"+mine+"/comments/"+c, nil)
	a.person("stranger").want("404", "GET", "/documents/"+id+"/comments", nil)
	if a.admin.comments(id) != "admin:secret!" {
		t.Error(a.admin.comments(id))
	}
}
