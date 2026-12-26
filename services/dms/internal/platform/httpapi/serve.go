package httpapi

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"
)

const drainTimeout = 20 * time.Second

// NewServer returns a server with time limits for slow clients.
func NewServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}
}

// Listen runs one server, with encryption if it has a certificate.
func Listen(s *http.Server) error {
	if s.TLSConfig == nil {
		return s.ListenAndServe()
	}
	// The time limits of a server and of single requests are made for HTTP/1.
	s.Protocols = new(http.Protocols)
	s.Protocols.SetHTTP1(true)
	return s.ListenAndServeTLS("", "")
}

// Encrypted adds a certificate, or none if there is none.
func Encrypted(s *http.Server, settings *tls.Config) *http.Server {
	s.TLSConfig = settings
	return s
}

// Serve runs the servers until ctx ends or one of them fails. Running requests are finished.
func Serve(ctx context.Context, log *slog.Logger, servers ...*http.Server) (err error) {
	failed := make(chan error, len(servers))
	for _, s := range servers {
		go func() {
			if err := Listen(s); !errors.Is(err, http.ErrServerClosed) {
				failed <- fmt.Errorf("listen on %s: %w", s.Addr, err)
			}
		}()
	}
	log.InfoContext(ctx, "started", "address", servers[0].Addr)
	select {
	case err = <-failed:
	case <-ctx.Done():
		log.InfoContext(ctx, "stopping")
	}
	drain, cancel := context.WithTimeout(context.WithoutCancel(ctx), drainTimeout) // although ctx has ended
	defer cancel()
	for _, s := range servers {
		err = errors.Join(err, s.Shutdown(drain))
	}
	return err
}
