package mailer

import (
	"crypto/tls"
	"crypto/x509"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/mailer/mailtest"
)

func TestConnectionIsEncrypted(t *testing.T) {
	plain := mailtest.New(t)
	s := Server{Host: plain.Host, Port: plain.Port, From: "dms@dms.example", StartTLS: true, User: "u", Password: "topsecret", Hello: "dms.example"}
	if _, err := s.Connect(t.Context()); err == nil || strings.Contains(err.Error(), "topsecret") {
		t.Errorf("a server without encryption: %v", err)
	}

	web := httptest.NewTLSServer(nil) // it has a certificate for 127.0.0.1
	defer web.Close()
	safe := mailtest.New(t)
	safe.TLS = &tls.Config{Certificates: web.TLS.Certificates, MinVersion: tls.VersionTLS12}
	s.Host, s.Port = safe.Host, safe.Port
	if _, err := s.Connect(t.Context()); err == nil {
		t.Error("an unknown certificate was accepted")
	}
	s.roots = x509.NewCertPool()
	s.roots.AddCert(web.Certificate())
	c, err := s.Connect(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	content, err := Email{ID: "1@dms.example", From: s.From, To: "a@example.org", Subject: "x", Text: "y"}.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Send("a@example.org", content); err != nil {
		t.Fatal(err)
	}
	if got := safe.Taken(); len(got) != 1 || !got[0].Encrypted || got[0].Login != " u topsecret" || got[0].From != s.From {
		t.Errorf("%+v", got)
	}
}

// Whatever a title contains, it stays a title.
func TestEmailIsWellFormed(t *testing.T) {
	server := mailtest.New(t)
	c, err := Server{Host: server.Host, Port: server.Port, From: "dms@dms.example", Hello: "dms.example"}.Connect(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, title := range []string{"Bericht für Zoë 你好", "a\r\nBcc: evil@example.org", "x=?", strings.Repeat("long ", 100) + "end", strings.Repeat("😀", 400), ".\r\nQUIT"} {
		e := Email{ID: "1@dms.example", From: "dms@dms.example", FromName: "Müller \"&\" <x@y> Co\r\nBcc: evil@example.org", To: "a@example.org", Subject: "To approve: " + title, Text: "first\r\n.\r\n" + title + "\r\n", Date: time.Now()}
		content, err := e.Bytes()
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
		if err := c.Send(e.To, content); err != nil {
			t.Fatal(err)
		}
		if got := server.Taken(); len(got) != 1 || strings.ReplaceAll(got[0].Subject, "= ?", "=?") != e.Subject || got[0].Text != e.Text || got[0].To != e.To {
			t.Errorf("sent %q, got %+v", title, got)
		}
	}
	if _, err := (Email{ID: "1\r\nBcc: x"}).Bytes(); err == nil {
		t.Error("a line break in a header was accepted")
	}
}
