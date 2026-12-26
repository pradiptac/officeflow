// Package alerts looks for everything that operators should know, and tells them by email
// (ADR-039). It finds what the website for operators shows as well: programs, errors,
// backups, problems and notices. The emails name organizations and numbers, never people or
// documents.
package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"slices"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/keycloak"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/encrypt"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/mailer"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/tenants"
)

// Every is how often somebody looks.
const Every = 30 * time.Second

// Limits for the last five minutes. A few errors happen; a wave of them is a problem.
const (
	mostFailed, failedShare = 10, 0.05
	mostSlow, slowShare     = 20, 0.1
	mostFailedLogins        = 50
	mostRefusedLinks        = 50
	diskFull                = 0.9
)

// certificatesEnd is how long before the end of a certificate the warning begins. That of the website is renewed
// by itself, when a third of its time is left; so there is only something wrong later than that.
var certificatesEnd, websiteEnds = 30 * 24 * time.Hour, 10 * 24 * time.Hour

// Certificates are the folders with those that must not end. Nobody watches an empty one.
type Certificates struct{ Programs, Website string }

// urgent kinds are told at once, the others at most once a day.
var urgent = append(slices.Clone(tenants.WarningKinds), "upload_waiting", "upload_failed", "storage_finding", "workflow_stuck", "email_waiting", "search_late")

// finding is something that is wrong at the moment.
type finding struct {
	kind, program string
	tenant        *uuid.UUID
	facts         map[string]any
}

// Watcher does the work. Several programs can have one: only one of them looks at a time.
type Watcher struct {
	db           *postgres.DB
	server       mailer.Server
	base         *url.URL
	logins       *keycloak.Failures // nil: unknown
	certificates Certificates
	log          *slog.Logger
	begun        time.Time
	looked       atomic.Int64 // when it worked last, in seconds
	away         atomic.Pointer[error]
	checked      time.Time // the mail server
}

// NewWatcher needs a database connection with the role dms_platform. base is the address of
// the DMS; that of the website for operators is made of it.
func NewWatcher(db *postgres.DB, server mailer.Server, base *url.URL, logins *keycloak.Failures, certificates Certificates, log *slog.Logger) *Watcher {
	return &Watcher{db: db, server: server, base: base, logins: logins, certificates: certificates, log: log, begun: time.Now()}
}

// Check tells whether somebody looks for problems. If not, the public status says so, and
// whoever watches the platform from outside learns about it.
func (w *Watcher) Check(context.Context) error {
	last := w.begun
	if at := w.looked.Load(); at != 0 {
		last = time.Unix(at, 0)
	}
	if time.Since(last) > 5*time.Minute {
		return errors.New("nobody has looked for problems for more than five minutes")
	}
	return nil
}

// CheckMail tells whether the mail server could be used the last time. It does not ask it.
func (w *Watcher) CheckMail(context.Context) error {
	if err := w.away.Load(); err != nil {
		return *err
	}
	return nil
}

