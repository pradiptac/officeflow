// Package clamav asks a ClamAV server whether a file contains malware.
package clamav

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

// Verdict is the answer for one file. The zero value means that nothing was found.
type Verdict struct {
	Malware   string // name of what was found
	Unchecked string // why the file could not be checked completely, for example a very deep archive
	Locked    bool   // it is or contains an archive with a password, so it could not be checked either
}

// Scanner knows the address of the server, like clamav:3311, which has a tunnel (ADR-043).
type Scanner struct {
	Address string
	Plain   bool // without encryption, on the same computer
}

const (
	limitPrefix  = "Heuristics.Limits.Exceeded" // needs AlertExceedsMax in clamd.conf
	lockedPrefix = "Heuristics.Encrypted"       // needs AlertEncryptedArchive
	idle         = 30 * time.Second             // for one block of the transfer
	scanTime     = 6 * time.Minute              // after the transfer; more than MaxScanTime in clamd.conf
)

// Scan sends the content to the server. Every error means "not checked", never "clean".
func (s Scanner) Scan(ctx context.Context, content io.Reader) (Verdict, error) {
	conn, stop, err := s.connect(ctx)
	if err != nil {
		return Verdict{}, err
	}
	defer stop()
	sent := transfer(conn, content)
	var source *sourceError
	if errors.As(sent, &source) {
		return Verdict{}, source.error
	}
	// The server ends the transfer early when a file is too big. Its answer says so.
	_ = conn.SetReadDeadline(time.Now().Add(scanTime))
	answer, err := readAnswer(conn)
	if err != nil {
		return Verdict{}, errors.Join(ctx.Err(), sent, fmt.Errorf("clamav: %w", err))
	}
	switch name, found := strings.CutSuffix(strings.TrimPrefix(answer, "stream: "), " FOUND"); {
	case strings.HasPrefix(answer, "INSTREAM size limit exceeded"):
		return Verdict{Unchecked: "file too large for the scanner"}, nil
	case sent != nil:
		return Verdict{}, fmt.Errorf("clamav: %w", sent)
	case answer == "stream: OK":
		return Verdict{}, nil
	case found && strings.HasPrefix(name, limitPrefix):
		return Verdict{Unchecked: name}, nil
	case found && strings.HasPrefix(name, lockedPrefix):
		return Verdict{Locked: true}, nil
	case found:
		return Verdict{Malware: name}, nil
	}
	return Verdict{}, fmt.Errorf("clamav answered %q", answer)
}

// Version returns the version of the program and of its signatures.
func (s Scanner) Version(ctx context.Context) (string, error) { return s.ask(ctx, "VERSION") }

// Fresh returns an error if the signatures are older than most. New ones come out every day.
func (s Scanner) Fresh(ctx context.Context, most time.Duration) error {
	version, err := s.Version(ctx) // ClamAV 1.5.5/28210/Mon Dec 14 07:24:13 2026
	if err != nil {
		return err
	}
	parts := strings.SplitN(version, "/", 3)
	if len(parts) != 3 {
		return fmt.Errorf("clamav has no signatures: %q", version)
	}
	made, err := time.Parse(time.ANSIC, parts[2])
	if err != nil {
		return fmt.Errorf("clamav says when its signatures were made in an unknown form: %w", err)
	}
	if age := time.Since(made); age > most {
		return fmt.Errorf("the signatures are %d days old", int(age.Hours()/24))
	}
	return nil
}

// Check tells whether the server answers.
func (s Scanner) Check(ctx context.Context) error {
	answer, err := s.ask(ctx, "PING")
	if err == nil && answer != "PONG" {
		err = fmt.Errorf("clamav answered %q", answer)
	}
	return err
}

func (s Scanner) ask(ctx context.Context, command string) (string, error) {
	conn, stop, err := s.connect(ctx)
	if err != nil {
		return "", err
	}
	defer stop()
	_ = conn.SetDeadline(time.Now().Add(idle))
	if _, err := io.WriteString(conn, "z"+command+"\x00"); err != nil {
		return "", err
	}
	return readAnswer(conn)
}

// connect opens a connection that breaks when ctx ends.
func (s Scanner) connect(ctx context.Context) (net.Conn, func(), error) {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	dial := (&tls.Dialer{NetDialer: dialer}).DialContext
	if s.Plain {
		dial = dialer.DialContext
	}
	conn, err := dial(ctx, "tcp", s.Address)
	if err != nil {
		return nil, nil, err
	}
	release := context.AfterFunc(ctx, func() { _ = conn.Close() })
	return conn, func() { release(); _ = conn.Close() }, nil
}

// sourceError is a failure to read the content, not a failure of the scanner.
type sourceError struct{ error }

func transfer(conn net.Conn, content io.Reader) error {
	if _, err := io.WriteString(conn, "zINSTREAM\x00"); err != nil {
		return err
	}
	block := make([]byte, 4+256<<10) // length, then content
	for {
		n, err := io.ReadFull(content, block[4:])
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return &sourceError{err}
		}
		binary.BigEndian.PutUint32(block, uint32(n)) //nolint:gosec // at most the size of the block
		_ = conn.SetWriteDeadline(time.Now().Add(idle))
		if _, err := conn.Write(block[:4+n]); err != nil {
			return err
		}
		if n == 0 { // a block of length 0 ends the transfer
			return nil
		}
	}
}

func readAnswer(conn net.Conn) (string, error) {
	answer, err := bufio.NewReader(io.LimitReader(conn, 4096)).ReadString(0)
	return strings.TrimSuffix(answer, "\x00"), err
}
