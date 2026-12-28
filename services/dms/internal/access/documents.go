package access

import (
	"context"
	"fmt"
	"slices"
	"strings"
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
	all, err := Scopes(ctx, tx, tenant, user, permission)
	return all[permission], err
}

// Scopes is Documents for several permissions at once.
func Scopes(ctx context.Context, tx pgx.Tx, tenant, user uuid.UUID, permissions ...string) (map[string]Scope, error) {
	scopes := map[string]Scope{}
	// If something fails, nobody may do anything, also if a caller forgets to look at the error.
	for _, permission := range permissions {
		scopes[permission] = Scope{permission: permission, user: user, denied: true, in: []uuid.UUID{}, notIn: []uuid.UUID{}, member: []uuid.UUID{}}
	}
	all, err := effects(ctx, tx, tenant, user, permissions)
	if err != nil {
		return scopes, err
	}
	member := []uuid.UUID{}
	if slices.Contains(permissions, ViewDocuments) {
		rows, err := tx.Query(ctx, `SELECT department_id FROM department_members WHERE tenant_id = $1 AND user_id = $2`, tenant, user)
		if err != nil {
			return scopes, err
		}
		if member, err = pgx.AppendRows(member, rows, pgx.RowTo[uuid.UUID]); err != nil {
			return scopes, err
		}
	}
	for permission, s := range scopes {
		s.denied = false
		for _, e := range all[permission] {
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
		if permission == ViewDocuments {
			s.member = member
		}
		scopes[permission] = s
	}
	return scopes, nil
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

// hasTask finds the running workflows in which a user has a task or has answered.
func hasTask(tenant, user string) string {
	return `FROM workflow_tasks k JOIN workflow_instances i ON i.tenant_id = k.tenant_id AND i.id = k.instance_id
		WHERE k.tenant_id = ` + tenant + ` AND k.user_id = ` + user + ` AND k.state NOT IN ('waiting', 'closed') AND i.ended_at IS NULL`
}

// WhereFolder is the condition for a row fd of folders whose name the user may know: their own ones, and
// those of departments where they see all internal documents. It needs a scope for ViewDocuments.
func (s Scope) WhereFolder(args *[]any) string {
	n := len(*args) + 1
	*args = append(*args, s.denied, s.user, s.notIn, s.allowed, append(slices.Clone(s.in), s.member...))
	return fmt.Sprintf(`coalesce(NOT $%d::bool AND (fd.owner_id = $%d OR fd.department_id IS NOT NULL AND fd.department_id <> ALL ($%d::uuid[]) AND ($%d::bool OR fd.department_id = ANY ($%d::uuid[]))), false)`, n, n+1, n+2, n+3, n+4)
}

// Granted is the condition for a row d that a role allows the permission there. Owners,
// members, shares and tasks do not count.
func (s Scope) Granted(args *[]any) string {
	first := len(*args) + 1
	*args = append(*args, s.denied, s.notIn, s.allowed, s.in)
	return fmt.Sprintf(`coalesce(NOT $%d::bool AND (d.department_id IS NULL OR d.department_id <> ALL ($%d::uuid[])) AND ($%d::bool OR d.department_id = ANY ($%d::uuid[])), false)`, first, first+1, first+2, first+3)
}

// Where returns the condition for a row d of the table documents. Its values are added to args.
func (s Scope) Where(args *[]any) string { return s.where(args, "") }

// WhereDownload is Where for people who may also get the file. It needs a scope for
// ViewDocuments. Somebody who only has a share that is for looking may not; every other way to
// the document is enough.
func (s Scope) WhereDownload(args *[]any) string { return s.where(args, ` AND s.can_download`) }

// WhereComment is the same for people who may also write comments.
func (s Scope) WhereComment(args *[]any) string { return s.where(args, ` AND s.can_comment`) }

func (s Scope) where(args *[]any, ofShare string) string {
	p := func(v any) string {
		*args = append(*args, v)
		return fmt.Sprintf("$%d", len(*args))
	}
	user := p(s.user)
	// Shares allow to see a document, and some also to edit it. They never allow to manage it.
	shared := `false`
	if s.permission != ManageDocuments {
		shared = `EXISTS (SELECT FROM document_shares s WHERE s.document_id = d.id AND ` + SharedWith("d.tenant_id", user) + ofShare
		if s.permission == EditDocuments {
			shared += ` AND s.can_edit`
		}
		shared += `)`
	}
	tasks := `false`
	if s.permission == ViewDocuments {
		tasks = `EXISTS (SELECT ` + hasTask("d.tenant_id", user) + ` AND i.document_id = d.id)`
	}
	// Without a department some comparisons are unknown; that must mean "no".
	return `coalesce(NOT ` + p(s.denied) + ` AND (d.department_id IS NULL OR d.department_id <> ALL (` + p(s.notIn) + `)) AND (` + p(s.allowed) +
		` OR d.owner_id = ` + user + ` OR d.department_id = ANY (` + p(s.in) + `) OR (d.classification = 'internal' AND d.department_id = ANY (` + p(s.member) + `)) OR ` + shared + ` OR ` + tasks + `), false)`
}

// Source is a place in which to look for documents: From gives rows s, and Match says which rows
// d of documents belong to one of them.
type Source struct{ From, Match string }

// Everywhere looks at all documents of the tenant.
var Everywhere = Source{`(SELECT) s`, `true`}

// Single looks at those whose ID a query gives as "id". They are read one after the other: that is fast
// also if the tenant has very many, and does not depend on what PostgreSQL expects.
func Single(query string) Source { return Source{`(` + query + `) s`, `d.id = s.id`} }

// Sources returns places that together have every document for which Where can be true. For most
// people these are few of all documents. Where still has to be asked.
func (s Scope) Sources(args *[]any) []Source {
	if s.allowed || s.denied {
		return []Source{Everywhere}
	}
	first := len(*args) + 1
	*args = append(*args, s.user, append(slices.Clone(s.in), s.member...))
	user := fmt.Sprintf("$%d", first)
	out := []Source{{`(SELECT) s`, `d.owner_id = ` + user}, {fmt.Sprintf(`(SELECT DISTINCT unnest($%d::uuid[]) AS id) s`, first+1), `d.department_id = s.id`}}
	if s.permission != ManageDocuments {
		single := `SELECT s.document_id AS id FROM document_shares s WHERE ` + SharedWith("$1", user)
		if s.permission == ViewDocuments {
			single += ` UNION SELECT i.document_id ` + hasTask("$1", user)
		} else {
			single = strings.Replace(single, `SELECT `, `SELECT DISTINCT `, 1)
		}
		out = append(out, Single(single))
	}
	return out
}

// Newest is a query for the IDs of the newest documents d in these places that fulfil a
// condition. $1 must be the tenant. joins can add rows to d for the condition.
func Newest(from []Source, joins, condition, most string) string {
	parts := make([]string, len(from))
	for i, s := range from {
		parts[i] = `SELECT x.id FROM ` + s.From + ` CROSS JOIN LATERAL (SELECT d.id FROM documents d ` + joins + `
			WHERE d.tenant_id = $1 AND ` + s.Match + ` AND ` + condition + ` ORDER BY d.id DESC LIMIT ` + most + `) x`
	}
	return `SELECT id FROM (` + strings.Join(parts, ` UNION `) + `) x ORDER BY id DESC LIMIT ` + most
}

// Rules is the condition of Where for the permission to see documents, in parts. The search
// index uses it to find the right documents; what it finds is checked again with Where.
type Rules struct {
	Denied, Allowed bool        // everywhere; Denied overrides everything
	NotIn, In       []uuid.UUID // departments; NotIn overrides everything
	Member          []uuid.UUID // departments of which internal documents count
	Owner           uuid.UUID
	Documents       []uuid.UUID // single ones: shared, or with a task
}

// mostSingle keeps the question to the index small. Only the newest documents count then.
const mostSingle = 20000

// Rules needs a scope for ViewDocuments.
func (s Scope) Rules(ctx context.Context, tx pgx.Tx, tenant uuid.UUID) (Rules, error) {
	r := Rules{Denied: s.denied, Allowed: s.allowed, NotIn: s.notIn, In: s.in, Member: s.member, Owner: s.user}
	if r.Denied || r.Allowed {
		return r, nil
	}
	rows, err := tx.Query(ctx, `SELECT s.document_id FROM document_shares s WHERE `+SharedWith("$1", "$2")+`
		UNION SELECT i.document_id `+hasTask("$1", "$2")+` ORDER BY 1 DESC LIMIT $3`, tenant, s.user, mostSingle)
	if err != nil {
		return r, err
	}
	r.Documents, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	return r, err
}

// InWorkflow locks a document and tells the state of its unfinished workflow: running,
// returned (to the author), or empty. While one is running, nobody changes the document;
// the lock keeps one from starting at the same moment.
func InWorkflow(ctx context.Context, tx pgx.Tx, tenant, document uuid.UUID) (state string, err error) {
	if _, err := tx.Exec(ctx, `SELECT FROM documents WHERE tenant_id = $1 AND id = $2 FOR UPDATE`, tenant, document); err != nil {
		return "", err
	}
	err = tx.QueryRow(ctx, `SELECT coalesce((SELECT state FROM workflow_instances WHERE tenant_id = $1 AND document_id = $2 AND ended_at IS NULL), '')`, tenant, document).Scan(&state)
	return state, err
}
