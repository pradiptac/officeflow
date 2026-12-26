package encrypt

import (
	"crypto/tls"
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func authority(t *testing.T) *Authority {
	t.Helper()
	return &Authority{Private: t.TempDir(), Shared: t.TempDir(), Owner: func(string, int) error { return nil }}
}

// trusts tells whether a program that knows this folder accepts the certificate of another.
func (a *Authority) trusts(t *testing.T, client, server, name string) bool {
	t.Helper()
	settings, err := Server(filepath.Join(a.Shared, server, "tls.pem"))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	b, err := os.ReadFile(filepath.Join(a.Shared, client, Trusted)) //nolint:gosec // our own folder
	if err != nil || !roots.AppendCertsFromPEM(b) {
		t.Fatal("no authority", err)
	}
	l, err := tls.Listen("tcp", "127.0.0.1:0", settings)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	go func() {
		if conn, err := l.Accept(); err == nil {
			_ = conn.(*tls.Conn).HandshakeContext(t.Context()) //nolint:forcetypeassert,errcheck // from tls.Listen
			_ = conn.Close()
		}
	}()
	d := tls.Dialer{Config: &tls.Config{RootCAs: roots, ServerName: name, MinVersion: tls.VersionTLS13}}
	conn, err := d.DialContext(t.Context(), "tcp", l.Addr().String())
	if err == nil {
		_ = conn.Close()
	}
	return err == nil
}

func TestCertificates(t *testing.T) {
	a := authority(t)
	for _, err := range []error{a.Open(false), a.Ensure(Program{Name: "solr"}), a.Ensure(Program{Name: "api", Hosts: []string{"program"}})} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if !a.trusts(t, "trust", "solr", "solr") || !a.trusts(t, "solr", "api", "api") || !a.trusts(t, "solr", "api", "program") {
		t.Error("our programs do not trust each other")
	}
	if a.trusts(t, "trust", "solr", "api") {
		t.Error("one program can pretend to be another")
	}
	other := authority(t)
	if err := other.Open(false); err != nil {
		t.Fatal(err)
	}
	if err := other.Ensure(Program{Name: "solr"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(other.Shared, "solr", "tls.pem"))
	stolen := filepath.Join(a.Shared, "stranger", "tls.pem")
	_ = write(stolen, b, 0o400)
	if a.trusts(t, "trust", "stranger", "solr") {
		t.Error("a certificate of another authority was accepted")
	}
	for _, name := range []string{"", "trust", "../x", "a.b", "A", "x/y"} {
		if a.Ensure(Program{Name: name}) == nil {
			t.Errorf("%q was accepted", name)
		}
	}
	end, err := FirstEnd(filepath.Join(a.Shared, Issued))
	if left := time.Until(end); err != nil || left > Validity || left < Validity-time.Hour {
		t.Error(left, err)
	}
	// Nobody but the owner can read a key, and the authority is nowhere among the programs.
	for _, file := range []string{filepath.Join(a.Shared, "solr", "tls.pem"), filepath.Join(a.Private, "ca.pem")} {
		if i, err := os.Stat(file); err != nil || i.Mode().Perm() != 0o400 {
			t.Error(file, i.Mode(), err)
		}
	}
}

func TestCertificatesAreKept(t *testing.T) {
	a := authority(t)
	read := func() string {
		b, err := os.ReadFile(filepath.Join(a.Shared, "solr", "tls.pem"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	again := func(renew bool, hosts ...string) string {
		if err := a.Open(renew); err != nil {
			t.Fatal(err)
		}
		if renew {
			return read()
		}
		if err := a.Ensure(Program{Name: "solr", Hosts: hosts}); err != nil {
			t.Fatal(err)
		}
		return read()
	}
	first := again(false)
	if again(false) != first {
		t.Error("a new certificate, although nothing has changed")
	}
	second := again(false, "search")
	if second == first || !a.trusts(t, "trust", "solr", "search") {
		t.Error("the new name is missing")
	}
	// After a new authority, programs that have started again and those that have not must trust each other.
	old := filepath.Join(a.Shared, "before", "tls.pem")
	_ = write(old, []byte(second), 0o400)
	if again(true) == second || !a.trusts(t, "trust", "solr", "search") || !a.trusts(t, "solr", "before", "solr") {
		t.Error("the change breaks connections")
	}
	again(true)
	if a.trusts(t, "solr", "before", "solr") {
		t.Error("the authority from two changes ago is still trusted")
	}
}

func TestLocal(t *testing.T) {
	for host, want := range map[string]bool{"localhost": true, "auth.localhost": true, "127.0.0.1": true, "::1": true, "solr": false, "localhost.example": false, "10.0.0.1": false, "": false} {
		if Local(host) != want {
			t.Error(host)
		}
	}
}
