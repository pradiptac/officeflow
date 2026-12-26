// Package links lets people without an account load one document (ADR-029), or only look at its
// pages (ADR-030).
//
// A link holds a random token in the part of the address after "#", which browsers never send.
// The page behind it posts the token, and a password or a code if the link needs one, and gets
// a visit: a cookie that works for an hour and only for this link. Whether the link still works
// is decided again at every request, so it stops at once when somebody revokes it.
package links

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/audit"
	"github.com/pradiptac/officeflow/services/dms/internal/documents"
	"github.com/pradiptac/officeflow/services/dms/internal/files"
	"github.com/pradiptac/officeflow/services/dms/internal/identity"
	"github.com/pradiptac/officeflow/services/dms/internal/organization"
	"github.com/pradiptac/officeflow/services/dms/internal/pages"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/text"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

const (
	mostWorking = 50 // links of one document
	mostListed  = 200
	mostEmails  = 20
	mostDays    = 365
	mostLoads   = 10000
)

// Service answers requests of the people who make links, and of visitors.
type Service struct {
	db    *postgres.DB
	files *files.Service
	pages *pages.Service
	base  *url.URL
	keys  *secret.Keys
}

// New returns the service. keys are those that the worker knows too, because it sends the codes.
func New(db *postgres.DB, content *files.Service, pictures *pages.Service, base *url.URL, keys *secret.Keys) *Service {
	return &Service{db, content, pictures, base, keys}
}

// Routes returns the endpoints of this package. Visitors have no session.
func (s *Service) Routes() []httpapi.Route {
	return []httpapi.Route{
		{Pattern: "GET /api/v1/documents/{id}/external-links", Handler: s.list},
		{Pattern: "POST /api/v1/documents/{id}/external-links", Handler: s.create},
		{Pattern: "DELETE /api/v1/documents/{id}/external-links/{link}", Handler: s.revoke},
		{Pattern: "GET /api/v1/documents/{id}/external-links/{link}/visits", Handler: s.visits},
		{Pattern: "GET /api/v1/external-link-settings", Handler: s.getSettings},
		{Pattern: "PUT /api/v1/external-link-settings", Handler: s.setSettings},
		{Pattern: "POST /api/v1/external-links/open", Access: httpapi.Tenant, Handler: outsiders(s.open)},
		{Pattern: "POST /api/v1/external-links/codes", Access: httpapi.Tenant, Handler: outsiders(s.sendCode)},
		{Pattern: "GET /api/v1/external-links/visits/{visit}", Access: httpapi.Tenant, Handler: outsiders(s.visit)},
		{Pattern: "GET /api/v1/external-links/visits/{visit}/content", Access: httpapi.Tenant, Handler: outsiders(s.download)},
		{Pattern: "GET /api/v1/external-links/visits/{visit}/preview", Access: httpapi.Tenant, Handler: outsiders(s.preview)},
		{Pattern: "GET /api/v1/external-links/visits/{visit}/pages", Access: httpapi.Tenant, Handler: outsiders(s.askPages)},
		{Pattern: "GET /api/v1/external-links/visits/{visit}/pages/{page}", Access: httpapi.Tenant, Handler: outsiders(s.page)},
	}
}

func problem(status int, code, message string) *httpapi.Problem {
	return &httpapi.Problem{Status: status, Code: code, Message: message}
}

var (
	errForbidden = problem(http.StatusForbidden, "FORBIDDEN", "You do not have permission to do this.")
	errOff       = problem(http.StatusConflict, "LINKS_OFF", "Links for people outside are switched off in your organization.")
	errTooMany   = problem(http.StatusConflict, "TOO_MANY_LINKS", "This document has too many links. Revoke those that nobody needs.")
	errInTrash   = problem(http.StatusConflict, "DOCUMENT_IN_TRASH", "This document is in the trash. Restore it first.")
)

// call is one request inside its database transaction. Visitors have no user.
type call struct {
	context.Context
	pgx.Tx
	tenant, user uuid.UUID
}

