// Command platform is the backend of the website for the people who run the platform. It is a
// program of its own with its own secret and database role: a mistake in the program for
// tenants must not reach it, and it cannot read what tenants have stored (ADR-035).
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/pradiptac/officeflow/services/dms/internal/alerts"
	"github.com/pradiptac/officeflow/services/dms/internal/keycloak"
	"github.com/pradiptac/officeflow/services/dms/internal/login"
	"github.com/pradiptac/officeflow/services/dms/internal/operators"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/config"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/health"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/heartbeat"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/limit"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/tenants"
)

const (
	checkInterval = 3 * time.Second
	checkTimeout  = 2 * time.Second
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "healthcheck" {
		os.Exit(health.Probe())
	}
	if err := run(); err != nil {
		slog.New(slog.NewJSONHandler(os.Stdout, nil)).Error("stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.LoadPlatform()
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
	if err := keycloak.Direct(cfg.RealmsURL, cfg.KeycloakURL); err != nil {
		return err
	}
	var logins *keycloak.Failures
	if cfg.LoginEvents != "" {
		logins = keycloak.NewFailures(cfg.LoginEvents)
	}
	watcher, customers := alerts.NewWatcher(db, cfg.Mail.Server(cfg.BaseURL), cfg.BaseURL, logins, alerts.Certificates{Programs: cfg.Certificates, Website: cfg.Website}, log), tenants.New(db, cfg.BaseURL)
	monitor := health.NewMonitor(log, checkTimeout,
		health.Check{Name: "postgres", Required: true, Run: db.Ping},
		health.Check{Name: "alerts", Run: watcher.Check},
		health.Check{Name: "mail", Run: watcher.CheckMail})
	measure.Program(func() map[string]bool { return monitor.Report().Services }, db.Connections)
	measure.Add(tenants.Numbers{Service: customers})
	checksDone := make(chan struct{})
	go func() {
		var others sync.WaitGroup
		others.Go(func() { heartbeat.Run(ctx, db.InPlatform, "platform", monitor, heartbeat.Interval, log) })
		others.Go(func() { watcher.Run(ctx) })
		monitor.Run(ctx, checkInterval)
		others.Wait()
		close(checksDone)
	}()
	defer func() { stop(); <-checksDone }() // before the connection above is closed

	people := operators.New(db, cfg.BaseURL, login.New(cfg.RealmsURL, cfg.Keys, cfg.BaseURL.Scheme == "https", log), log)
	people.Limits = limit.New(cfg.Limits, "", log) // there are few operators, so each copy counts for itself
	return httpapi.Serve(ctx, log, append([]*http.Server{
		httpapi.Encrypted(httpapi.NewServer(cfg.ListenAddr, httpapi.NewHandler(log, people.Guard, routes(monitor, people, customers))), cfg.TLS),
		httpapi.NewServer(cfg.InternalAddr, health.Handler(monitor)),
	}, measure.Servers(cfg.Metrics.Addr, cfg.Metrics.Token, cfg.TLS)...)...)
}

// routes must match api/openapi/platform.yaml; a test compares them.
func routes(m *health.Monitor, people *operators.Service, customers *tenants.Service) []httpapi.Route {
	return append(slices.Concat(people.Routes(), customers.Routes()), httpapi.Route{
		Pattern: "GET /api/v1/system/status", Access: httpapi.Public,
		Handler: func(w http.ResponseWriter, _ *http.Request) error {
			httpapi.WriteJSON(w, http.StatusOK, map[string]health.Status{"status": m.Report().Status})
			return nil
		},
	})
}
