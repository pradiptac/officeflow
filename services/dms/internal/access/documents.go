package access

import (
	"context"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"
)

// Scope describes the documents with which a user may do something. Lists and single
// documents are filtered by the same condition, so they cannot disagree.
type Scope struct {
	permission      string
	user            uuid.UUID
	allowed, denied bool        // in the whole tenant
	in, notIn       []uuid.UUID // departments, including those below
	member          []uuid.UUID // departments whose internal documents the user may see
}

// Documents returns the scope for one of the permissions for documents.
func Documents(ctx context.Context, tx pgx.Tx, tenant, user uuid.UUID, permission string) (Scope, error) {
	s := Scope{permission: permission, user: user, in: []uuid.UUID{}, notIn: []uuid.UUID{}, member: []uuid.UUID{}}
	all, err := effects(ctx, tx, tenant, user, permission)
	if err != nil {
		return s, err
	}
	for _, e := range all {
		if e.department == nil {
			s.allowed, s.denied = e.allowed, e.denied
			continue
		}
		if e.allowed {
			s.in = append(s.in, *e.department)
		}
		if e.denied {
			s.notIn = append(s.notIn, *e.department)
		}
	}
	if permission != ViewDocuments {
		return s, nil
	}
	rows, err := tx.Query(ctx, `SELECT department_id FROM department_members WHERE tenant_id = $1 AND user_id = $2`, tenant, user)
	if err != nil {
		return s, err
	}
	s.member, err = pgx.AppendRows(s.member, rows, pgx.RowTo[uuid.UUID])
	return s, err
}

// ShareCounts is the condition for a row s of document_shares that has not ended.
const ShareCounts = `(s.expires_at IS NULL OR s.expires_at > now())`

// SharedWith returns the condition for a row s of document_shares that reaches a user:
// directly, or as a member of a group or department.
func SharedWith(tenant, user string) string {
	return `s.tenant_id = ` + tenant + ` AND ` + ShareCounts + ` AND (s.user_id = ` + user + `
		OR s.group_id IN (SELECT group_id FROM group_members WHERE tenant_id = ` + tenant + ` AND user_id = ` + user + `)
		OR s.department_id IN (SELECT department_id FROM department_members WHERE tenant_id = ` + tenant + ` AND user_id = ` + user + `))`
}

// Where returns the condition for a row d of the table documents. Its values are added to args.
func (s Scope) Where(args *[]any) string {
	p := func(v any) string {
		*args = append(*args, v)
		return fmt.Sprintf("$%d", len(*args))
	}
	user := p(s.user)
	// Shares allow to see a document, and some also to edit it. They never allow to manage it.
	shared := `false`
	if s.permission != ManageDocuments {
		shared = `EXISTS (SELECT FROM document_shares s WHERE s.document_id = d.id AND ` + SharedWith("d.tenant_id", user)
		if s.permission == EditDocuments {
			shared += ` AND s.can_edit`
		}
		shared += `)`
	}
	// Without a department some comparisons are unknown; that must mean "no".
	return `coalesce(NOT ` + p(s.denied) + ` AND (d.department_id IS NULL OR d.department_id <> ALL (` + p(s.notIn) + `)) AND (` + p(s.allowed) +
		` OR d.owner_id = ` + user + ` OR d.department_id = ANY (` + p(s.in) + `) OR (d.classification = 'internal' AND d.department_id = ANY (` + p(s.member) + `)) OR ` + shared + `), false)`
}