// Run looks until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	ticker := time.NewTicker(Every)
	defer ticker.Stop()
	for {
		if w.logins != nil {
			if n, err := w.logins.New(ctx); err == nil {
				measure.FailedLogins(n)
			} else if ctx.Err() == nil {
				w.log.WarnContext(ctx, "failed logins are not known", "error", err)
			}
		}
		if err := w.Look(ctx); err != nil && ctx.Err() == nil {
			w.log.ErrorContext(ctx, "looking for problems", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Look writes down what is wrong now and what is over, and sends an email if it is time for one.
func (w *Watcher) Look(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, sending)
	defer cancel()
	var m *message
	if err := w.db.InPlatform(ctx, func(tx pgx.Tx) error {
		// The others wait here, and then see that nothing is left to do.
		var busy bool
		if err := tx.QueryRow(ctx, `SELECT coalesce(lease_until > now(), false) FROM platform_watch FOR UPDATE`).Scan(&busy); err != nil {
			return err
		}
		all, err := find(ctx, tx)
		if err != nil {
			return err
		}
		all = append(all, w.ending(ctx)...)
		if err := note(ctx, tx, all); err != nil {
			return err
		}
		if !busy {
			m, err = compose(ctx, tx)
		}
		return err
	}); err != nil {
		return err
	}
	w.looked.Store(time.Now().Unix())
	if m != nil {
		return w.tell(ctx, m)
	}
	if time.Since(w.checked) > time.Minute {
		w.checked = time.Now()
		c, err := w.server.Connect(ctx)
		if w.reached(ctx, err); err == nil {
			c.Close()
		}
	}
	return nil
}

// reached remembers whether the mail server could be used.
func (w *Watcher) reached(ctx context.Context, err error) {
	switch {
	case err == nil:
		w.away.Store(nil)
	case ctx.Err() == nil || errors.Is(ctx.Err(), context.DeadlineExceeded):
		w.away.Store(&err)
	}
}

// ending warns a month before a certificate of our programs ends: then nothing works any more.
// Without that of the website, browsers let nobody in.
func (w *Watcher) ending(ctx context.Context) []finding {
	var all []finding
	for _, c := range []struct {
		folder, kind string
		before       time.Duration
	}{{w.certificates.Programs, "certificates_ending", certificatesEnd}, {w.certificates.Website, "website_certificate_ending", websiteEnds}} {
		if c.folder == "" {
			continue
		}
		end, err := encrypt.FirstEnd(c.folder)
		if err != nil {
			w.log.WarnContext(ctx, "nobody knows when a certificate ends", "kind", c.kind, "error", err)
		} else if time.Until(end) < c.before {
			all = append(all, finding{kind: c.kind, facts: map[string]any{"ends_on": end.UTC().Format(time.DateOnly)}})
		}
	}
	return all
}

// find lists everything that is wrong at the moment.
func find(ctx context.Context, tx pgx.Tx) ([]finding, error) {
	programs, err := tenants.Running(ctx, tx)
	if err != nil {
		return nil, err
	}
	all := inPrograms(programs)
	backups, err := tenants.LastBackup(ctx, tx)
	if err != nil {
		return nil, err
	}
	if backups.Late {
		all = append(all, finding{kind: "backup_late"})
	}
	if backups.NoteLate {
		all = append(all, finding{kind: "list_late"})
	}
	logs, err := tenants.SealedLogs(ctx, tx)
	if err != nil {
		return nil, err
	}
	if logs.Changed {
		all = append(all, finding{kind: "log_changed"})
	}
	if logs.Late {
		all = append(all, finding{kind: "log_late"})
	}
	rows, err := tx.Query(ctx, `SELECT tenant_id, kind, count FROM platform_problems`)
	if err != nil {
		return nil, err
	}
	var tenant uuid.UUID
	var kind string
	var count int64
	if _, err := pgx.ForEachRow(rows, []any{&tenant, &kind, &count}, func() error {
		all = append(all, finding{kind: kind, tenant: &[]uuid.UUID{tenant}[0], facts: map[string]any{"count": count}})
		return nil
	}); err != nil {
		return nil, err
	}
	notices, err := tenants.Notices(ctx, tx, nil)
	if err != nil {
		return nil, err
	}
	for _, n := range notices {
		facts := map[string]any{}
		if n.EndsOn != nil {
			facts["ends_on"] = *n.EndsOn
		}
		all = append(all, finding{kind: n.Kind, tenant: &n.Tenant, facts: facts})
	}
	return all, nil
}

// inPrograms judges what the programs say about themselves. A program can run several times.
func inPrograms(programs []tenants.Program) (all []finding) {
	var links, logins int64
	var disk float64
	for rest := programs; len(rest) > 0; {
		name, copies := rest[0].Name, 1
		for copies < len(rest) && rest[copies].Name == name {
			copies++
		}
		var m measure.Recent
		var alive bool
		without := map[string]bool{}
		for _, p := range rest[:copies] {
			alive = alive || p.Status != "silent"
			for service, up := range p.Services {
				if !up && p.Status != "silent" {
					without[service] = true
				}
			}
			m.Requests, m.Failed, m.Slow = m.Requests+p.Measures.Requests, m.Failed+p.Measures.Failed, m.Slow+p.Measures.Slow
			links += p.Measures.RefusedLinks
			logins = max(logins, p.Measures.FailedLogins) // each copy asks the same Keycloak
			disk = max(disk, p.Measures.DiskUsed)
		}
		rest = rest[copies:]
		add := func(kind string, facts map[string]any) {
			all = append(all, finding{kind: kind, program: name, facts: facts})
		}
		if !alive {
			add("program_silent", nil)
		}
		if len(without) > 0 {
			services := make([]string, 0, len(without))
			for s := range without {
				services = append(services, s)
			}
			slices.Sort(services)
			add("program_degraded", map[string]any{"services": services})
		}
		if m.Failed >= mostFailed && float64(m.Failed) >= failedShare*float64(m.Requests) {
			add("many_errors", map[string]any{"count": m.Failed, "requests": m.Requests})
		}
		if m.Slow >= mostSlow && float64(m.Slow) >= slowShare*float64(m.Requests) {
			add("slow", map[string]any{"count": m.Slow, "requests": m.Requests})
		}
	}
	if disk >= diskFull {
		all = append(all, finding{kind: "disk_full", facts: map[string]any{"percent": int(disk * 100)}})
	}
	if logins >= mostFailedLogins {
		all = append(all, finding{kind: "failed_logins", facts: map[string]any{"count": logins}})
	}
	if links >= mostRefusedLinks {
		all = append(all, finding{kind: "refused_links", facts: map[string]any{"count": links}})
	}
	return all
}

// note compares the findings with what is known. Something is over when nobody has seen it for
// five minutes; otherwise it would begin again and again.
func note(ctx context.Context, tx pgx.Tx, all []finding) error {
	batch := &pgx.Batch{}
	for _, f := range all {
		if f.facts == nil {
			f.facts = map[string]any{}
		}
		facts, err := json.Marshal(f.facts)
		if err != nil {
			return err
		}
		batch.Queue(`INSERT INTO platform_alerts (id, kind, program, tenant_id, facts) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (kind, program, tenant_id) WHERE ended_at IS NULL DO UPDATE SET seen_at = now(), facts = excluded.facts`, uuid.NewV7(), f.kind, f.program, f.tenant, facts)
	}
	batch.Queue(`UPDATE platform_alerts SET ended_at = now() WHERE ended_at IS NULL AND seen_at < now() - interval '5 minutes'`)
	batch.Queue(`DELETE FROM platform_alerts WHERE ended_at < now() - interval '90 days'`)
	batch.Queue(`UPDATE platform_watch SET looked_at = now()`)
	return tx.SendBatch(ctx, batch).Close()
}
