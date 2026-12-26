// Package mailtest is a mail server for tests.
package mailtest

import (
	"bufio"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Mail is one that the server has taken.
type Mail struct {
	ID, From, To, Subject, Text string
	Encrypted                   bool
	Login                       string
}

// Server can be switched off and on again. Its address stays the same.
type Server struct {
	Host, Port string
	TLS        *tls.Config // set it before the first connection

	t        *testing.T
	mu       sync.Mutex
	answer   func(to string) int
	listener net.Listener
	mails    []Mail
	open     []net.Conn
}

// New starts a server.
func New(t *testing.T) *Server {
	t.Helper()
	s := &Server{t: t, Host: "127.0.0.1", Port: "0", answer: func(string) int { return 0 }}
	s.On()
	t.Cleanup(s.Off)
	return s
}

// On listens again.
func (s *Server) On() {
	s.t.Helper()
	l, err := (&net.ListenConfig{}).Listen(s.t.Context(), "tcp", net.JoinHostPort(s.Host, s.Port))
	if err != nil {
		s.t.Fatal(err)
	}
	_, s.Port, _ = net.SplitHostPort(l.Addr().String())
	s.mu.Lock()
	s.listener = l
	s.mu.Unlock()
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.open = append(s.open, conn)
			s.mu.Unlock()
			go s.serve(conn)
		}
	}()
}

// Off ends all connections.
func (s *Server) Off() {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.listener.Close()
	for _, c := range s.open {
		_ = c.Close()
	}
	s.open = nil
}

// Respond sets the answer for each recipient: 0 to take the email, another code to refuse
// it, and -1 to take it and hang up without saying so.
func (s *Server) Respond(answer func(to string) int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answer = answer
}

func (s *Server) code(to string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answer(to)
}

// Taken returns the emails so far and forgets them.
func (s *Server) Taken() []Mail {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.mails
	s.mails = nil
	return all
}

// To returns the subjects of the emails to an address, sorted.
func To(mails []Mail, address string) string {
	var out []string
	for _, m := range mails {
		if m.To == address {
			out = append(out, m.Subject)
		}
	}
	slices.Sort(out)
	return strings.Join(out, " | ")
}

func (s *Server) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	in := bufio.NewReader(conn)
	say := func(format string, args ...any) { _, _ = fmt.Fprintf(conn, format+"\r\n", args...) }
	m := Mail{}
	say("220 test")
	for {
		line, err := in.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)
		switch verb, rest, _ := strings.Cut(line, " "); strings.ToUpper(verb) {
		case "EHLO", "HELO":
			if s.TLS != nil && !m.Encrypted {
				say("250-test")
				say("250 STARTTLS")
			} else {
				say("250-test")
				say("250 AUTH PLAIN")
			}
		case "STARTTLS":
			if s.TLS == nil {
				say("502 not here")
				continue
			}
			say("220 go")
			safe := tls.Server(conn, s.TLS)
			conn, in, m.Encrypted = safe, bufio.NewReader(safe), true
		case "AUTH":
			b, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(rest, "PLAIN "))
			m.Login = strings.ReplaceAll(string(b), "\x00", " ")
			say("235 ok")
		case "MAIL":
			m.From = between(rest)
			say("250 ok")
		case "RCPT":
			m.To = between(rest)
			if code := s.code(m.To); code > 0 {
				say("%d no mailbox %s", code, m.To)
			} else {
				say("250 ok")
			}
		case "DATA":
			say("354 go")
			var raw strings.Builder
			for {
				line, err := in.ReadString('\n')
				if err != nil {
					return
				}
				if line == ".\r\n" {
					break
				}
				raw.WriteString(strings.TrimPrefix(line, "."))
			}
			s.take(m, raw.String())
			if s.code(m.To) < 0 {
				return // the sender does not learn that it was taken
			}
			say("250 taken")
		case "RSET":
			say("250 ok")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("500 what")
		}
	}
}

func between(s string) string {
	_, s, _ = strings.Cut(s, "<")
	s, _, _ = strings.Cut(s, ">")
	return s
}

func (s *Server) take(m Mail, raw string) {
	parsed, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		s.t.Errorf("not an email: %v\n%s", err, raw)
		return
	}
	text, err := io.ReadAll(quotedprintable.NewReader(parsed.Body))
	if err != nil {
		s.t.Error(err)
	}
	m.ID, m.Text = parsed.Header.Get("Message-Id"), string(text)
	m.Subject, _ = (&mime.WordDecoder{}).DecodeHeader(parsed.Header.Get("Subject"))
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mails = append(s.mails, m)
}
