// Package mailer hands emails to a mail server.
package mailer

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"
)

// Server is how the DMS reaches the mail server.
type Server struct {
	Host           string
	Port           string
	From           string         // only the address
	StartTLS       bool           // without it nothing is encrypted; config allows that only in development
	User, Password string         // empty: no login
	Hello          string         // the name of the DMS
	roots          *x509.CertPool // for tests; nil: those of the system
}

const mailTimeout = 20 * time.Second // for connecting, and for each email

// Refused is the answer of a mail server that works but does not take this email.
type Refused struct {
	code int
}

func (r Refused) Error() string { return fmt.Sprintf("the mail server answered %d", r.code) }

// Forever says that the same email will not be taken later either.
func (r Refused) Forever() bool { return r.code >= 500 }

// Connection sends one email after the other.
type Connection struct {
	client *smtp.Client
	conn   net.Conn
	from   string
}

// Connect errors never contain the password: the server does not repeat it.
func (s Server) Connect(ctx context.Context) (_ *Connection, err error) {
	dialer := net.Dialer{Timeout: mailTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(s.Host, s.Port))
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = conn.Close()
		}
	}()
	if err := conn.SetDeadline(time.Now().Add(mailTimeout)); err != nil {
		return nil, err
	}
	c, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		return nil, err
	}
	if err := c.Hello(s.Hello); err != nil {
		return nil, err
	}
	if s.StartTLS { // refuses servers that do not offer it
		if err := c.StartTLS(&tls.Config{ServerName: s.Host, RootCAs: s.roots, MinVersion: tls.VersionTLS12}); err != nil {
			return nil, fmt.Errorf("start TLS: %w", err)
		}
	}
	if s.User != "" {
		if err := c.Auth(smtp.PlainAuth("", s.User, s.Password, s.Host)); err != nil {
			return nil, fmt.Errorf("sign in: %w", err)
		}
	}
	return &Connection{c, conn, s.From}, nil
}

// Send returns Refused if the connection can still be used for other emails.
func (c *Connection) Send(to string, content []byte) error {
	if err := c.conn.SetDeadline(time.Now().Add(mailTimeout)); err != nil {
		return err
	}
	err := func() error {
		if err := c.client.Mail(c.from); err != nil {
			return err
		}
		if err := c.client.Rcpt(to); err != nil {
			return err
		}
		w, err := c.client.Data()
		if err != nil {
			return err
		}
		if _, err := w.Write(content); err != nil {
			return err
		}
		return w.Close() // only now the server has taken it
	}()
	answer, ok := errors.AsType[*textproto.Error](err) // the text can contain the address
	if !ok {
		return err
	}
	if answer.Code == 421 || c.client.Reset() != nil { // it closes the connection
		return fmt.Errorf("the mail server ended the connection after %d", answer.Code)
	}
	return Refused{answer.Code}
}

// Close ends the connection.
func (c *Connection) Close() {
	_ = c.conn.SetDeadline(time.Now().Add(2 * time.Second))
	if c.client.Quit() != nil {
		_ = c.conn.Close()
	}
}

// Email is what is sent. ID stays the same when it is sent again, so that mail programs
// can recognise a second copy.
type Email struct {
	ID, From, FromName, To string
	Subject, Text          string
	Date                   time.Time
}

// Bytes is the email as it is sent.
func (e Email) Bytes() ([]byte, error) {
	var out bytes.Buffer
	for _, h := range [][2]string{
		{"Date", e.Date.Format(time.RFC1123Z)},
		{"Message-ID", "<" + e.ID + ">"},
		{"From", (&mail.Address{Name: e.FromName, Address: e.From}).String()},
		{"To", (&mail.Address{Address: e.To}).String()},
		{"Subject", mime.QEncoding.Encode("utf-8", strings.ReplaceAll(e.Subject, "=?", "= ?"))}, // "=?" would begin an encoded word,
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
		{"Auto-Submitted", "auto-generated"}, // no "out of office" answers
		{"X-Auto-Response-Suppress", "All"},
	} {
		if strings.ContainsAny(h[1], "\r\n") {
			return nil, fmt.Errorf("line break in %s", h[0]) // must never add a header
		}
		// Lines have a limit of 998 bytes, so encoded words go on separate ones.
		out.WriteString(h[0] + ": " + strings.ReplaceAll(h[1], "?= =?", "?=\r\n =?") + "\r\n")
	}
	out.WriteString("\r\n")
	w := quotedprintable.NewWriter(&out)
	if _, err := w.Write([]byte(e.Text)); err != nil {
		return nil, err
	}
	return out.Bytes(), w.Close()
}
