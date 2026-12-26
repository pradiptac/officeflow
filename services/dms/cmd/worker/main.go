// Command worker checks uploads for malware, moves them into storage, has their text read,
// draws pages, keeps the time for workflows, sends emails, keeps the search index up to date, and destroys
// documents whose destruction was approved.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/pradiptac/officeflow/services/dms/internal/clamav"
	"github.com/pradiptac/officeflow/services/dms/internal/destruction"
	"github.com/pradiptac/officeflow/services/dms/internal/documents"
	"github.com/pradiptac/officeflow/services/dms/internal/files"
	"github.com/pradiptac/officeflow/services/dms/internal/keycloak"
	"github.com/pradiptac/officeflow/services/dms/internal/notifications"
	"github.com/pradiptac/officeflow/services/dms/internal/pages/render"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/config"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/health"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/heartbeat"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/search"
	"github.com/pradiptac/officeflow/services/dms/internal/staging"
	"github.com/pradiptac/officeflow/services/dms/internal/texts"
	"github.com/pradiptac/officeflow/services/dms/internal/workflows"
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
	cfg, err := config.LoadWorker()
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
	area, err := staging.New(cfg.Staging)
	if err != nil {
		return err
	}
	if err := keycloak.Direct(cfg.RealmsURL, cfg.KeycloakURL); err != nil {
		return err
	}
	scanner := clamav.Scanner{Address: cfg.Scanner, Plain: cfg.PlainScanner}
	index, err := search.Open(cfg.SolrURL)
	if err != nil {
		return fmt.Errorf("DMS_SOLR_URL: %w", err)
	}
	indexer := search.NewWorker(db, index, log)
	mailer := notifications.NewWorker(db, cfg.Mail.Server(cfg.BaseURL), cfg.FileKeys, cfg.BaseURL, log)
	platforms, reader := files.NewPlatforms(cfg.RealmsURL, cfg.FileKeys), texts.NewReader(cfg.ReaderURL)
	monitor := health.NewMonitor(log, 2*time.Second,
		health.Check{Name: "postgres", Required: true, Run: db.Ping},
		health.Check{Name: "staging", Run: area.Check},
		health.Check{Name: "clamav", Run: scanner.Check},
		health.Check{Name: "signatures", Run: func(ctx context.Context) error {
			if cfg.Signatures == 0 {
				return nil
			}
			return scanner.Fresh(ctx, time.Duration(cfg.Signatures)*24*time.Hour)
		}},
		health.Check{Name: "mail", Run: mailer.Check},
		health.Check{Name: "solr", Run: indexer.Check},
		health.Check{Name: "reader", Run: reader.Check},
	)
	measure.Program(func() map[string]bool { return monitor.Report().Services }, db.Connections)
	servers := append(measure.Servers(cfg.Metrics.Addr, cfg.Metrics.Token, cfg.TLS), &http.Server{Addr: cfg.InternalAddr, Handler: health.Handler(monitor), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second})
	failed := make(chan error, len(servers))
	for _, server := range servers {
		go func() {
			if err := httpapi.Listen(server); !errors.Is(err, http.ErrServerClosed) {
				failed <- err
				stop()
			}
		}()
	}
	checked := make(chan struct{})
	go func() { monitor.Run(ctx, 3*time.Second); close(checked) }()

	log.Info("started", "parallel", cfg.Parallel)
	go func() { // shows how old the signatures are
		for ctx.Err() == nil {
			if version, err := scanner.Version(ctx); err == nil {
				log.Info("scanner found", "version", version)
				return
			}
			time.Sleep(time.Second)
		}
	}()
	var others sync.WaitGroup
	others.Go(func() { heartbeat.Run(ctx, db.InPlatform, "worker", monitor, heartbeat.Interval, log) })
	others.Go(func() { workflows.NewWorker(db, log).Run(ctx, 5*time.Second) })
	others.Go(func() { mailer.Run(ctx, 5*time.Second) })
	others.Go(func() { indexer.Run(ctx, time.Second) })
	others.Go(func() { texts.NewWorker(db, platforms, reader, texts.DefaultTimes, log).Run(ctx, cfg.Readers) })
	others.Go(func() { render.NewWorker(db, platforms, area, render.DefaultTimes, cfg.Drawing, log).Run(ctx) })
	destroyer := files.NewDestroyer(db, files.NewDestroyers(cfg.RealmsURL, cfg.DestroyKeys), log)
	others.Go(func() { destruction.NewWorker(db, destroyer, indexer, cfg.BackupDays, log).Run(ctx, 5*time.Second) })
	files.NewWorker(db, area, scanner, platforms, documents.Stored, files.DefaultTimes, log).Run(ctx, cfg.Parallel)
	log.Info("stopping")
	<-checked
	others.Wait()
	end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	err = nil
	for _, server := range servers {
		err = errors.Join(err, server.Shutdown(end))
	}
	select {
	case failure := <-failed:
		err = errors.Join(failure, err)
	default:
	}
	return err
}
