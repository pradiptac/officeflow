package provisioning

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/tenants"
)

// Setup is the work that operators have asked for on their website (ADR-036). It is done step by
// step. Each step can be repeated, so nothing is lost if the program stops in between.
type Setup struct {
	Service *Service
	Address string // of the OpenCloud of a tenant, with {tenant} where its short name belongs
	Log     *slog.Logger
}

const (
	stepTime  = 5 * time.Minute
	leaseTime = stepTime + time.Minute
)

// job is the next step for one tenant.
type job struct {
	tenant                          uuid.UUID
	slug, name, status, step, email string
	changes, attempt                int
	lease                           uuid.UUID
}

// errChanged says that an operator has changed something meanwhile, or that another provisioner
// has taken over. The step is done again.
var errChanged = errors.New("changed meanwhile")

// final is a problem that trying again does not solve.
type final struct{ error }

// Run works until ctx ends. It also keeps the list of problems up to date and notes what
// everybody uses.
func (p *Setup) Run(ctx context.Context) {
	var look time.Time // for problems and use
	for ctx.Err() == nil {
		if begun := time.Now(); begun.After(look) {
			if err := p.Service.NoteProblems(ctx); err != nil && ctx.Err() == nil {
				p.Log.ErrorContext(ctx, "looking for problems", "error", err)
			}
			if err := p.Service.NoteUsage(ctx); err != nil && ctx.Err() == nil {
				p.Log.ErrorContext(ctx, "noting the use", "error", err)
			}
			look = time.Now().Add(max(time.Minute, 20*time.Since(begun))) // the more there is to look at, the less often
		}
		found, err := p.Next(ctx)
		if err != nil && ctx.Err() == nil {
			p.Log.ErrorContext(ctx, "looking for work", "error", err)
		}
		if found && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
}

// Next does the next step, if there is one. An error means that the database did not work;
// other problems are written down for the operators.
func (p *Setup) Next(ctx context.Context) (found bool, err error) {
	j, err := p.claim(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	log := p.Log.With("tenant", j.slug, "step", j.step, "attempt", j.attempt)
	work, cancel := context.WithTimeout(ctx, stepTime)
	defer cancel()
	err = p.do(work, j)
	if ctx.Err() != nil { // stopped: the next one can begin at once
		end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_, err := p.Service.DB.Exec(end, `UPDATE tenant_setups SET lease = NULL, lease_until = NULL WHERE tenant_id = $1 AND lease = $2`, j.tenant, j.lease)
		return true, err
	}
	if errors.Is(err, errChanged) || err == nil {
		log.InfoContext(ctx, "step finished", "repeat", err != nil)
		return true, p.release(ctx, j, "", 0, false)
	}
	log.WarnContext(ctx, "step failed", "error", err)
	pause := min(time.Duration(j.attempt)*15*time.Second, 5*time.Minute)
	return true, p.release(ctx, j, sentence(err), pause, errors.As(err, &final{}))
}

func (p *Setup) claim(ctx context.Context) (j job, err error) {
	var todo []string
	j.lease = uuid.NewV7()
	err = p.Service.DB.QueryRow(ctx, `
		UPDATE tenant_setups s SET lease = $1, lease_until = now() + $2, attempts = attempts + 1
		FROM tenants t WHERE t.id = s.tenant_id AND s.tenant_id = (
			SELECT w.tenant_id FROM tenant_setups w JOIN tenants x ON x.id = w.tenant_id
			WHERE w.todo <> '{}' AND (NOT w.stopped OR x.status <> 'provisioning') AND w.next_try_at <= now() AND (w.lease_until IS NULL OR w.lease_until < now())
			ORDER BY w.next_try_at LIMIT 1 FOR UPDATE OF w SKIP LOCKED)
		RETURNING t.id, t.slug, t.name, t.status, s.todo, coalesce(s.admin_email, ''), s.changes, s.attempts`, j.lease, leaseTime).
		Scan(&j.tenant, &j.slug, &j.name, &j.status, &todo, &j.email, &j.changes, &j.attempt)
	for _, step := range []string{"login", "storage", "administrator", "invitation"} {
		if j.step == "" && slices.Contains(todo, step) {
			j.step = step
		}
	}
	return j, err
}

// release gives the tenant back after a failed step, or when a step has to be done again.
func (p *Setup) release(ctx context.Context, j job, problem string, pause time.Duration, giveUp bool) error {
	_, err := p.Service.DB.Exec(ctx, `
		UPDATE tenant_setups SET lease = NULL, lease_until = NULL,
			problem = CASE WHEN changes = $3 THEN $4 ELSE problem END,
			next_try_at = CASE WHEN changes = $3 THEN now() + $5 ELSE next_try_at END,
			todo = CASE WHEN changes = $3 AND $6 THEN array_remove(todo, $7) ELSE todo END
		WHERE tenant_id = $1 AND lease = $2`, j.tenant, j.lease, j.changes, problem, pause, giveUp, j.step)
	return err
}

// finish takes the step off the list, together with what else happens in the transaction.
func (j job) finish(ctx context.Context, tx pgx.Tx, next ...string) error {
	tag, err := tx.Exec(ctx, `
		UPDATE tenant_setups SET todo = array_remove(todo, $4) || $5::text[], attempts = 0, problem = '', next_try_at = now()
		WHERE tenant_id = $1 AND lease = $2 AND changes = $3`, j.tenant, j.lease, j.changes, j.step, next)
	if err == nil && tag.RowsAffected() == 0 {
		return errChanged
	}
	return err
}

func (p *Setup) do(ctx context.Context, j job) error {
	s := p.Service
	switch j.step {
	case "login":
		if err := s.syncRealm(ctx, j.slug, j.name); err != nil {
			return fmt.Errorf("the login could not be prepared: %w", err)
		}
	case "storage":
		if j.status != "provisioning" { // it has one already, and nobody may give it another from the website
			break
		}
		address := strings.ReplaceAll(p.Address, "{tenant}", j.slug)
		if err := answers(ctx, address); err != nil {
			return fmt.Errorf("no answer from the file storage at %s yet", address)
		}
		if err := s.ConnectFiles(ctx, j.slug, address); err != nil {
			return err
		}
	case "administrator":
		return p.firstAdministrator(ctx, j)
	case "invitation":
		if err := p.invite(ctx, j); err != nil {
			return err
		}
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error { return j.finish(ctx, tx) })
}

// answers tells whether there is an OpenCloud yet. Starting one is the work of the deployment tool.
func answers(ctx context.Context, address string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req) //nolint:gosec // the address comes from the settings
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// firstAdministrator opens the tenant. It never adds anybody to one that was open already:
// whoever can use the website for operators must not get into a tenant with it.
func (p *Setup) firstAdministrator(ctx context.Context, j job) error {
	s := p.Service
	if j.status != "provisioning" { // tenantctl was faster
		return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error { return j.finish(ctx, tx) })
	}
	account, err := s.Keycloak.EnsureAccount(ctx, j.slug, j.email)
	if err != nil {
		return fmt.Errorf("the account could not be created: %w", err)
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		done, err := tenants.SetStatus(ctx, tx, j.tenant, s.Actor, "", "active", "provisioning")
		if err != nil {
			return err
		}
		if !done {
			return errChanged
		}
		if err := s.ensureAdministrator(ctx, tx, j.tenant, j.slug, j.email, account.ID); err != nil {
			return err
		}
		return j.finish(ctx, tx, "invitation")
	})
}

