package workflows

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
)

// Worker acts when a timer ends: a wait is over, or an answer is overdue. The timers are
// rows in the database, so they also end while no worker runs; the next one catches up.
type Worker struct {
	db  *postgres.DB
	log *slog.Logger
}

// NewWorker needs a database connection with the role dms_worker.
func NewWorker(db *postgres.DB, log *slog.Logger) *Worker { return &Worker{db, log} }

const perLook = 50 // timers

// Run looks for ended timers until ctx ends.
func (w *Worker) Run(ctx context.Context, every time.Duration) {
	for ctx.Err() == nil {
		done, err := w.Look(ctx)
		if err != nil && ctx.Err() == nil {
			w.log.ErrorContext(ctx, "timers of workflows cannot be read", "error", err)
		}
		if done == perLook {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(every):
		}
	}
}

// Look works on the timers that have ended and returns how many there were. Several workers
// can do this at once: whoever locks the workflow first removes the timer.
func (w *Worker) Look(ctx context.Context) (int, error) {
	timers, err := w.db.DueTimers(ctx, perLook)
	for _, t := range timers {
		began := time.Now()
		err := w.ring(ctx, t)
		measure.Job(ctx, "workflow_timer", began, err)
		if err != nil && ctx.Err() == nil {
			w.log.WarnContext(ctx, "a workflow will be tried again", "tenant_id", t.Tenant, "instance_id", t.Instance, "error", err)
			// Longer and longer pauses, up to an hour. After three tries tenantctl problems shows it.
			if err := w.db.InTenant(ctx, t.Tenant, func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, `UPDATE workflow_timers SET attempts = attempts + 1, fires_at = now() + least(interval '1 minute' * 2 ^ least(attempts, 10), interval '1 hour') WHERE tenant_id = $1 AND step_id = $2`, t.Tenant, t.Step)
				return err
			}); err != nil {
				return len(timers), err
			}
		}
	}
	return len(timers), err
}

func (w *Worker) ring(ctx context.Context, t postgres.Timer) (err error) {
	defer func() { // one broken workflow must not stop all others
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v\n%s", p, debug.Stack())
		}
	}()
	return w.db.InTenant(ctx, t.Tenant, func(tx pgx.Tx) error {
		run, err := load(ctx, tx, t.Tenant, nil, t.Instance)
		if errors.Is(err, httpapi.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		return run.ring(t.Step) //nolint:contextcheck // a run is a context
	})
}
