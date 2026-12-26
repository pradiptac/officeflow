package provisioning

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/login"
	"github.com/pradiptac/officeflow/services/dms/internal/operators"
	"github.com/pradiptac/officeflow/services/dms/internal/organization"
	"github.com/pradiptac/officeflow/services/dms/internal/platformlog"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

// syncPlatformRealm prepares the login of operators (ADR-035). A mail cannot replace a
// password there: whoever reads the mail of an operator must not become one.
func (s *Service) syncPlatformRealm(ctx context.Context) error {
	settings := s.realmSettings("Platform administration", 30*time.Minute, operators.SessionTime)
	settings["resetPasswordAllowed"] = false
	if err := s.Keycloak.EnsureRealm(ctx, operators.Name, settings); err != nil {
		return err
	}
	if err := s.Keycloak.LockEmail(ctx, operators.Name); err != nil {
		return err
	}
	if err := s.Keycloak.RequireSecondFactor(ctx, operators.Name); err != nil {
		return err
	}
	if err := s.Keycloak.CloseAccountPages(ctx, operators.Name); err != nil {
		return err
	}
	return s.syncLogin(ctx, operators.Name, s.PlatformKeys)
}

// AddOperator gives a person access to the administration of the platform and sends an
// invitation. It can be repeated, for example if the invitation has expired. Somebody who was
// removed gets in again only with a new password and a new second factor.
func (s *Service) AddOperator(ctx context.Context, email string) error {
	email, err := organization.CleanEmail(email)
	if err != nil {
		return errors.New("the email address is not valid")
	}
	if err := s.syncPlatformRealm(ctx); err != nil {
		return err
	}
	account, err := s.Keycloak.EnsureAccount(ctx, operators.Name, email)
	if err != nil {
		return err
	}
	var active bool
	err = s.DB.QueryRow(ctx, `SELECT active FROM operators WHERE lower(email) = lower($1) AND subject = $2`, email, account.ID).Scan(&active)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if !active { // unknown or removed: an account with this address proves nothing
		if err := s.Keycloak.ResetAccount(ctx, operators.Name, account.ID); err != nil {
			return err
		}
	} else if !account.NeedsPassword() {
		return nil
	}
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var id uuid.UUID
		err := tx.QueryRow(ctx, `INSERT INTO operators (id, email, subject) VALUES ($1, $2, $3)
			ON CONFLICT (lower(email)) DO UPDATE SET active = true, subject = excluded.subject, updated_at = now()
			WHERE NOT operators.active OR operators.subject <> excluded.subject RETURNING id`, uuid.NewV7(), email, account.ID).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return recordOperator(ctx, tx, id, "operator.added")
	})
	if err != nil {
		return err
	}
	return s.inviteOperator(ctx, account.ID)
}

func (s *Service) inviteOperator(ctx context.Context, account string) error {
	return s.Keycloak.SendInvitation(ctx, operators.Name, account, login.ClientID, tenancy.URL(s.Base, operators.Name, "/"), invitationTime, true)
}

// ResetOperator helps somebody who has lost the password or the device with the codes. Both
// stop working at once, and a new invitation is sent.
func (s *Service) ResetOperator(ctx context.Context, email string) error {
	account, err := s.endOperator(ctx, email, "operator.reset", true)
	if err != nil {
		return err
	}
	if err := s.Keycloak.ResetAccount(ctx, operators.Name, account); err != nil {
		return err
	}
	return s.inviteOperator(ctx, account)
}

// RemoveOperator takes the access away at once. The name stays in the log.
func (s *Service) RemoveOperator(ctx context.Context, email string) error {
	account, err := s.endOperator(ctx, email, "operator.removed", false)
	if err != nil {
		return err
	}
	return s.Keycloak.DisableAccount(ctx, operators.Name, account)
}

// endOperator ends the sessions of an operator. It comes before the changes in Keycloak, so
// that it works while Keycloak is down; then the command reports the failure and is repeated.
func (s *Service) endOperator(ctx context.Context, email, action string, active bool) (account string, err error) {
	return account, pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var id uuid.UUID
		err := tx.QueryRow(ctx, `UPDATE operators SET active = $2 AND active, updated_at = now() WHERE lower(email) = lower($1) AND (active OR NOT $2) RETURNING id, subject`, email, active).Scan(&id, &account)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("there is no operator %s", email)
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM operator_sessions WHERE operator_id = $1`, id); err != nil {
			return err
		}
		return recordOperator(ctx, tx, id, action)
	})
}

func recordOperator(ctx context.Context, tx pgx.Tx, id uuid.UUID, action string) error {
	return platformlog.Write(ctx, tx, platformlog.Event{Actor: platformlog.Command, Action: action, Details: map[string]any{"operator": id}})
}

// Operator is one line of the list of operators.
type Operator struct {
	Email, Name string
	Active      bool
}

// Operators returns everybody who has or had access.
func (s *Service) Operators(ctx context.Context) ([]Operator, error) {
	rows, err := s.DB.Query(ctx, `SELECT email, display_name, active FROM operators ORDER BY lower(email)`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Operator])
}