// invite sends the invitation of the first administrator, again if it was asked for. It goes
// only to somebody who is in the tenant already and has not set a password.
func (p *Setup) invite(ctx context.Context, j job) error {
	s := p.Service
	if j.status != "active" {
		return final{errors.New("the organization is not active, so the invitation was not sent")}
	}
	var subject string
	err := s.DB.QueryRow(ctx, `SELECT l.subject FROM users u JOIN identity_links l ON l.tenant_id = u.tenant_id AND l.user_id = u.id
		WHERE u.tenant_id = $1 AND lower(u.email) = lower($2) AND u.status <> 'disabled' AND l.issuer = $3`, j.tenant, j.email, s.RealmsURL+"/"+j.slug).Scan(&subject)
	gone := final{errors.New("the first administrator is not in the organization any more, so the invitation was not sent")}
	if errors.Is(err, pgx.ErrNoRows) {
		return gone
	}
	if err != nil {
		return err
	}
	account, err := s.Keycloak.EnsureAccount(ctx, j.slug, j.email)
	if err != nil {
		return fmt.Errorf("the account could not be read: %w", err)
	}
	if account.ID != subject {
		return gone
	}
	if !account.NeedsPassword() {
		return nil
	}
	if err := s.sendInvitation(ctx, j.slug, account.ID); err != nil {
		return fmt.Errorf("the invitation could not be sent: %w", err)
	}
	return nil
}

