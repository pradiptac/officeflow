// Command api serves the DMS API.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/valkey-io/valkey-go"

	"github.com/pradiptac/officeflow/services/dms/internal/auditlog"
	"github.com/pradiptac/officeflow/services/dms/internal/destruction"
	"github.com/pradiptac/officeflow/services/dms/internal/documents"
	"github.com/pradiptac/officeflow/services/dms/internal/files"
	"github.com/pradiptac/officeflow/services/dms/internal/identity"
	"github.com/pradiptac/officeflow/services/dms/internal/links"
	"github.com/pradiptac/officeflow/services/dms/internal/notifications"
	"github.com/pradiptac/officeflow/services/dms/internal/organization"
	"github.com/pradiptac/officeflow/services/dms/internal/pages"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/config"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/health"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/heartbeat"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/retention"
	"github.com/pradiptac/officeflow/services/dms/internal/search"
	"github.com/pradiptac/officeflow/services/dms/internal/staging"
	"github.com/pradiptac/officeflow/services/dms/internal/tags"
	"github.com/pradiptac/officeflow/services/dms/internal/templates"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
	"github.com/pradiptac/officeflow/services/dms/internal/workflows"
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
	area, err := staging.New(cfg.Staging)
	if err != nil {
		return err
	}
	index, err := search.Open(cfg.SolrURL)
	if err != nil {
		return fmt.Errorf("DMS_SOLR_URL: %w", err)
	}
	vk := &valkeyCheck{url: cfg.ValkeyURL}
	defer vk.close()

	monitor := health.NewMonitor(log, checkTimeout,
		health.Check{Name: "postgres", Required: true, Run: db.Ping},
		health.Check{Name: "valkey", Run: vk.run},
		health.Check{Name: "staging", Run: area.Check},
		health.Check{Name: "solr", Run: index.Check},
	)
	measure.Program(func() map[string]bool { return monitor.Report().Services }, db.Connections)
	checksDone := make(chan struct{})
	go func() {
		var both sync.WaitGroup
		both.Go(func() { heartbeat.Run(ctx, db.InPlatform, "api", monitor, heartbeat.Interval, log) })
		monitor.Run(ctx, checkInterval)
		both.Wait()
		close(checksDone)
	}()
	defer func() { stop(); <-checksDone }() // before the connections above are closed

	org := organization.New(db, cfg.BaseURL, cfg.RealmsURL, cfg.Keys, log)
	uploads := files.New(db, area, files.NewPlatforms(cfg.RealmsURL, cfg.FileKeys), cfg.MaxUpload, log)
	pictures := pages.New(db, area, log)
	docs := slices.Concat(documents.New(db, uploads, pictures).Routes(), templates.New(db).Routes(), tags.New(db).Routes(), workflows.New(db).Routes(), notifications.New(db).Routes(), retention.New(db).Routes(), destruction.New(db).Routes(), auditlog.New(db, auditlog.Most, auditlog.PerRound).Routes(),
		search.New(db, index, cfg.Keys, log).Routes(), links.New(db, uploads, pictures, cfg.BaseURL, cfg.FileKeys).Routes())
	users := identity.New(db, tenancy.NewDirectory(db, cfg.BaseURL), cfg.BaseURL, cfg.RealmsURL, cfg.Keys, log)
	return httpapi.Serve(ctx, log, append([]*http.Server{
		httpapi.NewServer(cfg.ListenAddr, httpapi.NewHandler(log, users.Guard, routes(monitor, users, org, uploads, docs))),
		httpapi.NewServer(cfg.InternalAddr, health.Handler(monitor)),
	}, measure.Servers(cfg.Metrics.Addr, cfg.Metrics.Token)...)...)
}

// routes must match api/openapi/openapi.yaml; a test compares them.
func routes(m *health.Monitor, users *identity.Service, org *organization.Service, uploads *files.Service, docs []httpapi.Route) []httpapi.Route {
	return append(slices.Concat(users.Routes(), org.Routes(), uploads.Routes(), docs), httpapi.Route{
		Pattern: "GET /api/v1/system/status", Access: httpapi.Public,
		Handler: func(w http.ResponseWriter, _ *http.Request) error {
			// Only the overall state: which services run behind it is nobody's business.
			httpapi.WriteJSON(w, http.StatusOK, map[string]health.Status{"status": m.Report().Status})
			return nil
		},
	})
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
