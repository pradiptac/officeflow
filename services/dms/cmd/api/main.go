// Command api serves the DMS API.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/valkey-io/valkey-go"

	"github.com/pradiptac/officeflow/services/dms/internal/identity"
	"github.com/pradiptac/officeflow/services/dms/internal/organization"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/config"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/health"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

const (
	checkInterval = 3 * time.Second
	checkTimeout  = 2 * time.Second
	drainTimeout  = 20 * time.Second
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}
	if err := run(); err != nil {
		slog.New(slog.NewJSONHandler(os.Stdout, nil)).Error("stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.LoadAPI()
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	nc, err := nats.Connect(cfg.NATSURL, nats.Name("dms-api"), nats.RetryOnFailedConnect(true), nats.MaxReconnects(-1))
	if err != nil {
		return errors.New("NATS settings are not valid") // the original error can contain the token
	}
	defer nc.Close()
	vk := &valkeyCheck{url: cfg.ValkeyURL}
	defer vk.close()

	monitor := health.NewMonitor(log, checkTimeout,
		health.Check{Name: "postgres", Required: true, Run: db.Ping},
		health.Check{Name: "valkey", Run: vk.run},
		health.Check{Name: "nats", Run: nc.FlushWithContext},
		health.Check{Name: "solr", Run: solrCheck(cfg.SolrURL)},
	)
	checksDone := make(chan struct{})
	go func() { monitor.Run(ctx, checkInterval); close(checksDone) }()
	defer func() { stop(); <-checksDone }() // before the connections above are closed

	users := identity.New(db, tenancy.NewDirectory(db, cfg.BaseURL), cfg.BaseURL, cfg.RealmsURL, cfg.Keys, log)
	public := newServer(cfg.ListenAddr, httpapi.NewHandler(log, users.Guard, routes(monitor, users, organization.New(db, cfg.BaseURL, cfg.RealmsURL, cfg.Keys, log))))
	internal := newServer(cfg.InternalAddr, internalHandler(monitor))
	failed := make(chan error, 2)
	for _, s := range []*http.Server{public, internal} {
		go func() {
			if err := s.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				failed <- fmt.Errorf("listen on %s: %w", s.Addr, err)
			}
		}()
	}
	log.Info("started", "address", cfg.ListenAddr)

	select {
	case err = <-failed:
	case <-ctx.Done():
		log.Info("stopping")
	}
	// Finish running requests, even though ctx has ended.
	drain, cancel := context.WithTimeout(context.WithoutCancel(ctx), drainTimeout)
	defer cancel()
	return errors.Join(err, public.Shutdown(drain), internal.Shutdown(drain))
}

func newServer(addr string, h http.Handler) *http.Server {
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

// routes must match api/openapi/openapi.yaml; a test compares them.
func routes(m *health.Monitor, users *identity.Service, org *organization.Service) []httpapi.Route {
	return append(slices.Concat(users.Routes(), org.Routes()), httpapi.Route{
		Pattern: "GET /api/v1/system/status", Access: httpapi.Public,
		Handler: func(w http.ResponseWriter, _ *http.Request) error {
			// Only the overall state: which services run behind it is nobody's business.
			httpapi.WriteJSON(w, http.StatusOK, map[string]health.Status{"status": m.Report().Status})
			return nil
		},
	})
}

func internalHandler(m *health.Monitor) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		report, status := m.Report(), http.StatusOK
		if report.Status == health.Unavailable {
			status = http.StatusServiceUnavailable
		}
		httpapi.WriteJSON(w, status, report)
	})
	return mux
}

// healthcheck is used by the container, whose image has no shell or curl.
func healthcheck() int {
	addr := cmp.Or(os.Getenv("DMS_INTERNAL_ADDR"), ":8081")
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort("127.0.0.1", port)+"/readyz", nil) //nolint:gosec // always this container
	if err != nil {
		return 1
	}
	resp, err := http.DefaultClient.Do(req) //nolint:gosec // always this container
	if err != nil {
		return 1
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

// valkeyCheck connects on first use, because the client refuses to start while the server is down.
type valkeyCheck struct {
	url    string
	client valkey.Client
}

func (v *valkeyCheck) run(ctx context.Context) error {
	if v.client == nil {
		opt, err := valkey.ParseURL(v.url)
		if err != nil {
			return errors.New("valkey settings are not valid")
		}
		opt.Dialer.Timeout = checkTimeout
		if v.client, err = valkey.NewClient(opt); err != nil {
			v.client = nil
			return err
		}
	}
	return v.client.Do(ctx, v.client.B().Ping().Build()).Error()
}

func (v *valkeyCheck) close() {
	if v.client != nil {
		v.client.Close()
	}
}

func solrCheck(base string) func(context.Context) error {
	return func(ctx context.Context) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/admin/info/health", nil)
		if err != nil {
			return err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("solr answered %s", resp.Status)
		}
		return nil
	}
}
