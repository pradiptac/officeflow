// Package organization manages the people of a tenant: users, departments, groups and
// the roles they hold. Everybody in a tenant can see who works there; changes need a
// permission.
package organization

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/audit"
	"github.com/pradiptac/officeflow/services/dms/internal/identity"
	"github.com/pradiptac/officeflow/services/dms/internal/keycloak"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

// Service handles the organization of all tenants.
type Service struct {
	db        *postgres.DB
	base      *url.URL
	realmsURL string
	keys      *secret.Keys
	log       *slog.Logger
}

// New returns the service. realmsURL is the Keycloak address that ends in /realms.
func New(db *postgres.DB, base *url.URL, realmsURL string, keys *secret.Keys, log *slog.Logger) *Service {
	return &Service{db, base, realmsURL, keys, log}
}

func (s *Service) accounts(tenant tenancy.Tenant) *keycloak.Admin {
	return keycloak.NewAccounts(s.realmsURL, tenant.Slug, s.keys)
}

// Routes returns the endpoints of this package. All need a session.
func (s *Service) Routes() []httpapi.Route {
	return []httpapi.Route{
		{Pattern: "GET /api/v1/users", Handler: s.listUsers},
		{Pattern: "POST /api/v1/users/invitations", Handler: s.invite},
		{Pattern: "PATCH /api/v1/users/{id}", Handler: s.changeUser},

		{Pattern: "GET /api/v1/departments", Handler: s.listDepartments},
		{Pattern: "POST /api/v1/departments", Handler: s.createDepartment},
		{Pattern: "PATCH /api/v1/departments/{id}", Handler: s.changeDepartment},
		{Pattern: "DELETE /api/v1/departments/{id}", Handler: s.deleteDepartment},
		{Pattern: "POST /api/v1/departments/{id}/members", Handler: s.addDepartmentMember},
		{Pattern: "DELETE /api/v1/departments/{id}/members/{user}", Handler: s.removeDepartmentMember},

		{Pattern: "GET /api/v1/groups", Handler: s.listGroups},
		{Pattern: "POST /api/v1/groups", Handler: s.createGroup},
		{Pattern: "GET /api/v1/groups/{id}", Handler: s.getGroup},
		{Pattern: "PATCH /api/v1/groups/{id}", Handler: s.renameGroup},
		{Pattern: "DELETE /api/v1/groups/{id}", Handler: s.deleteGroup},
		{Pattern: "POST /api/v1/groups/{id}/members", Handler: s.addGroupMember},
		{Pattern: "DELETE /api/v1/groups/{id}/members/{user}", Handler: s.removeGroupMember},

		{Pattern: "GET /api/v1/roles", Handler: s.listRoles},
		{Pattern: "POST /api/v1/roles", Handler: s.createRole},
		{Pattern: "PUT /api/v1/roles/{id}", Handler: s.changeRole},
		{Pattern: "DELETE /api/v1/roles/{id}", Handler: s.deleteRole},
		{Pattern: "GET /api/v1/role-grants", Handler: s.listGrants},
		{Pattern: "POST /api/v1/role-grants", Handler: s.createGrant},
		{Pattern: "DELETE /api/v1/role-grants/{id}", Handler: s.deleteGrant},
	}
}

var (
	errForbidden = &httpapi.Problem{Status: http.StatusForbidden, Code: "FORBIDDEN", Message: "You do not have permission to do this."}
	errLastAdmin = &httpapi.Problem{Status: http.StatusConflict, Code: "LAST_ADMINISTRATOR", Message: "Nobody could manage permissions any more. Give another active user the administrator role first."}
	errNameTaken = &httpapi.Problem{Status: http.StatusConflict, Code: "NAME_TAKEN", Message: "This name is already in use."}
)

func conflict(code, message string) error {
	return &httpapi.Problem{Status: http.StatusConflict, Code: code, Message: message}
}

// call is one request inside its database transaction.
type call struct {
	context.Context
	pgx.Tx
	tenant uuid.UUID
	user   uuid.UUID
}

