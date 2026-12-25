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
	user            uuid.UUID
	allowed, denied bool        // in the whole tenant
	in, notIn       []uuid.UUID // departments, including those below
	member          []uuid.UUID // departments whose internal documents the user may see
}

// Documents returns the scope for one of the permissions for documents.
func Documents(ctx context.Context, tx pgx.Tx, tenant, user uuid.UUID, permission string) (Scope, error) {
	s := Scope{user: user, in: []uuid.UUID{}, notIn: []uuid.UUID{}, member: []uuid.UUID{}}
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

// Where returns the condition for a row d of the table documents. Its values are added to args.
func (s Scope) Where(args *[]any) string {
	p := func(v any) string {
		*args = append(*args, v)
		return fmt.Sprintf("$%d", len(*args))
	}
	// Without a department some comparisons are unknown; that must mean "no".
	return `coalesce(NOT ` + p(s.denied) + ` AND (d.department_id IS NULL OR d.department_id <> ALL (` + p(s.notIn) + `)) AND (` + p(s.allowed) +
		` OR d.owner_id = ` + p(s.user) + ` OR d.department_id = ANY (` + p(s.in) + `) OR (d.classification = 'internal' AND d.department_id = ANY (` + p(s.member) + `))), false)`
}
