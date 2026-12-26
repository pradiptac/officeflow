// Package access decides what a user may do. All rules are here:
//
//   - Without a grant the answer is no.
//   - A role is granted to a user or a group, for the whole tenant or for a department
//     and everything below it, forever or until a time.
//   - A deny grant takes the permissions of its role away and overrides every allow.
//   - The manager of a department may manage it and the departments below it, and all documents and tags there.
//   - The built-in administrator role has every permission.
//   - The owner of a document may do everything with it.
//   - The members of a department may see its documents, unless they are confidential.
//   - Whoever a document is shared with may see it, and also edit it if the share says so.
//   - Whoever has a task in a workflow may see the document until the workflow ends.
//   - A link for people outside needs a role with documents.share_outside, and gives them only
//     what package links describes.
package access

import (
	"context"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"
)

// Permissions that a role can contain.
const (
	ManageUsers       = "users.manage"
	ManageDepartments = "departments.manage"
	ManageGroups      = "groups.manage"
	ManageRoles       = "roles.manage" // includes giving roles, so its owner can get every permission
	CreateDocuments   = "documents.create"
	ViewDocuments     = "documents.view"          // also confidential ones
	EditDocuments     = "documents.edit"          // title, description and new versions
	ManageDocuments   = "documents.manage"        // owner, department, classification and trash
	ShareOutside      = "documents.share_outside" // links for people without an account, to documents that the user manages
	ManageTemplates   = "templates.manage"
	ManageTags        = "tags.manage"
	ManageWorkflows   = "workflows.manage" // definitions, and running ones: give tasks to others, cancel
	ManageSettings    = "settings.manage"
	ManageRetention   = "retention.manage"   // rules, the rule of a document, and taking documents out of the archive
	ManageHolds       = "legal_holds.manage" // only counts for the whole tenant
	DestroyDocuments  = "documents.destroy"  // ask for it, and approve what others ask for; only counts for the whole tenant
	ViewAudit         = "audit.view"         // what everybody has done; only counts for the whole tenant
	ViewStorage       = "storage.view"       // includes the names of infected and damaged files of everybody
)

// Permissions lists all of them.
var Permissions = []string{ManageUsers, ManageDepartments, ManageGroups, ManageRoles, CreateDocuments, ViewDocuments, EditDocuments, ManageDocuments, ShareOutside, ManageTemplates, ManageTags, ManageWorkflows, ManageSettings, ManageRetention, ManageHolds, DestroyDocuments, ViewAudit, ViewStorage}

// What the manager of a department may do there without a role.
var managers = []string{ManageDepartments, CreateDocuments, ViewDocuments, EditDocuments, ManageDocuments, ManageTags}

// Can answers for one action. department is the one the action is about, or nil if it
// concerns the whole tenant; then grants for single departments do not count.
func Can(ctx context.Context, tx pgx.Tx, tenant, user uuid.UUID, permission string, department *uuid.UUID) (allowed bool, err error) {
	err = tx.QueryRow(ctx, `
		WITH RECURSIVE place AS (
			SELECT id, parent_id FROM departments WHERE tenant_id = $1 AND id = $4
			UNION
			SELECT d.id, d.parent_id FROM departments d JOIN place p ON d.id = p.parent_id WHERE d.tenant_id = $1
		), effects AS (
			SELECT g.effect FROM role_grants g JOIN roles r ON r.tenant_id = g.tenant_id AND r.id = g.role_id
			WHERE g.tenant_id = $1
				AND (g.expires_at IS NULL OR g.expires_at > now())
				AND (g.user_id = $2 OR g.group_id IN (SELECT group_id FROM group_members WHERE tenant_id = $1 AND user_id = $2))
				AND (g.department_id IS NULL OR g.department_id IN (SELECT id FROM place))
				AND (r.administrator OR EXISTS (SELECT FROM role_permissions p WHERE p.tenant_id = $1 AND p.role_id = r.id AND p.permission = $3))
			UNION ALL
			SELECT 'allow' FROM department_members
			WHERE $3 = ANY ($5) AND tenant_id = $1 AND user_id = $2 AND manager AND department_id IN (SELECT id FROM place)
		)
		SELECT coalesce(bool_or(effect = 'allow') AND NOT bool_or(effect = 'deny'), false) FROM effects`,
		tenant, user, permission, department, managers).Scan(&allowed)
	if err != nil {
		return false, fmt.Errorf("check permission: %w", err)
	}
	return allowed, nil
}

