// Command tenantctl is the tool with which operators manage tenants.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/keycloak"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/config"
	"github.com/pradiptac/officeflow/services/dms/internal/provisioning"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

const usage = `usage:
  tenantctl create SLUG NAME ADMIN_EMAIL   set up a tenant and invite its first administrator; can be repeated
  tenantctl connect SLUG ADDRESS           use the OpenCloud at this address for its files; can be repeated
  tenantctl list
  tenantctl suspend SLUG                   lock everybody out, keep all data
  tenantctl activate SLUG                  end a suspension
  tenantctl sync                           bring all realms up to date, for example after a secret changed
  tenantctl problems                       files that need the attention of an operator`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	want := map[string]int{"create": 3, "connect": 2, "list": 0, "suspend": 1, "activate": 1, "sync": 0, "problems": 0}
	if len(args) == 0 {
		return errors.New(usage)
	}
	if n, ok := want[args[0]]; !ok || len(args) != n+1 {
		return errors.New(usage)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := config.LoadTenantctl()
	if err != nil {
		return err
	}
	db, err := pgx.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close(context.WithoutCancel(ctx)) }()
	s := provisioning.Service{DB: db, Keycloak: keycloak.NewAdmin(cfg.RealmsURL, cfg.KeycloakClient, cfg.KeycloakSecret),
		Base: cfg.BaseURL, RealmsURL: cfg.RealmsURL, Keys: cfg.Keys, FileKeys: cfg.FileKeys, SMTP: cfg.SMTP}

	switch args[0] {
	case "create":
		if err := s.Create(ctx, args[1], args[2], args[3]); err != nil {
			return err
		}
		fmt.Println("Ready:", tenancy.URL(cfg.BaseURL, args[1], "/"))
	case "connect":
		if err := s.ConnectFiles(ctx, args[1], args[2]); err != nil {
			return err
		}
		fmt.Println("Files are ready:", args[1])
	case "list":
		tenants, err := s.List(ctx)
		if err != nil {
			return err
		}
		for _, t := range tenants {
			fmt.Printf("%-20s %-13s %-40s %s\n", t.Slug, t.Status, t.Files, t.Name)
		}
	case "suspend":
		return s.Suspend(ctx, args[1])
	case "activate":
		return s.Activate(ctx, args[1])
	case "sync":
		return s.Sync(ctx)
	case "problems":
		problems, err := s.Problems(ctx)
		if err != nil {
			return err
		}
		for _, p := range problems {
			fmt.Printf("%-20s %s\n", p.Tenant, p.Text)
		}
		if len(problems) == 0 {
			fmt.Println("No problems.")
		}
	}
	return nil
}