func (s *Service) in(r *http.Request, f func(call) error) error {
	ctx := r.Context()
	tenant, user := tenancy.From(ctx).ID, identity.From(ctx).UserID
	return s.db.InTenant(ctx, tenant, func(tx pgx.Tx) error { return f(call{ctx, tx, tenant, user}) })
}

func (c call) audit(action string, document uuid.UUID, denied bool, details map[string]any) error {
	by := audit.Visitor
	if c.user != uuid.Nil() {
		by = audit.User(c.user)
	}
	return audit.Write(c, c.Tx, audit.Event{Tenant: c.tenant, Actor: by, Action: action, ResourceType: "document", ResourceID: document.String(), Denied: denied, Details: details})
}

// Settings say what a tenant allows.
type Settings struct {
	Enabled   bool `json:"enabled"`
	MaxDays   int  `json:"max_days"`
	Protected bool `json:"protected"` // new links need a password or email addresses
}

func (c call) settings() (s Settings, err error) {
	return s, c.QueryRow(c, `SELECT coalesce(s.enabled, true), coalesce(s.max_days, 30), coalesce(s.protected, false)
		FROM tenants t LEFT JOIN external_link_settings s ON s.tenant_id = t.id WHERE t.id = $1`, c.tenant).Scan(&s.Enabled, &s.MaxDays, &s.Protected)
}

func (c call) maySet() error {
	ok, err := access.Can(c, c.Tx, c.tenant, c.user, access.ManageSettings, nil)
	if err == nil && !ok {
		err = errForbidden
	}
	return err
}

func (s *Service) getSettings(w http.ResponseWriter, r *http.Request) error {
	var out Settings
	if err := s.in(r, func(c call) (err error) {
		if err = c.maySet(); err == nil {
			out, err = c.settings()
		}
		return err
	}); err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (s *Service) setSettings(w http.ResponseWriter, r *http.Request) error {
	var in Settings
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	if in.MaxDays < 1 || in.MaxDays > mostDays {
		return httpapi.Invalid(fmt.Sprintf("Links can work for 1 to %d days.", mostDays))
	}
	if err := s.in(r, func(c call) error {
		if err := c.maySet(); err != nil {
			return err
		}
		if _, err := c.Exec(c, `INSERT INTO external_link_settings (tenant_id, enabled, max_days, protected) VALUES ($1, $2, $3, $4)
			ON CONFLICT (tenant_id) DO UPDATE SET enabled = excluded.enabled, max_days = excluded.max_days, protected = excluded.protected, updated_at = now()`,
			c.tenant, in.Enabled, in.MaxDays, in.Protected); err != nil {
			return err
		}
		return audit.Write(c, c.Tx, audit.Event{Tenant: c.tenant, Actor: audit.User(c.user), Action: "external_link_settings.changed", ResourceType: "tenant", ResourceID: c.tenant.String(),
			Details: map[string]any{"enabled": in.Enabled, "max_days": in.MaxDays, "protected": in.Protected}})
	}); err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, in)
	return nil
}

type person struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// Link is what people see who manage the document. The address is only known when it is made.
type Link struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	Version     *int       `json:"version"` // null: always the newest one
	Password    bool       `json:"password"`
	Emails      []string   `json:"emails"`
	CanDownload bool       `json:"can_download"` // false: only the pages as pictures
	ExpiresAt   time.Time  `json:"expires_at"`
	MaxLoads    *int       `json:"max_loads"`
	Loads       int        `json:"loads"`
	Visits      int        `json:"visits"`
	LastVisit   *time.Time `json:"last_visit"`
	CreatedBy   person     `json:"created_by"`
	CreatedAt   time.Time  `json:"created_at"`
	// Why it does not work, or empty: revoked, expired, used_up, off, creator, trash or confidential.
	Problem string `json:"problem"`

	document  uuid.UUID
	revokedAt *time.Time
	password  []byte
}

const linkColumns = `l.id, l.name, l.version, l.password, l.emails, l.can_download, l.expires_at, l.max_loads, l.loads, l.created_by, coalesce(nullif(u.display_name, ''), u.email), l.created_at, l.document_id, l.revoked_at`

