// Command tunnel stands in front of a program that cannot encrypt connections itself. Both
// share one network address, where the program only listens on 127.0.0.1 (ADR-043).
//
//	tunnel 8984=8983 ...     accept TLS on port 8984 and pass everything on to port 8983
//	tunnel check 8984        whether it accepts connections
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/encrypt"
)

func main() {
	args := os.Args[1:]
	if len(args) == 2 && args[0] == "check" {
		conn, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(context.Background(), "tcp", net.JoinHostPort("127.0.0.1", args[1])) //nolint:gosec // always this container
		if err != nil {
			os.Exit(1)
		}
		_ = conn.Close()
		return
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, log, args)
	stop()
	if err != nil {
		log.Error("stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, log *slog.Logger, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: tunnel PORT=INNER_PORT ... | check PORT")
	}
	settings, err := encrypt.Server(os.Getenv("DMS_TLS_FILE"))
	if err != nil {
		return err
	}
	var all sync.WaitGroup
	for _, arg := range args {
		port, inner, ok := strings.Cut(arg, "=")
		if !ok {
			return fmt.Errorf("%q must look like 8984=8983", arg)
		}
		l, err := (&net.ListenConfig{}).Listen(ctx, "tcp", ":"+port)
		if err != nil {
			return err
		}
		all.Go(func() { serve(ctx, l, settings, net.JoinHostPort("127.0.0.1", inner), log) })
	}
	log.InfoContext(ctx, "started")
	all.Wait()
	return nil
}

// serve ends with ctx. Open connections are then cut, like when the program behind ends.
func serve(ctx context.Context, l net.Listener, settings *tls.Config, to string, log *slog.Logger) {
	context.AfterFunc(ctx, func() { _ = l.Close() })
	for {
		conn, err := l.Accept()
		if ctx.Err() != nil {
			return
		}
		if err != nil { // too many open files, for example
			log.WarnContext(ctx, "cannot accept a connection", "error", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go pass(ctx, tls.Server(conn, settings), to)
	}
}

// half is a connection whose one direction can end before the other.
type half interface {
	net.Conn
	CloseWrite() error
}

func pass(ctx context.Context, from *tls.Conn, to string) {
	defer func() { _ = from.Close() }()
	start, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if from.HandshakeContext(start) != nil { // somebody without encryption, or who does not trust us
		return
	}
	conn, err := (&net.Dialer{}).DialContext(start, "tcp", to)
	if err != nil {
		return // whoever asks sees that the connection ends
	}
	inner := conn.(*net.TCPConn) //nolint:forcetypeassert,errcheck // by the network name above
	defer func() { _ = inner.Close() }()
	var both sync.WaitGroup
	move := func(dst, src half) {
		if _, err := io.Copy(dst, src); err != nil {
			_, _ = dst.Close(), src.Close()
			return
		}
		_ = dst.CloseWrite()
	}
	both.Go(func() { move(inner, from) })
	both.Go(func() { move(from, inner) })
	both.Wait()
}
