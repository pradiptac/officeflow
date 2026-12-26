// Package heartbeat lets every program say that it is alive and what it can reach, and what it has measured lately. Operators
// see it on their website.
package heartbeat

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/health"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
)

// Interval is the time between two signs of life.
const Interval = 15 * time.Second

// Transaction runs a function in a transaction that belongs to no tenant.
type Transaction func(context.Context, func(pgx.Tx) error) error

// Run writes signs of life until ctx ends, and then that the program has stopped as it should.
func Run(ctx context.Context, in Transaction, program string, m *health.Monitor, interval time.Duration, log *slog.Logger) {
	instance, err := os.Hostname()
	if err != nil || instance == "" {
		instance = "unknown"
	}
	exec := func(ctx context.Context, query string, args ...any) {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		err := in(ctx, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, query, args...)
			return err
		})
		if err != nil && ctx.Err() == nil {
			log.WarnContext(ctx, "no sign of life", "error", err)
		}
	}
	wait := min(interval, 2*time.Second) // the first checks have to finish
	for {
		select {
		case <-ctx.Done():
			exec(context.WithoutCancel(ctx), `DELETE FROM platform_programs WHERE program = $1 AND instance = $2`, program, instance)
			return
		case <-time.After(wait):
		}
		wait = interval
		report := m.Report()
		services, err := json.Marshal(report.Services)
		measures, second := json.Marshal(measure.Look())
		if err = errors.Join(err, second); err != nil { // impossible for these types
			log.ErrorContext(ctx, "sign of life", "error", err)
			return
		}
		exec(ctx, `INSERT INTO platform_programs (program, instance, status, services, measures) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (program, instance) DO UPDATE SET status = excluded.status, services = excluded.services, measures = excluded.measures, seen_at = now()`,
			program, instance, string(report.Status), services, measures)
	}
}
