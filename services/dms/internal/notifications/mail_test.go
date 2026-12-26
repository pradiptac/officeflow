package notifications

import (
	"crypto/tls"
	"crypto/x509"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/notifications/mailtest"
)

func TestConnectionIsEncrypted(t *testing.T) {
	plain := mailtest.New(t)
	s := Server{Host: plain.Host, Port: plain.Port, From: "dms@dms.example", StartTLS: true, User: "u", Password: "topsecret", Hello: "dms.example"}
	if _, err := s.connect(t.Context()); err == nil || strings.Contains(err.Error(), "topsecret") {
		t.Errorf("a server without encryption: %v", err)
	}

	web := httptest.NewTLSServer(nil) // it has a certificate for 127.0.0.1
	defer web.Close()
	safe := mailtest.New(t)
	safe.TLS = &tls.Config{Certificates: web.TLS.Certificates, MinVersion: tls.VersionTLS12}
	s.Host, s.Port = safe.Host, safe.Port
	if _, err := s.connect(t.Context()); err == nil {
		t.Error("an unknown certificate was accepted")
	}
	s.roots = x509.NewCertPool()
	s.roots.AddCert(web.Certificate())
	c, err := s.connect(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	content, err := email{ID: "1@dms.example", From: s.From, To: "a@example.org", Subject: "x", Text: "y"}.bytes()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.send("a@example.org", content); err != nil {
		t.Fatal(err)
	}
	if got := safe.Taken(); len(got) != 1 || !got[0].Encrypted || got[0].Login != " u topsecret" || got[0].From != s.From {
		t.Errorf("%+v", got)
	}
}

// Whatever a title contains, it stays a title.
func TestEmailIsWellFormed(t *testing.T) {
	server := mailtest.New(t)
	c, err := Server{Host: server.Host, Port: server.Port, From: "dms@dms.example", Hello: "dms.example"}.connect(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	for _, title := range []string{"Bericht für Zoë 你好", "a\r\nBcc: evil@example.org", "x=?", strings.Repeat("long ", 100) + "end", strings.Repeat("😀", 400), ".\r\nQUIT"} {
		e := email{ID: "1@dms.example", From: "dms@dms.example", FromName: "Müller \"&\" <x@y> Co\r\nBcc: evil@example.org", To: "a@example.org", Subject: "To approve: " + title, Text: "first\r\n.\r\n" + title + "\r\n", Date: time.Now()}
		content, err := e.bytes()
		if err != nil {
			t.Fatal(err)
		}
		if header, _, _ := strings.Cut(string(content), "\r\n\r\n"); strings.Contains(header, "\nBcc") || !strings.Contains(header, "\r\nFrom: ") || !strings.Contains(header, "<dms@dms.example>\r\n") {
			t.Errorf("headers:\n%s", header)
		}
		for line := range strings.Lines(string(content)) {
			if len(line) > 998 {
				t.Errorf("a line with %d bytes", len(line))
			}
		}
		if err := c.send(e.To, content); err != nil {
			t.Fatal(err)
		}
		if got := server.Taken(); len(got) != 1 || strings.ReplaceAll(got[0].Subject, "= ?", "=?") != e.Subject || got[0].Text != e.Text || got[0].To != e.To {
			t.Errorf("sent %q, got %+v", title, got)
		}
	}
	if _, err := (email{ID: "1\r\nBcc: x"}).bytes(); err == nil {
		t.Error("a line break in a header was accepted")
	}
}

func TestWords(t *testing.T) {
	id := uuid.NewV7()
	base := facts{number: "2026-1", title: "Lease", document: &id, about: &id, tenant: "Acme", url: func(p string) string { return "https://acme.dms.example" + p }}
	for _, c := range []struct {
		change        func(*facts)
		subject, text string
	}{
		{func(f *facts) { f.kind, f.task, f.step, f.due = Task, "approve", "Legal check", "3 January 2027" }, "To approve: 2026-1 Lease", "Due on: 3 January 2027"},
		{func(f *facts) { f.kind, f.task, f.title = Task, "review", "" }, "To review: 2026-1", "Document: 2026-1\r\n"},
		{func(f *facts) { f.kind, f.task, f.escalated = Task, "approve", true }, "To approve: 2026-1 Lease", "others have not answered"},
		{func(f *facts) { f.kind, f.task = Task, "correct" }, "To correct: 2026-1 Lease", "sent back to you"},
		{func(f *facts) { f.kind, f.task = Overdue, "approve" }, "Overdue, to approve: 2026-1 Lease", "This is overdue. Please approve"},
		{func(f *facts) { f.kind = Overdue }, "Overdue: 2026-1 Lease", "An answer about this document is overdue"},
		{func(f *facts) { f.kind, f.document = Ending, nil }, "Retention periods end soon", "https://acme.dms.example/documents?place=ending\r\n"},
		{func(f *facts) { f.kind, f.document = EndingOwn, nil }, "Retention periods of your documents end soon", "/documents?place=my-ending"},
		{func(f *facts) { f.kind, f.document = Destruction, nil }, "To approve: destroy documents", "https://acme.dms.example/retention/destruction/" + id.String()},
		{func(f *facts) { f.kind, f.document, f.state = DestructionAnswer, nil, "rejected" }, "Rejected: destroy documents", "They stay."},
		{func(f *facts) { f.kind, f.document, f.destroyed = DestructionOwn, nil, "3 January 2027" }, "Documents of yours will be destroyed", "not before 3 January 2027."},
		{func(f *facts) { f.kind = Stuck }, "Nobody found: 2026-1 Lease", "https://acme.dms.example/workflows/" + id.String()},
		{func(f *facts) { f.kind = Comment }, "New comment: 2026-1 Lease", "Somebody has written a comment"},
		{func(f *facts) { f.kind, f.state = Finished, "rejected" }, "Rejected: 2026-1 Lease", "has ended: rejected.\r\n"},
		{func(f *facts) { f.kind, f.state, f.title = Finished, "approved", strings.Repeat("ä", 500) }, "Approved: 2026-1 " + strings.Repeat("ä", 132) + "…", strings.Repeat("ä", 500)},
	} {
		f := base
		c.change(&f)
		if subject, text := f.words(); subject != c.subject || !strings.Contains(text, c.text) || !strings.Contains(text, "https://acme.dms.example/messages") {
			t.Errorf("%s\n%s", subject, text)
		}
	}
}