const linkJoins = `external_links l JOIN users u ON u.tenant_id = l.tenant_id AND u.id = l.created_by`

func (l *Link) fields() []any {
	return []any{&l.ID, &l.Name, &l.Version, &l.password, &l.Emails, &l.CanDownload, &l.ExpiresAt, &l.MaxLoads, &l.Loads, &l.CreatedBy.ID, &l.CreatedBy.Name, &l.CreatedAt, &l.document, &l.revokedAt}
}

// mayMake tells whether a person can make links to a document now.
func (c call) mayMake(user uuid.UUID, d documents.Document) (bool, error) {
	if !d.CanManage {
		return false, nil
	}
	var department *uuid.UUID
	if d.Department != nil {
		department = &d.Department.ID
	}
	return access.Can(c, c.Tx, c.tenant, user, access.ShareOutside, department)
}

// check tells why a link does not work, or returns an empty text and the document. A link is
// worth as much as the rights of the person who made it.
func (c call) check(l Link, s Settings) (string, documents.Document, error) {
	var none documents.Document
	switch {
	case l.revokedAt != nil:
		return "revoked", none, nil
	case !l.ExpiresAt.After(time.Now()):
		return "expired", none, nil
	case !s.Enabled:
		return "off", none, nil
	}
	var active bool
	if err := c.QueryRow(c, `SELECT status <> 'disabled' FROM users WHERE tenant_id = $1 AND id = $2`, c.tenant, l.CreatedBy.ID).Scan(&active); err != nil || !active {
		return "creator", none, err
	}
	d, err := documents.Visible(c, c.Tx, c.tenant, l.CreatedBy.ID, l.document)
	if errors.Is(err, httpapi.ErrNotFound) {
		return "creator", none, nil
	}
	if err != nil {
		return "", none, err
	}
	if ok, err := c.mayMake(l.CreatedBy.ID, d); err != nil || !ok {
		return "creator", none, err
	}
	switch {
	case d.DeletedAt != nil:
		return "trash", none, nil
	case d.Classification != "internal" && len(l.Emails) == 0:
		return "confidential", none, nil
	}
	return "", d, nil
}

// managed returns a document whose links the user may see and revoke.
func (c call) managed(r *http.Request) (documents.Document, error) {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return documents.Document{}, err
	}
	d, err := documents.Visible(c, c.Tx, c.tenant, c.user, id)
	if err == nil && !d.CanManage {
		err = errForbidden
	}
	return d, err
}

