package clamav_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/pradiptac/officeflow/services/dms/internal/clamav"
)

// server speaks the protocol. It takes at most limit bytes, like the real one, and gives this answer.
func server(t *testing.T, limit int, answer func(content []byte) string) clamav.Scanner {
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				r := bufio.NewReader(conn)
				if command, err := r.ReadString(0); err != nil || command != "zINSTREAM\x00" {
					return
				}
				var content []byte
				for {
					var n uint32
					if binary.Read(r, binary.BigEndian, &n) != nil {
						return
					}
					if n == 0 {
						break
					}
					if len(content)+int(n) > limit {
						_, _ = io.WriteString(conn, "INSTREAM size limit exceeded. ERROR\x00")
						_ = conn.(*net.TCPConn).CloseWrite()
						_, _ = io.Copy(io.Discard, r)
						return
					}
					block := make([]byte, n)
					if _, err := io.ReadFull(r, block); err != nil {
						return
					}
					content = append(content, block...)
				}
				if a := answer(content); a != "" {
					_, _ = io.WriteString(conn, a+"\x00")
				}
			}()
		}
	}()
	return clamav.Scanner{Address: l.Addr().String(), Plain: true}
}

func TestScan(t *testing.T) {
	content := bytes.Repeat([]byte("0123456789abcdef"), 50_000) // more than one block, not a multiple of it
	for answer, want := range map[string]clamav.Verdict{
		"stream: OK":                         {},
		"stream: Win.Test.EICAR_HDB-1 FOUND": {Malware: "Win.Test.EICAR_HDB-1"},
		"stream: Heuristics.Limits.Exceeded.MaxRecursion FOUND": {Unchecked: "Heuristics.Limits.Exceeded.MaxRecursion"},
		"stream: Heuristics.Encrypted.Zip FOUND":                {Locked: true},
	} {
		var got []byte
		s := server(t, 1<<30, func(c []byte) string { got = c; return answer })
		verdict, err := s.Scan(t.Context(), bytes.NewReader(content))
		if err != nil || verdict != want || !bytes.Equal(got, content) {
			t.Errorf("%s: %+v, %v, %d bytes", answer, verdict, err, len(got))
		}
	}
	verdict, err := server(t, 300_000, nil).Scan(t.Context(), bytes.NewReader(content))
	if err != nil || verdict.Unchecked == "" {
		t.Errorf("too large: %+v, %v", verdict, err)
	}
}

// Whatever goes wrong, the answer must never look like "clean".
func TestFailureIsNeverClean(t *testing.T) {
	for _, answer := range []string{"", "stream: Can't allocate memory ERROR", "OK", "stream: OK later", "UNKNOWN COMMAND"} {
		if v, err := server(t, 100, func([]byte) string { return answer }).Scan(t.Context(), strings.NewReader("x")); err == nil {
			t.Errorf("%q gives %+v", answer, v)
		}
	}
	ok := func([]byte) string { return "stream: OK" }
	broken := errors.New("disk")
	if _, err := server(t, 100, ok).Scan(t.Context(), io.MultiReader(strings.NewReader("half"), iotest.ErrReader(broken))); !errors.Is(err, broken) {
		t.Errorf("interrupted content: %v", err)
	}
	if _, err := (clamav.Scanner{Address: "127.0.0.1:1", Plain: true}).Scan(t.Context(), strings.NewReader("x")); err == nil {
		t.Error("no server, but a verdict")
	}
	ctx, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer stop()
	if _, err := server(t, 100, func([]byte) string { time.Sleep(2 * time.Second); return "stream: OK" }).Scan(ctx, strings.NewReader("x")); err == nil {
		t.Error("the end of the context was ignored")
	}
}

func TestFreshSignatures(t *testing.T) {
	day := 24 * time.Hour
	for answer, fresh := range map[string]bool{
		"ClamAV 1.5.5/28210/" + time.Now().Add(-day).UTC().Format(time.ANSIC):   true,
		"ClamAV 1.5.5/28210/" + time.Now().Add(-4*day).UTC().Format(time.ANSIC): false,
		"ClamAV 1.5.5":                   false,
		"ClamAV 1.5.5/28210/yesterday":   false,
		"ClamAV 1.5.5/28210/2026-12-14/": false,
	} {
		l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = bufio.NewReader(conn).ReadString(0)
			_, _ = io.WriteString(conn, answer+"\x00")
			_ = conn.Close()
		}()
		if err := (clamav.Scanner{Address: l.Addr().String(), Plain: true}).Fresh(t.Context(), 3*day); (err == nil) != fresh {
			t.Errorf("%s: %v", answer, err)
		}
		_ = l.Close()
	}
}
