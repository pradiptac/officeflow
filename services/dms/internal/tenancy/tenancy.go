// Package tenancy finds out which tenant a request is for.
package tenancy

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
)

// Tenant is an active customer.
type Tenant struct {
	ID   uuid.UUID
	Slug string
	Name string
}

// Directory maps host names to tenants. A host name only selects a tenant. It gives
// no rights: the session must belong to the same tenant.
type Directory struct {
	db   *postgres.DB
	base *url.URL
}

// NewDirectory expects tenants one level below the base address.
func NewDirectory(db *postgres.DB, base *url.URL) *Directory { return &Directory{db, base} }

// URL returns the address of a tenant with the given path.
func URL(base *url.URL, slug, path string) string {
	return (&url.URL{Scheme: base.Scheme, Host: slug + "." + base.Host, Path: path}).String()
}

var errUnknown = &httpapi.Problem{Status: http.StatusNotFound, Code: "TENANT_NOT_FOUND", Message: "There is no organization at this address."}

// ForRequest returns the tenant of the host name.
func (d *Directory) ForRequest(r *http.Request) (Tenant, error) {
	slug, ok := strings.CutSuffix(strings.ToLower(r.Host), "."+d.base.Host)
	if !ok || slug == "" || strings.Contains(slug, ".") {
		return Tenant{}, errUnknown
	}
	id, name, err := d.db.FindActiveTenant(r.Context(), slug)
	if errors.Is(err, postgres.ErrNoTenant) {
		return Tenant{}, errUnknown
	}
	return Tenant{id, slug, name}, err
}

type ctxKey struct{}

// With stores the tenant in the context.
func With(ctx context.Context, t Tenant) context.Context { return context.WithValue(ctx, ctxKey{}, t) }

// From returns the tenant of the request. It panics if the route has no tenant,
// because continuing without one would be worse.
func From(ctx context.Context) Tenant { return ctx.Value(ctxKey{}).(Tenant) }