func (s *Service) list(w http.ResponseWriter, r *http.Request) error {
	out := struct {
		Links     []Link   `json:"links"`
		CanCreate bool     `json:"can_create"`
		Settings  Settings `json:"settings"`
	}{}
	err := s.in(r, func(c call) error {
		d, err := c.managed(r)
		if err != nil {
			return err
		}
		if out.Settings, err = c.settings(); err != nil {
			return err
		}
		if out.CanCreate, err = c.mayMake(c.user, d); err != nil {
			return err
		}
		out.CanCreate = out.CanCreate && out.Settings.Enabled && d.DeletedAt == nil
		rows, err := c.Query(c, `SELECT `+linkColumns+`, v.count, v.last FROM `+linkJoins+`
			CROSS JOIN LATERAL (SELECT count(*), max(last_at) AS last FROM external_link_visits WHERE tenant_id = l.tenant_id AND link_id = l.id) v
			WHERE l.tenant_id = $1 AND l.document_id = $2 ORDER BY l.id DESC LIMIT $3`, c.tenant, d.ID, mostListed)
		if err != nil {
			return err
		}
		out.Links, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (l Link, err error) {
			return l, row.Scan(append(l.fields(), &l.Visits, &l.LastVisit)...)
		})
		if err != nil {
			return err
		}
		for i := range out.Links {
			l := &out.Links[i]
			l.Password = l.password != nil
			if l.Problem, _, err = c.check(*l, out.Settings); err != nil {
				return err
			}
			if l.Problem == "" && l.MaxLoads != nil && l.Loads >= *l.MaxLoads {
				l.Problem = "used_up"
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, out)
	return nil
}

type wanted struct {
	Name        string    `json:"name"`
	Newest      bool      `json:"newest"` // follow new versions
	Password    string    `json:"password"`
	Emails      []string  `json:"emails"`
	CanDownload *bool     `json:"can_download"` // missing: true
	ExpiresAt   time.Time `json:"expires_at"`
	MaxLoads    *int      `json:"max_loads"`
}

func (in *wanted) clean() error {
	var ok bool
	if in.Name, ok = text.Line(in.Name, 200); !ok {
		return httpapi.Invalid("The note can have up to 200 visible characters.")
	}
	if in.Password != "" && !goodPassword(in.Password) {
		return httpapi.Invalid(fmt.Sprintf("The password needs %d to %d characters.", shortestPassword, longestPassword))
	}
	if in.Password != "" && len(in.Emails) > 0 {
		return httpapi.Invalid("Choose either a password or email addresses.")
	}
	if len(in.Emails) > mostEmails {
		return httpapi.Invalid(fmt.Sprintf("A link can have up to %d email addresses.", mostEmails))
	}
	for i, e := range in.Emails {
		clean, err := organization.CleanEmail(e)
		if err != nil {
			return err
		}
		in.Emails[i] = clean
	}
	slices.Sort(in.Emails)
	in.Emails = slices.Compact(in.Emails)
	if in.Emails == nil {
		in.Emails = []string{}
	}
	if !in.ExpiresAt.After(time.Now()) {
		return httpapi.Invalid("expires_at must be in the future.")
	}
	if in.MaxLoads != nil && (*in.MaxLoads < 1 || *in.MaxLoads > mostLoads) {
		return httpapi.Invalid(fmt.Sprintf("max_loads must be from 1 to %d.", mostLoads))
	}
	return nil
}

func (s *Service) create(w http.ResponseWriter, r *http.Request) error {
	var in wanted
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	if err := in.clean(); err != nil {
		return err
	}
	var password []byte
	if in.Password != "" {
		var err error
		if password, err = storePassword(in.Password); err != nil {
			return err
		}
	}
	download := in.CanDownload == nil || *in.CanDownload
	id, token := uuid.NewV7(), newToken()
	err := s.in(r, func(c call) error { //nolint:contextcheck // call carries the context
		d, err := c.managed(r)
		if err != nil {
			return err
		}
		if ok, err := c.mayMake(c.user, d); err != nil {
			return err
		} else if !ok {
			return errForbidden
		}
		if d.DeletedAt != nil {
			return errInTrash
		}
		allowed, err := c.settings()
		if err != nil {
			return err
		}
		switch {
		case !allowed.Enabled:
			return errOff
		// One day more, so that "in 30 days" can mean the end of that day everywhere.
		case in.ExpiresAt.After(time.Now().AddDate(0, 0, allowed.MaxDays+1)):
			return httpapi.Invalid(fmt.Sprintf("Links can work for up to %d days.", allowed.MaxDays))
		case d.Classification != "internal" && len(in.Emails) == 0:
			return httpapi.Invalid("This document is confidential. Name the email addresses of the people who may open it.")
		case allowed.Protected && password == nil && len(in.Emails) == 0:
			return httpapi.Invalid("Your organization wants a password or email addresses for every link.")
		case !download && !d.Version.Pages:
			return httpapi.Invalid("This type of file cannot be shown as pages. A link to it must allow the download.")
		}
		// One after the other, so that the limit holds.
		if _, err := c.Exec(c, `SELECT FROM documents WHERE tenant_id = $1 AND id = $2 FOR NO KEY UPDATE`, c.tenant, d.ID); err != nil {
			return err
		}
		var count int
		if err := c.QueryRow(c, `SELECT count(*) FROM external_links WHERE tenant_id = $1 AND document_id = $2 AND revoked_at IS NULL AND expires_at > now()`, c.tenant, d.ID).Scan(&count); err != nil {
			return err
		}
		if count >= mostWorking {
			return errTooMany
		}
		version := &d.Version.Number
		if in.Newest {
			version = nil
		}
		if _, err := c.Exec(c, `INSERT INTO external_links (id, tenant_id, document_id, version, name, token_hash, password, emails, expires_at, max_loads, created_by, can_download) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
			id, c.tenant, d.ID, version, in.Name, hash(token), password, in.Emails, in.ExpiresAt, in.MaxLoads, c.user, download); err != nil {
			return err
		}
		return c.audit("external_link.created", d.ID, false, map[string]any{"link_id": id, "version": version, "password": password != nil, "emails": in.Emails,
			"can_download": download, "expires_at": in.ExpiresAt, "max_loads": in.MaxLoads})
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusCreated, map[string]any{"id": id, "url": tenancy.URL(s.base, tenancy.From(r.Context()).Slug, "/link") + "#" + token})
	return nil
}

func (s *Service) revoke(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "link")
	if err != nil {
		return err
	}
	if err := s.in(r, func(c call) error {
		d, err := c.managed(r)
		if err != nil {
			return err
		}
		tag, err := c.Exec(c, `UPDATE external_links SET revoked_at = now(), revoked_by = $4 WHERE tenant_id = $1 AND document_id = $2 AND id = $3 AND revoked_at IS NULL`, c.tenant, d.ID, id, c.user)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpapi.ErrNotFound
		}
		return c.audit("external_link.revoked", d.ID, false, map[string]any{"link_id": id})
	}); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// Visit is one entry of the access log.
type Visit struct {
	ID        uuid.UUID `json:"id"`
	Code      string    `json:"code"`  // stands on the pages if there is no email
	Email     string    `json:"email"` // confirmed with a code, or empty
	CreatedAt time.Time `json:"created_at"`
	LastAt    time.Time `json:"last_at"`
	Views     int       `json:"views"`
	Downloads int       `json:"downloads"`
}

func (s *Service) visits(w http.ResponseWriter, r *http.Request) error {
	limit, after, err := httpapi.Page(r)
	if err != nil {
		return err
	}
	var last *uuid.UUID
	if after != "" {
		id, err := uuid.Parse(after)
		if err != nil {
			return httpapi.Invalid("cursor is not valid.")
		}
		last = &id
	}
	link, err := httpapi.PathID(r, "link")
	if err != nil {
		return err
	}
	var visits []Visit
	if err := s.in(r, func(c call) error {
		d, err := c.managed(r)
		if err != nil {
			return err
		}
		var exists bool
		if err := c.QueryRow(c, `SELECT EXISTS (SELECT FROM external_links WHERE tenant_id = $1 AND document_id = $2 AND id = $3)`, c.tenant, d.ID, link).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return httpapi.ErrNotFound
		}
		rows, err := c.Query(c, `SELECT id, email, created_at, last_at, views, downloads FROM external_link_visits
			WHERE tenant_id = $1 AND link_id = $2 AND ($3::uuid IS NULL OR id < $3) ORDER BY id DESC LIMIT $4`, c.tenant, link, last, limit+1)
		if err != nil {
			return err
		}
		visits, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (v Visit, err error) {
			err = row.Scan(&v.ID, &v.Email, &v.CreatedAt, &v.LastAt, &v.Views, &v.Downloads)
			v.Code = visitCode(v.ID)
			return v, err
		})
		return err
	}); err != nil {
		return err
	}
	visits, next := httpapi.Cut(visits, limit, func(v Visit) string { return v.ID.String() })
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"visits": visits, "next_cursor": next})
	return nil
}

// visitCode is short enough to be typed from a picture. The end of the ID is random.
func visitCode(id uuid.UUID) string { s := id.String(); return strings.ToUpper(s[len(s)-8:]) }

func newToken() string { return rand.Text() + rand.Text() } // more than 256 bits

func hash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// outsiders counts those who are not let in. Many of them mean that somebody guesses.
func outsiders(h httpapi.Handler) httpapi.Handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		err := h(w, r)
		if errors.Is(err, errNoLink) || errors.Is(err, errPassword) || errors.Is(err, errCode) || errors.Is(err, errTooOften) {
			measure.RefusedLink()
		}
		return err
	}
}