type effect struct {
	department      *uuid.UUID // nil: the whole tenant
	allowed, denied bool
}

// effects tells what grants say about a permission in the whole tenant and in every department.
func effects(ctx context.Context, tx pgx.Tx, tenant, user uuid.UUID, permission string) ([]effect, error) {
	rows, err := tx.Query(ctx, `
		WITH RECURSIVE effects AS (
			SELECT g.department_id, g.effect FROM role_grants g JOIN roles r ON r.tenant_id = g.tenant_id AND r.id = g.role_id
			WHERE g.tenant_id = $1
				AND (g.expires_at IS NULL OR g.expires_at > now())
				AND (g.user_id = $2 OR g.group_id IN (SELECT group_id FROM group_members WHERE tenant_id = $1 AND user_id = $2))
				AND (r.administrator OR EXISTS (SELECT FROM role_permissions p WHERE p.tenant_id = $1 AND p.role_id = r.id AND p.permission = $3))
			UNION ALL
			SELECT department_id, 'allow' FROM department_members
			WHERE $3 = ANY ($4) AND tenant_id = $1 AND user_id = $2 AND manager
		), own AS (
			SELECT d.id, d.parent_id,
				EXISTS (SELECT FROM effects e WHERE e.effect = 'allow' AND (e.department_id IS NULL OR e.department_id = d.id)) AS allowed,
				EXISTS (SELECT FROM effects e WHERE e.effect = 'deny' AND (e.department_id IS NULL OR e.department_id = d.id)) AS denied
			FROM departments d WHERE d.tenant_id = $1
		), tree AS (
			SELECT id, allowed, denied FROM own WHERE parent_id IS NULL
			UNION ALL
			SELECT o.id, o.allowed OR t.allowed, o.denied OR t.denied FROM own o JOIN tree t ON o.parent_id = t.id
		)
		SELECT id, allowed, denied FROM tree WHERE allowed OR denied
		UNION ALL
		SELECT NULL, coalesce(bool_or(effect = 'allow'), false), coalesce(bool_or(effect = 'deny'), false) FROM effects WHERE department_id IS NULL`,
		tenant, user, permission, managers)
	if err != nil {
		return nil, fmt.Errorf("list permissions: %w", err)
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (e effect, err error) {
		return e, row.Scan(&e.department, &e.allowed, &e.denied)
	})
	if err != nil {
		return nil, fmt.Errorf("list permissions: %w", err)
	}
	return all, nil
}

// Departments returns every department for which Can would allow the permission. It reads
// them all at once, for lists; a test compares both answers.
func Departments(ctx context.Context, tx pgx.Tx, tenant, user uuid.UUID, permission string) (map[uuid.UUID]bool, error) {
	all, err := effects(ctx, tx, tenant, user, permission)
	allowed := map[uuid.UUID]bool{}
	for _, e := range all {
		if e.department != nil && e.allowed && !e.denied {
			allowed[*e.department] = true
		}
	}
	return allowed, err
}

// Who returns the active users for whom Can would allow the permission. A test compares both.
func Who(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, permission string, department *uuid.UUID) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `
		WITH RECURSIVE place AS (
			SELECT id, parent_id FROM departments WHERE tenant_id = $1 AND id = $3
			UNION
			SELECT d.id, d.parent_id FROM departments d JOIN place p ON d.id = p.parent_id WHERE d.tenant_id = $1
		), effects AS (
			SELECT coalesce(g.user_id, m.user_id) AS user_id, g.effect FROM role_grants g JOIN roles r ON r.tenant_id = g.tenant_id AND r.id = g.role_id
			LEFT JOIN group_members m ON m.tenant_id = g.tenant_id AND m.group_id = g.group_id
			WHERE g.tenant_id = $1 AND (g.expires_at IS NULL OR g.expires_at > now())
				AND (g.department_id IS NULL OR g.department_id IN (SELECT id FROM place))
				AND (r.administrator OR EXISTS (SELECT FROM role_permissions p WHERE p.tenant_id = $1 AND p.role_id = r.id AND p.permission = $2))
			UNION ALL
			SELECT user_id, 'allow' FROM department_members
			WHERE $2 = ANY ($4) AND tenant_id = $1 AND manager AND department_id IN (SELECT id FROM place)
		)
		SELECT u.id FROM users u JOIN effects e ON e.user_id = u.id WHERE u.tenant_id = $1 AND u.status <> 'disabled'
		GROUP BY u.id HAVING bool_or(e.effect = 'allow') AND NOT bool_or(e.effect = 'deny') ORDER BY u.id`,
		tenant, permission, department, managers)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// Denied returns those of the users to whom a role denies the permission in a department, or
