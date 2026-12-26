package httpapi

import (
	"context"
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

// Serve runs the servers until ctx ends or one of them fails. Running requests are finished.
func Serve(ctx context.Context, log *slog.Logger, servers ...*http.Server) (err error) {
	failed := make(chan error, len(servers))
	for _, s := range servers {
		go func() {
			if err := s.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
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
