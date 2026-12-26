package provisioning

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/keycloak"
)

// Changeable is what scripts/secrets.sh can change (ADR-044).
var Changeable = []string{"passwords", "keys", "finish", "certificates"}

// Change says when something was changed the last time.
type Change struct {
	What string
	At   time.Time
}

// SecretsChanged writes into the log of the platform that somebody has changed secrets.
func (s *Service) SecretsChanged(ctx context.Context, what string) error {
	if !slices.Contains(Changeable, what) {
		return fmt.Errorf("there is no %q to change", what)
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		return s.record(ctx, tx, uuid.UUID{}, "secrets.changed", map[string]any{"what": what})
	})
}

// Secrets lists when they were changed the last time.
func (s *Service) Secrets(ctx context.Context) ([]Change, error) {
	rows, err := s.DB.Query(ctx, `SELECT details->>'what', max(occurred_at) FROM platform_logs WHERE action = 'secrets.changed' GROUP BY 1 ORDER BY 2 DESC`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Change])
}

// ChangeKeycloakPasswords gives the client that manages Keycloak, and the first administrator, new
// passwords. It can be repeated: then the new password of the client counts already.
func (s *Service) ChangeKeycloakPasswords(ctx context.Context, client, secret, password string) error {
	if len(secret) < 32 || len(password) < 32 {
		return errors.New("the new passwords need at least 32 characters")
	}
	admin := s.Keycloak
	if err := admin.Check(ctx); err != nil {
		admin = keycloak.NewAdmin(s.RealmsURL, client, secret)
		if admin.Check(ctx) != nil {
			return err
		}
	}
	// In production nobody may be called like this.
	if _, err := admin.SetPassword(ctx, "master", "admin", password); err != nil {
		return err
	}
	return admin.SetClientPassword(ctx, "master", client, secret)
}
