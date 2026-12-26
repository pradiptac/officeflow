// Command tenantctl is the tool with which operators manage tenants.
package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/destruction"
	"github.com/pradiptac/officeflow/services/dms/internal/keycloak"
	"github.com/pradiptac/officeflow/services/dms/internal/operators"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/config"
	"github.com/pradiptac/officeflow/services/dms/internal/platformlog"
	"github.com/pradiptac/officeflow/services/dms/internal/provisioning"
	"github.com/pradiptac/officeflow/services/dms/internal/seals"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

const usage = `usage:
  tenantctl create SLUG NAME ADMIN_EMAIL   set up a tenant and invite its first administrator; can be repeated
  tenantctl connect SLUG ADDRESS           use the OpenCloud at this address for its files; can be repeated
  tenantctl list
  tenantctl waiting                        those that wait for their OpenCloud, for the tool that starts it
  tenantctl suspend SLUG                   lock everybody out, keep all data
  tenantctl activate SLUG                  end a suspension
  tenantctl sync                           bring all realms up to date, for example after a secret changed
  tenantctl limit SLUG QUOTA_GB MAX_FILE_MB  how much it can store, and the largest file
  tenantctl plans                          all plans with their limits
  tenantctl subscribe SLUG PLAN LAST_DAY   give it a plan until a day such as 2027-03-31; "-": no plan, no end
  tenantctl usage MONTH                    what everybody has used on each day of a month such as 2026-12, as CSV
  tenantctl check SLUG                     compare its files with OpenCloud within a minute
  tenantctl check-all                      the same for all, as soon as everything runs after a restore
  tenantctl reindex SLUG                   write its search index again, starting within a minute
  tenantctl reread SLUG                    try all files again whose text could not be read
  tenantctl confirm-destroyed SLUG FILE_ID  the content of this file is gone, although OpenCloud did not say so
  tenantctl problems                       what needs the attention of an operator
  tenantctl log-check                      compare the logs of all organizations and of the platform with their seals
  tenantctl log-accept REASON              you know why the logs do not fit; ends the warning
  tenantctl secrets                        when passwords, keys and certificates were changed the last time
  tenantctl after-restore < LIST           after a backup was restored: end all sessions, destroy again what was
                                           destroyed since then, write all search indexes; can be repeated

For scripts/secrets.sh, which changes passwords and keys:
  tenantctl keycloak-passwords             tell Keycloak DMS_KEYCLOAK_NEW_SECRET and DMS_KEYCLOAK_NEW_ADMIN_PASSWORD
  tenantctl log-key                        the public key of the seals so far, for DMS_AUDIT_OLD_KEYS
  tenantctl secrets-changed WHAT           write into the log that it was done

The people who may use the website for the administration of the platform:
  tenantctl operators                      list them
  tenantctl operator-add EMAIL             add somebody, or send the invitation again
  tenantctl operator-reset EMAIL           the password or the device is lost: both stop working, new invitation
  tenantctl operator-remove EMAIL          lock somebody out at once`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	want := map[string]int{"create": 3, "connect": 2, "list": 0, "waiting": 0, "suspend": 1, "activate": 1, "sync": 0, "problems": 0, "limit": 3, "plans": 0, "subscribe": 3, "usage": 1, "check": 1, "check-all": 0, "reindex": 1, "reread": 1, "confirm-destroyed": 2, "after-restore": 0, "log-check": 0, "log-accept": 1, "log-key": 0, "keycloak-passwords": 0, "secrets": 0, "secrets-changed": 1,
		"operators": 0, "operator-add": 1, "operator-reset": 1, "operator-remove": 1}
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
	if err := keycloak.Direct(cfg.RealmsURL, cfg.KeycloakURL); err != nil {
		return err
	}
	s := provisioning.Service{DB: db, Actor: platformlog.Command, Keycloak: keycloak.NewAdmin(cfg.RealmsURL, cfg.KeycloakClient, cfg.KeycloakSecret),
		Base: cfg.BaseURL, RealmsURL: cfg.RealmsURL, AdminURL: cfg.KeycloakAdminURL, Keys: cfg.Keys, FileKeys: cfg.FileKeys, DestroyKeys: cfg.DestroyKeys, PlatformKeys: cfg.PlatformKeys, SMTP: cfg.SMTP}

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
			fmt.Printf("%-20s %-13s %8.1f of %6d GB  %-40s %s\n", t.Slug, t.Status, float64(t.Stored)/(1<<30), t.Quota>>30, t.Files, t.Name)
		}
	case "waiting":
		slugs, err := s.Waiting(ctx)
		if err != nil {
			return err
		}
		for _, slug := range slugs {
			fmt.Println(slug)
		}
	case "suspend":
		return s.Suspend(ctx, args[1])
	case "activate":
		return s.Activate(ctx, args[1])
	case "sync":
		return s.Sync(ctx)
	case "limit":
		quota, err := strconv.ParseInt(args[2], 10, 64)
		if err != nil {
			return errors.New("the quota must be a number of GB")
		}
		largest, err := strconv.ParseInt(args[3], 10, 64)
		if err != nil {
			return errors.New("the largest file must be a number of MB")
		}
		return s.SetLimits(ctx, args[1], quota, largest)
	case "plans":
		plans, err := s.Plans(ctx)
		if err != nil {
			return err
		}
		for _, p := range plans {
			people := "no limit"
			if p.MostPeople != nil {
				people = strconv.FormatInt(*p.MostPeople, 10)
			}
			fmt.Printf("%-30s %6d GB, files up to %4d MB, people: %-8s used by %d\n", p.Name, p.QuotaGB, p.MaxFileMB, people, p.Tenants)
		}
	case "subscribe":
		plan, lastDay := args[2], args[3]
		if plan == "-" {
			plan = ""
		}
		if lastDay == "-" {
			lastDay = ""
		}
		return s.Subscribe(ctx, args[1], plan, lastDay)
	case "usage":
		table, err := s.Usage(ctx, args[1])
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(table)
		return err
	case "check":
		return s.CheckNow(ctx, args[1])
	case "check-all":
		n, err := s.CheckAll(ctx)
		if err != nil {
			return err
		}
		fmt.Println("Organizations whose files are compared:", n)
	case "reindex":
		return s.Reindex(ctx, args[1])
	case "reread":
		files, err := s.Reread(ctx, args[1])
		if err != nil {
			return err
		}
		fmt.Println("Files to read again:", files)
	case "confirm-destroyed":
		return s.ConfirmDestroyed(ctx, args[1], args[2])
	case "after-restore":
		var list []destruction.Destroyed
		if err := json.NewDecoder(os.Stdin).Decode(&list); err != nil {
			return fmt.Errorf("the list of destroyed documents is not valid: %w", err)
		}
		again, err := s.AfterRestore(ctx, list)
		if err != nil {
			return err
		}
		fmt.Printf("Documents destroyed again: %d of %d that were destroyed lately.\n", again, len(list))
	case "log-check":
		return checkLog(ctx, seals.Keeper{DB: db, Key: cfg.AuditKeys.Seals(), Old: cfg.OldAuditKeys})
	case "log-accept":
		found, err := s.AcceptLog(ctx, args[1])
		if err != nil {
			return err
		}
		fmt.Println("Findings accepted:", found)
	case "log-key":
		old, err := (&seals.Keeper{DB: db, Key: cfg.AuditKeys.Seals()}).Retire(ctx)
		if err != nil {
			return err
		}
		fmt.Printf("%d:%s\n", old.Until, base64.StdEncoding.EncodeToString(old.Key))
	case "keycloak-passwords":
		return s.ChangeKeycloakPasswords(ctx, cfg.KeycloakClient, os.Getenv("DMS_KEYCLOAK_NEW_SECRET"), os.Getenv("DMS_KEYCLOAK_NEW_ADMIN_PASSWORD"))
	case "secrets-changed":
		return s.SecretsChanged(ctx, args[1])
	case "secrets":
		changes, err := s.Secrets(ctx)
		if err != nil {
			return err
		}
		for _, c := range changes {
			fmt.Printf("%-14s %s\n", c.What, c.At.UTC().Format(time.DateTime))
		}
		if len(changes) == 0 {
			fmt.Println("Nothing was changed yet.")
		}
	case "operator-add":
		if err := s.AddOperator(ctx, args[1]); err != nil {
			return err
		}
		fmt.Println("Ready:", tenancy.URL(cfg.BaseURL, operators.Name, "/"))
	case "operator-reset":
		return s.ResetOperator(ctx, args[1])
	case "operator-remove":
		return s.RemoveOperator(ctx, args[1])
	case "operators":
		people, err := s.Operators(ctx)
		if err != nil {
			return err
		}
		for _, p := range people {
			state := "active"
			if !p.Active {
				state = "removed"
			}
			fmt.Printf("%-40s %-8s %s\n", p.Email, state, p.Name)
		}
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

func checkLog(ctx context.Context, k seals.Keeper) error {
	r, err := k.Check(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("Entries under a seal: %d, waiting for one: %d, seals: %d\n", r.Entries, r.Waiting, r.Seals)
	for i, c := range r.Chains {
		if i > 0 { // the first one is the beginning of everything
			fmt.Printf("A new chain begins with seal %d of %s. This is right only if a backup was restored or findings were accepted then.\n", c.Number, c.SealedAt.UTC().Format(time.DateTime))
		}
	}
	for _, f := range r.Findings {
		fmt.Printf("Seal %d: %s\n", f.Seal, map[string]string{
			"entries":   "its entries were changed, removed or added",
			"signature": "the seal itself or the one before it was changed, or it was made with another key",
			"missing":   "it is missing",
			"unknown":   "there are entries under it, although it never was made",
		}[f.Problem])
	}
	if len(r.Findings) > 0 {
		return errors.New("the logs do not fit to their seals; see docs/SECURITY.md")
	}
	return nil
}