// Waiting lists the tenants that wait for their OpenCloud, for the tool that starts it.
func (s *Service) Waiting(ctx context.Context) ([]string, error) {
	rows, err := s.DB.Query(ctx, `SELECT t.slug FROM tenant_setups s JOIN tenants t ON t.id = s.tenant_id WHERE t.status = 'provisioning' AND 'storage' = ANY (s.todo) AND NOT s.stopped ORDER BY s.begun_at`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// NoteProblems counts the problems of each tenant, and what is waiting, for the website of the operators.
func (s *Service) NoteProblems(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		for _, stmt := range []string{
			`LOCK TABLE platform_problems IN SHARE ROW EXCLUSIVE MODE`, // several provisioners
			`DELETE FROM platform_problems`,
			`INSERT INTO platform_problems (tenant_id, kind, count, since) SELECT tenant_id, kind, sum(number), min(since) FROM (` + problems + `) p GROUP BY tenant_id, kind`,
			`INSERT INTO platform_queues (queue, waiting, oldest) ` + queues + `
				ON CONFLICT (queue) DO UPDATE SET waiting = excluded.waiting, oldest = excluded.oldest`,
			// Copies that have stopped without a word. The last one of a program stays, so that it is missed.
			`DELETE FROM platform_programs p WHERE seen_at < now() - interval '1 hour' AND EXISTS (SELECT FROM platform_programs o WHERE o.program = p.program AND o.seen_at > p.seen_at)`,
		} {
			if _, err := tx.Exec(ctx, stmt); err != nil {
				return err
			}
		}
		return nil
	})
}

// NoteUsage keeps the highest values of the day for each tenant. Repeating it changes nothing.
func (s *Service) NoteUsage(ctx context.Context) error {
	_, err := s.DB.Exec(ctx, `
		INSERT INTO tenant_usage_daily AS d (tenant_id, day, stored, files, people, plan_id)
		SELECT t.id, (now() AT TIME ZONE 'UTC')::date, coalesce(u.bytes, 0), coalesce(u.files, 0), coalesce(p.people, 0), s.plan_id
		FROM tenants t LEFT JOIN storage_usage u ON u.tenant_id = t.id LEFT JOIN tenant_subscriptions s ON s.tenant_id = t.id
		LEFT JOIN (SELECT tenant_id, count(*) AS people FROM users WHERE status <> 'disabled' GROUP BY tenant_id) p ON p.tenant_id = t.id
		WHERE t.status <> 'provisioning'
		ORDER BY t.id -- several provisioners
		ON CONFLICT (tenant_id, day) DO UPDATE SET stored = greatest(d.stored, excluded.stored), files = greatest(d.files, excluded.files),
			people = greatest(d.people, excluded.people), plan_id = excluded.plan_id
		WHERE excluded.stored > d.stored OR excluded.files > d.files OR excluded.people > d.people OR excluded.plan_id IS DISTINCT FROM d.plan_id`)
	return err
}

// sentence makes an error readable, and short enough for the database.
func sentence(err error) string {
	text := []rune(strings.ToValidUTF8(strings.ReplaceAll(err.Error(), "\x00", ""), "?"))
	if len(text) == 0 {
		return "Unknown problem."
	}
	text[0] = []rune(strings.ToUpper(string(text[0])))[0]
	if len(text) > 450 {
		text = append(text[:450], '…')
	}
	return strings.TrimRight(string(text), ". \n") + "."
}
