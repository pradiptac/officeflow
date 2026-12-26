package provisioning

import (
	"context"
	"errors"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/destruction"
	"github.com/pradiptac/officeflow/services/dms/internal/seals"
)

// AfterRestore brings a platform in order that was restored from a backup, before anybody can
// use it (ADR-038). It returns how many documents it has destroyed again. It can be repeated.
func (s *Service) AfterRestore(ctx context.Context, destroyed []destruction.Destroyed) (again int, err error) {
	// Sessions that were ended after the backup must not come back.
	if err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM sessions`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM operator_sessions`); err != nil {
			return err
		}
		// The programs of the old server will not give signs of life again.
		if _, err := tx.Exec(ctx, `DELETE FROM platform_programs`); err != nil {
			return err
		}
		// The copies of the seals outside of this server have later ones than the backup.
		if err := seals.NewChain(ctx, tx); err != nil {
			return err
		}
		// Files can only be compared when everything runs again; CheckAll is for that moment.
		_, err := tx.Exec(ctx, `UPDATE file_platforms SET check_due_at = now() + interval '1 hour', check_lease = NULL, check_lease_until = NULL`)
		return err
	}); err != nil {
		return 0, err
	}
	for _, d := range destroyed {
		there, err := destruction.Repeat(ctx, s.DB, d)
		if err != nil {
			return again, err
		}
		if there {
			again++
		}
	}
	// The index is empty now, although the database says that everything is in it.
	tenants, err := s.List(ctx)
	if err != nil {
		return again, err
	}
	for _, t := range tenants {
		if err := s.Reindex(ctx, t.Slug); err != nil {
			return again, err
		}
	}
	return again, pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		return s.record(ctx, tx, uuid.UUID{}, "backup.restored", map[string]any{"destroyed_again": again})
	})
}

// AcceptLog notes that an operator knows about everything that does not fit in the logs. Without
// this the warning would never end, because nobody can repair a log.
func (s *Service) AcceptLog(ctx context.Context, reason string) (found int64, err error) {
	if reason = strings.TrimSpace(reason); reason == "" || len(reason) > 500 {
		return 0, errors.New("say in up to 500 characters what has happened")
	}
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if found, err = seals.Accept(ctx, tx); err != nil || found == 0 {
			return err
		}
		return s.record(ctx, tx, uuid.UUID{}, "log.accepted", map[string]any{"findings": found, "reason": reason})
	})
	return found, err
}
