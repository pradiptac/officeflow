// Package audit records who did what. Entries are written in the transaction of the
// action itself, so there is no action without an entry and no entry without an action.
package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
)

// Actor is who caused an event.
type Actor struct {
	kind string
	user *string
}

// Operator is a person who runs the platform; System is the DMS itself.
var (
	Operator = Actor{kind: "operator"}
	System   = Actor{kind: "system"}
	// Visitor is somebody outside who uses a link. The details of the event name the link.
	Visitor = Actor{kind: "visitor"}
)

// User is a person of the tenant.
func User(id uuid.UUID) Actor {
	s := id.String()
	return Actor{"user", &s}
}

// Event is one entry. Details must not contain secrets or document contents.
type Event struct {
	Tenant       uuid.UUID
	Actor        Actor
	Action       string // for example "user.login"
	ResourceType string
	ResourceID   string
	Denied       bool
	Details      map[string]any
}

// Write adds an entry within the transaction.
func Write(ctx context.Context, tx pgx.Tx, e Event) error {
	outcome := "success"
	if e.Denied {
		outcome = "denied"
	}
	details := []byte("{}")
	if len(e.Details) > 0 {
		var err error
		if details, err = json.Marshal(e.Details); err != nil {
			return fmt.Errorf("audit details: %w", err)
		}
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO audit_logs (id, tenant_id, actor_kind, actor_user_id, action, resource_type, resource_id, outcome, request_id, details)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		uuid.NewV7().String(), e.Tenant.String(), e.Actor.kind, e.Actor.user, e.Action, e.ResourceType, e.ResourceID,
		outcome, httpapi.RequestID(ctx), details)
	if err != nil {
		return fmt.Errorf("write audit entry: %w", err)
	}
	return nil
}