// with nil in the whole tenant.
func Denied(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, users []uuid.UUID, permission string, department *uuid.UUID) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `
		WITH RECURSIVE place AS (
			SELECT id, parent_id FROM departments WHERE tenant_id = $1 AND id = $4
			UNION
			SELECT d.id, d.parent_id FROM departments d JOIN place p ON d.id = p.parent_id WHERE d.tenant_id = $1
		)
		SELECT DISTINCT coalesce(g.user_id, m.user_id) FROM role_grants g JOIN roles r ON r.tenant_id = g.tenant_id AND r.id = g.role_id
		LEFT JOIN group_members m ON m.tenant_id = g.tenant_id AND m.group_id = g.group_id
		WHERE g.tenant_id = $1 AND g.effect = 'deny' AND (g.expires_at IS NULL OR g.expires_at > now()) AND coalesce(g.user_id, m.user_id) = ANY ($2)
			AND (g.department_id IS NULL OR g.department_id IN (SELECT id FROM place))
			AND (r.administrator OR EXISTS (SELECT FROM role_permissions p WHERE p.tenant_id = $1 AND p.role_id = r.id AND p.permission = $3))`,
		tenant, users, permission, department)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// Somewhere tells whether the user has the permission for the whole tenant or for any department.
func Somewhere(ctx context.Context, tx pgx.Tx, tenant, user uuid.UUID, permission string) (bool, error) {
	if ok, err := Can(ctx, tx, tenant, user, permission, nil); ok || err != nil {
		return ok, err
	}
	departments, err := Departments(ctx, tx, tenant, user, permission)
	return len(departments) > 0, err
}

// HoldsRole tells whether a user has any role, directly or through a group.
func HoldsRole(ctx context.Context, tx pgx.Tx, tenant, user uuid.UUID) (holds bool, err error) {
	err = tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT FROM role_grants WHERE tenant_id = $1
			AND (user_id = $2 OR group_id IN (SELECT group_id FROM group_members WHERE tenant_id = $1 AND user_id = $2)))`,
		tenant, user).Scan(&holds)
	return holds, err
}

// GroupHoldsRole tells whether joining the group gives a role.
func GroupHoldsRole(ctx context.Context, tx pgx.Tx, tenant, group uuid.UUID) (holds bool, err error) {
	err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM role_grants WHERE tenant_id = $1 AND group_id = $2)`, tenant, group).Scan(&holds)
	return holds, err
}

// HasAdministrator tells whether an active user can manage roles without a time limit.
// Without one nobody in the tenant could repair the permissions.
func HasAdministrator(ctx context.Context, tx pgx.Tx, tenant uuid.UUID) (has bool, err error) {
	err = tx.QueryRow(ctx, `
		WITH grants AS (
			SELECT coalesce(g.user_id, m.user_id) AS user_id, g.effect, g.expires_at
			FROM role_grants g JOIN roles r ON r.tenant_id = g.tenant_id AND r.id = g.role_id
			LEFT JOIN group_members m ON m.tenant_id = g.tenant_id AND m.group_id = g.group_id
			WHERE g.tenant_id = $1 AND g.department_id IS NULL
				AND (r.administrator OR EXISTS (SELECT FROM role_permissions p WHERE p.tenant_id = $1 AND p.role_id = r.id AND p.permission = $2))
		)
		SELECT EXISTS (SELECT FROM users u WHERE u.tenant_id = $1 AND u.status = 'active'
			AND EXISTS (SELECT FROM grants g WHERE g.user_id = u.id AND g.effect = 'allow' AND g.expires_at IS NULL)
			AND NOT EXISTS (SELECT FROM grants g WHERE g.user_id = u.id AND g.effect = 'deny' AND (g.expires_at IS NULL OR g.expires_at > now())))`,
		tenant, ManageRoles).Scan(&has)
	return has, err
}
