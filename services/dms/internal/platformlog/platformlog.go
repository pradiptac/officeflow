// Package platformlog records what the people who run the platform have done. What concerns a
// tenant is written into its own audit log too, so that it can see what was done to it.
package platformlog

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/audit"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
)

// Actor is who caused an event.
type Actor struct {
	kind string
	id   *string
}

var (
	// Command is somebody at the command line of the server, who uses tenantctl.
	Command = Actor{kind: "command"}
	// System is the platform itself.
	System = Actor{kind: "system"}
)

// Operator is a person who is logged in to the administration of the platform.
func Operator(id uuid.UUID) Actor {
	s := id.String()
	return Actor{"operator", &s}
}

// Actions lists everything that is written. Tests fail if one is missing, because then the
// website would not know how to say it.
var Actions = []string{
	"operator.login", "operator.logout", "operator.session_ended", "operator.added", "operator.reset", "operator.removed",
	"tenant.created", "tenant.activated", "tenant.suspended", "tenant.renamed", "tenant.setup_continued", "tenant.setup_stopped", "tenant.invitation_repeated", "tenant.subscription_changed", "user.invited", "role.granted",
	"files.connected", "files.limits_changed", "files.check_requested", "files.reread_requested", "file.destruction_confirmed", "search.reindex_requested",
	"plan.created", "plan.changed", "usage.exported", "backup.restored", "log.accepted", "secrets.changed",
}

// Event is one entry. It must not contain secrets or anything out of the documents of a tenant.
type Event struct {
	Actor   Actor
	Action  string
	Tenant  uuid.UUID // zero: it concerns no tenant
	Denied  bool
	Details map[string]any

	// Only for tenants. Without a resource the event is about the tenant itself.
	ResourceType, ResourceID string
	// Internal details are only in the log of the platform.
	Internal map[string]any
}

// Write adds an entry within the transaction. For a tenant, the transaction must belong to it.
func Write(ctx context.Context, tx pgx.Tx, e Event) error {
	details := map[string]any{}
	maps.Copy(details, e.Details)
	maps.Copy(details, e.Internal)
	var tenant *string
	if e.Tenant != (uuid.UUID{}) {
		s := e.Tenant.String()
		tenant = &s
		entry := audit.Event{Tenant: e.Tenant, Actor: audit.Operator, Action: e.Action, ResourceType: e.ResourceType, ResourceID: e.ResourceID, Details: e.Details}
		if e.ResourceType == "" {
			entry.ResourceType, entry.ResourceID = "tenant", s
		} else {
			details[e.ResourceType] = e.ResourceID
		}
		if err := audit.Write(ctx, tx, entry); err != nil {
			return err
		}
	}
	outcome := "success"
	if e.Denied {
		outcome = "denied"
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return fmt.Errorf("log details: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO platform_logs (id, actor_kind, operator_id, action, tenant_id, outcome, request_id, details)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		uuid.NewV7().String(), e.Actor.kind, e.Actor.id, e.Action, tenant, outcome, httpapi.RequestID(ctx), raw); err != nil {
		return fmt.Errorf("write platform log: %w", err)
	}
	return nil
}
