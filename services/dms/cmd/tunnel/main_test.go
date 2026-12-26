package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/encrypt"
)

func TestTunnel(t *testing.T) {
	shared := t.TempDir()
	a := encrypt.Authority{Private: t.TempDir(), Shared: shared, Owner: func(string, int) error { return nil }}
	if err := a.Open(false); err != nil {
		t.Fatal(err)
	}
	if err := a.Ensure(encrypt.Program{Name: "clamav"}); err != nil {
		t.Fatal(err)
	}
	listen := func() net.Listener {
		l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		return l
	}
	// The program behind answers after the question has ended.
	program := listen()
	go func() {
		for {
			conn, err := program.Accept()
			if err != nil {
				return
			}
			b, _ := io.ReadAll(conn)
			_, _ = io.WriteString(conn, "got "+strings.ToUpper(string(b)))
			_ = conn.Close()
		}
	}()
	settings, err := encrypt.Server(filepath.Join(shared, "clamav", "tls.pem"))
	if err != nil {
		t.Fatal(err)
	}
	front := listen()
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() {
		serve(ctx, front, settings, program.Addr().String(), slog.New(slog.DiscardHandler))
		close(ended)
	}()
	b, _ := os.ReadFile(filepath.Join(shared, "trust", encrypt.Trusted)) //nolint:gosec // our own folder
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(b)
	question := strings.Repeat("question ", 100_000)
	conn, err := tls.Dial("tcp", front.Addr().String(), &tls.Config{RootCAs: roots, ServerName: "clamav", MinVersion: tls.VersionTLS13})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, question); err != nil {
		t.Fatal(err)
	}
	if err := conn.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if answer, err := io.ReadAll(conn); err != nil || string(answer) != "got "+strings.ToUpper(question) {
		t.Errorf("%d bytes, %v", len(answer), err)
	}
	_ = conn.Close()

	plain, err := net.Dial("tcp", front.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(plain, "PING\nmore than a TLS header\n")
	_ = plain.SetReadDeadline(time.Now().Add(10 * time.Second))
	if answer, _ := io.ReadAll(plain); strings.Contains(string(answer), "got") {
		t.Error("a connection without encryption came through")
	}
	_ = plain.Close()

	// If the program is away, the connection ends at once.
	_ = program.Close()
	conn, err = tls.Dial("tcp", front.Addr().String(), &tls.Config{RootCAs: roots, ServerName: "clamav", MinVersion: tls.VersionTLS13})
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.ReadAll(conn); os.IsTimeout(err) {
		t.Error("the connection stays open")
	}
	stop()
	<-ended
}

func TestWrongSettings(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	if run(t.Context(), log, nil) == nil {
		t.Error("nothing to do, and no error")
	}
	t.Setenv("DMS_TLS_FILE", filepath.Join(t.TempDir(), "none.pem"))
	if run(t.Context(), log, []string{"1=2"}) == nil {
		t.Error("it started without a certificate")
	}
}