func (s *Service) read(r *http.Request, f func(call) error) error {
	ctx := r.Context()
	tenant, user := tenancy.From(ctx).ID, identity.From(ctx).UserID
	return s.db.InTenant(ctx, tenant, func(tx pgx.Tx) error { return f(call{ctx, tx, tenant, user}) })
}

// change runs f and keeps its result only if somebody can still manage the tenant.
// Changes of one tenant run one after the other, so that two of them, each fine on its
// own, cannot create a circle of departments or remove the last two administrators.
func (s *Service) change(r *http.Request, f func(call) error) error {
	return s.read(r, func(c call) error {
		if err := lock(c, c.Tx, c.tenant); err != nil {
			return err
		}
		if err := f(c); err != nil {
			return err
		}
		if ok, err := access.HasAdministrator(c, c.Tx, c.tenant); err != nil || !ok {
			return orElse(err, errLastAdmin)
		}
		return nil
	})
}

func lock(ctx context.Context, tx pgx.Tx, tenant uuid.UUID) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('organization ' || $1::text, 0))`, tenant.String())
	return err
}

func orElse(err, other error) error {
	if err != nil {
		return err
	}
	return other
}

// require ends the request unless the user has the permission for the whole tenant.
func (c call) require(permission string) error { return c.requireIn(permission, nil) }

// requireIn does the same for one department; nil means the whole tenant.
func (c call) requireIn(permission string, department *uuid.UUID) error {
	if ok, err := access.Can(c, c.Tx, c.tenant, c.user, permission, department); err != nil || !ok {
		return orElse(err, errForbidden)
	}
	return nil
}

func (c call) audit(action, kind string, id uuid.UUID, details map[string]any) error {
	return audit.Write(c, c.Tx, audit.Event{Tenant: c.tenant, Actor: audit.User(c.user), Action: action, ResourceType: kind, ResourceID: id.String(), Details: details})
}

// must runs a statement that has to reach exactly one row.
func (c call) must(sql string, args ...any) error {
	tag, err := c.Exec(c, sql, append([]any{c.tenant}, args...)...)
	if err == nil && tag.RowsAffected() == 0 {
		return httpapi.ErrNotFound
	}
	return err
}

// cleanName accepts what people call things and refuses invisible characters.
func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 200 || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return "", httpapi.Invalid("The name must have 1 to 200 visible characters.")
	}
	return name, nil
}

// page reads "limit" and "cursor". The cursor is the sort key of the last entry seen.
func page(r *http.Request) (limit int, after string, err error) {
	limit = 50
	if v := r.URL.Query().Get("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil || limit < 1 || limit > 200 {
			return 0, "", httpapi.Invalid("limit must be between 1 and 200.")
		}
	}
	b, err := base64.RawURLEncoding.DecodeString(r.URL.Query().Get("cursor"))
	if err != nil {
		return 0, "", httpapi.Invalid("cursor is not valid.")
	}
	return limit, string(b), nil
}

// cut removes the extra entry that was read to see whether there is another page.
func cut[T any](items []T, limit int, key func(T) string) (kept []T, next *string) {
	if len(items) <= limit {
		return items, nil
	}
	cursor := base64.RawURLEncoding.EncodeToString([]byte(key(items[limit-1])))
	return items[:limit], &cursor
}

// queryID reads an optional filter from the address.
func queryID(r *http.Request, name string) (*uuid.UUID, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return nil, nil
	}
	id, err := uuid.Parse(v)
	if err != nil {
		return nil, httpapi.Invalid(name + " must be an ID.")
	}
	return &id, nil
}

func noRows(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.ErrNotFound
	}
	return err
}

// memberProblem turns a reference to something unknown into an answer.
func memberProblem(err error, constraints ...string) error {
	for _, c := range constraints {
		if postgres.Violates(err, c) {
			return httpapi.ErrNotFound
		}
	}
	return err
}
