// Command provisioner sets up tenants as operators have asked on their website: login, file
// storage, first administrator (ADR-036). It holds powerful passwords, so it takes no
// requests from anybody; it looks for work in the database.
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pradiptac/officeflow/services/dms/internal/keycloak"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/config"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/health"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/heartbeat"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platformlog"
	"github.com/pradiptac/officeflow/services/dms/internal/provisioning"
	"github.com/pradiptac/officeflow/services/dms/internal/seals"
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
	cfg, err := config.LoadProvisioner()
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return errors.New("DMS_MIGRATION_DATABASE_URL is not valid") // the original error can show parts of it
	}
	defer db.Close()
	if err := keycloak.Direct(cfg.RealmsURL, cfg.KeycloakURL); err != nil {
		return err
	}
	admin := keycloak.NewAdmin(cfg.RealmsURL, cfg.KeycloakClient, cfg.KeycloakSecret)
	monitor := health.NewMonitor(log, 5*time.Second,
		health.Check{Name: "postgres", Required: true, Run: db.Ping},
		health.Check{Name: "keycloak", Run: admin.Check})
	setup := provisioning.Setup{Address: cfg.OpenCloudURL, Log: log, Service: &provisioning.Service{DB: db, Actor: platformlog.System, Keycloak: admin,
		Base: cfg.BaseURL, RealmsURL: cfg.RealmsURL, Keys: cfg.Keys, FileKeys: cfg.FileKeys, DestroyKeys: cfg.DestroyKeys, PlatformKeys: cfg.PlatformKeys, SMTP: cfg.SMTP}}

	var all sync.WaitGroup
	all.Go(func() { monitor.Run(ctx, 10*time.Second) })
	all.Go(func() {
		in := func(ctx context.Context, f func(pgx.Tx) error) error { return pgx.BeginFunc(ctx, db, f) }
		heartbeat.Run(ctx, in, "provisioner", monitor, heartbeat.Interval, log)
	})
	all.Go(func() { setup.Run(ctx) })
	all.Go(func() { (&seals.Keeper{DB: db, Key: cfg.AuditKeys.Seals(), Old: cfg.OldAuditKeys, Log: log}).Run(ctx) })
	defer all.Wait()
	defer stop()
	return httpapi.Serve(ctx, log, httpapi.NewServer(cfg.InternalAddr, health.Handler(monitor)))
}
