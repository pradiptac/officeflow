// Package documents is the register of documents: what a stored file is, who is
// responsible for it, its number and its versions (ADR-019). Package access decides who
// sees a document; package files keeps the content.
package documents

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/audit"
	"github.com/pradiptac/officeflow/services/dms/internal/files"
	"github.com/pradiptac/officeflow/services/dms/internal/folders"
	"github.com/pradiptac/officeflow/services/dms/internal/identity"
	"github.com/pradiptac/officeflow/services/dms/internal/pages"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/text"
	"github.com/pradiptac/officeflow/services/dms/internal/retention"
	"github.com/pradiptac/officeflow/services/dms/internal/tags"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

// Service answers requests about documents.
type Service struct {
	db    *postgres.DB
	files *files.Service
	pages *pages.Service
}

// New returns the service.
func New(db *postgres.DB, content *files.Service, pictures *pages.Service) *Service {
	return &Service{db, content, pictures}
}

// Routes returns the endpoints of this package. All need a session.
func (s *Service) Routes() []httpapi.Route {
	return []httpapi.Route{
		{Pattern: "GET /api/v1/documents", Handler: s.list},
		{Pattern: "POST /api/v1/documents", Handler: s.create},
		{Pattern: "POST /api/v1/documents/move", Handler: s.moveAll},
		{Pattern: "GET /api/v1/documents/{id}", Handler: s.get},
		{Pattern: "PATCH /api/v1/documents/{id}", Handler: s.change},
		{Pattern: "DELETE /api/v1/documents/{id}", Handler: s.trash},
		{Pattern: "POST /api/v1/documents/{id}/restore", Handler: s.restore},
		{Pattern: "POST /api/v1/documents/{id}/archive", Handler: s.archive},
		{Pattern: "DELETE /api/v1/documents/{id}/archive", Handler: s.unarchive},
		{Pattern: "PUT /api/v1/documents/{id}/retention-policy", Handler: s.setRetention},
		{Pattern: "GET /api/v1/documents/{id}/legal-holds", Handler: s.listDocumentHolds},
		{Pattern: "POST /api/v1/documents/{id}/legal-holds", Handler: s.addHold},
		{Pattern: "DELETE /api/v1/documents/{id}/legal-holds/{hold}", Handler: s.endHold},
		{Pattern: "GET /api/v1/documents/{id}/content", Handler: s.download},
		{Pattern: "GET /api/v1/documents/{id}/versions", Handler: s.listVersions},
		{Pattern: "POST /api/v1/documents/{id}/versions", Handler: s.addVersion},
		{Pattern: "GET /api/v1/documents/{id}/versions/{number}/content", Handler: s.download},
		{Pattern: "GET /api/v1/documents/{id}/versions/{number}/preview", Handler: s.preview},
		{Pattern: "GET /api/v1/documents/{id}/versions/{number}/pages", Handler: s.askPages},
		{Pattern: "GET /api/v1/documents/{id}/versions/{number}/pages/{page}", Handler: s.page},
		{Pattern: "GET /api/v1/documents/{id}/shares", Handler: s.listShares},
		{Pattern: "POST /api/v1/documents/{id}/shares", Handler: s.share},
		{Pattern: "DELETE /api/v1/documents/{id}/shares/{share}", Handler: s.unshare},
		{Pattern: "GET /api/v1/documents/{id}/comments", Handler: s.listComments},
		{Pattern: "POST /api/v1/documents/{id}/comments", Handler: s.addComment},
		{Pattern: "DELETE /api/v1/documents/{id}/comments/{comment}", Handler: s.removeComment},
		{Pattern: "GET /api/v1/document-settings", Handler: s.getSettings},
		{Pattern: "PUT /api/v1/document-settings", Handler: s.setSettings},
	}
}

func problem(status int, code, message string) *httpapi.Problem {
	return &httpapi.Problem{Status: status, Code: code, Message: message}
}

var (
	errForbidden     = problem(http.StatusForbidden, "FORBIDDEN", "You do not have permission to do this.")
	errInTrash       = problem(http.StatusConflict, "DOCUMENT_IN_TRASH", "This document is in the trash. Restore it first.")
	errChanged       = problem(http.StatusConflict, "CHANGED_MEANWHILE", "Somebody else has changed this document. Load it again.")
	errTooManyShares = problem(http.StatusConflict, "TOO_MANY_SHARES", "This document is shared with too many people. Use a group instead.")
	errInWorkflow    = problem(http.StatusConflict, "IN_WORKFLOW", "A workflow is running for this document. It can be changed when the workflow has ended or sends it back.")
	errNoPreview     = problem(http.StatusUnsupportedMediaType, "NO_PREVIEW", "This type of file can only be downloaded.")
	errOnlyLook      = problem(http.StatusForbidden, "DOWNLOAD_NOT_ALLOWED", "This document is only shared with you for reading here.")
	errUploadEnded   = problem(http.StatusConflict, "UPLOAD_NOT_USABLE", "This upload was refused or not finished. Upload the file again.")
)

// call is one request inside its database transaction.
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

func (c call) audit(action string, id uuid.UUID, details map[string]any) error {
	return audit.Write(c, c.Tx, audit.Event{Tenant: c.tenant, Actor: audit.User(c.user), Action: action, ResourceType: "document", ResourceID: id.String(), Details: details})
}

type person struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"` // email address before the first login
}

type destruction struct {
	RequestedAt time.Time  `json:"requested_at"`
	DueAt       *time.Time `json:"due_at"` // null: nobody has approved it yet
}

// Document is what a person sees in lists and on the page of a document.
type Document struct {
	ID             uuid.UUID          `json:"id"`
	Number         string             `json:"number"`
	Title          string             `json:"title"`
	Description    string             `json:"description"`
	Classification string             `json:"classification"`
	Department     *named             `json:"department"`
	Folder         *named             `json:"folder"` // null also if the user may not see the folders there
	Owner          person             `json:"owner"`
	CreatedAt      time.Time          `json:"created_at"`
	UpdatedAt      time.Time          `json:"updated_at"`
	DeletedAt      *time.Time         `json:"deleted_at"`
	ArchivedAt     *time.Time         `json:"archived_at"`
	LegalHold      bool               `json:"legal_hold"` // why, is only for people who manage holds
	Retention      *retention.Keeping `json:"retention"`
	Destruction    *destruction       `json:"destruction"` // somebody has asked for it
	Revision       int                `json:"revision"`
	Version        Version            `json:"version"` // the current one
	Template       *template          `json:"template"`
	Tags           []named            `json:"tags"`
	Workflow       *workflow          `json:"workflow"` // the newest one
	// Only for a single document. References are the names of what the fields point to;
	// one is missing if it no longer exists or if the user may not see that document.
	Fields     map[string]any       `json:"fields,omitempty"`
	References map[uuid.UUID]string `json:"references,omitempty"`
	// For the website, to show only what works. Every request is checked again.
	CanDownload     bool `json:"can_download"` // false: only the pages as pictures
	CanComment      bool `json:"can_comment"`
	CanEdit         bool `json:"can_edit"`
	CanManage       bool `json:"can_manage"`
	CanSetRetention bool `json:"can_set_retention"`
}

type named struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// workflow is the short form; package workflows has the rest.
type workflow struct {
	ID              uuid.UUID `json:"id"`
	Name            string    `json:"name"`
	State           string    `json:"state"`
	DocumentVersion int       `json:"document_version"` // the version it was about
}

// Version is one state of the content.
type Version struct {
	Number    int       `json:"number"`
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	MediaType string    `json:"media_type"`
	Preview   string    `json:"preview"` // how a page can show it: image, pdf, text or empty
	Pages     bool      `json:"pages"`   // whether there can be pictures of its pages
	SHA256    string    `json:"sha256"`
	Text      fileText  `json:"text"`
	Comment   string    `json:"comment"`
	CreatedBy person    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

// fileText tells whether the search knows the text of a file. The text itself is not for the API.
type fileText struct {
	State      string `json:"state"` // waiting, read, nothing or failed
	Problem    string `json:"problem"`
	Incomplete bool   `json:"incomplete"`
}

const versionColumns = `v.number, v.name, f.size, f.media_type, encode(f.sha256, 'hex'), coalesce(x.state, 'waiting'), coalesce(x.problem, ''), coalesce(x.incomplete, false), v.comment, v.created_by, coalesce(nullif(a.display_name, ''), a.email), v.created_at`

const versionJoins = `JOIN files f ON f.tenant_id = v.tenant_id AND f.id = v.file_id
	LEFT JOIN file_texts x ON x.tenant_id = v.tenant_id AND x.file_id = v.file_id
	JOIN users a ON a.tenant_id = v.tenant_id AND a.id = v.created_by`

func (v *Version) fields() []any {
	return []any{&v.Number, &v.Name, &v.Size, &v.MediaType, &v.SHA256, &v.Text.State, &v.Text.Problem, &v.Text.Incomplete, &v.Comment, &v.CreatedBy.ID, &v.CreatedBy.Name, &v.CreatedAt}
}

// find reads documents. Only those come back that the user may see; in the trash only
// those that they may restore. filter may use the arguments $1 (tenant) and those in args.
func (c call) find(filter string, args ...any) ([]Document, error) {
	args = append([]any{c.tenant}, args...)
	scopes, err := access.Scopes(c, c.Tx, c.tenant, c.user, access.ViewDocuments, access.EditDocuments, access.ManageDocuments, access.ManageRetention)
	if err != nil {
		return nil, err
	}
	may, download, comment := map[string]string{}, "", ""
	for _, permission := range []string{access.ViewDocuments, access.EditDocuments, access.ManageDocuments} {
		scope := scopes[permission]
		may[permission] = scope.Where(&args)
		if permission == access.ViewDocuments {
			download, comment = scope.WhereDownload(&args), scope.WhereComment(&args)
		}
	}
	manage := may[access.ManageDocuments]
	keep := scopes[access.ManageRetention].Granted(&args)
	inFolder := scopes[access.ViewDocuments].WhereFolder(&args)
	rows, err := c.Query(c, `
		SELECT d.id, d.number, d.title, d.description, d.classification, d.department_id, p.name, fd.id, fd.name, d.owner_id, coalesce(nullif(o.display_name, ''), o.email),
			d.created_at, d.updated_at, d.deleted_at, d.revision, `+download+`, `+comment+`, `+may[access.EditDocuments]+`, `+manage+`,
			d.archived_at, `+retention.Held+`, `+retention.Column+`, `+keep+`,
			(SELECT json_build_object('requested_at', q.requested_at, 'due_at', q.due_at) FROM destruction_items i JOIN destruction_requests q ON q.tenant_id = i.tenant_id AND q.id = i.request_id
				WHERE i.tenant_id = d.tenant_id AND i.document_id = d.id AND i.state = 'waiting'),
			d.template_id, t.name, d.template_version, t.current_version, d.fields,
			(SELECT coalesce(json_agg(json_build_object('id', x.tag_id, 'name', n.name) ORDER BY lower(n.name)), '[]') FROM document_tags x
				JOIN tag_names n ON n.tenant_id = x.tenant_id AND n.tag_id = x.tag_id AND n.main WHERE x.tenant_id = d.tenant_id AND x.document_id = d.id),
			(SELECT json_build_object('id', i.id, 'name', w.name, 'state', i.state, 'document_version', i.document_version) FROM workflow_instances i
				JOIN workflow_templates w ON w.tenant_id = i.tenant_id AND w.id = i.template_id WHERE i.tenant_id = d.tenant_id AND i.document_id = d.id ORDER BY i.id DESC LIMIT 1),
			`+versionColumns+`
		FROM documents d
		JOIN users o ON o.tenant_id = d.tenant_id AND o.id = d.owner_id
		LEFT JOIN departments p ON p.tenant_id = d.tenant_id AND p.id = d.department_id
		LEFT JOIN folders fd ON fd.tenant_id = d.tenant_id AND fd.id = d.folder_id AND `+inFolder+`
		LEFT JOIN document_templates t ON t.tenant_id = d.tenant_id AND t.id = d.template_id
		JOIN document_versions v ON v.tenant_id = d.tenant_id AND v.document_id = d.id AND v.number = d.current_version
		`+versionJoins+`
		`+retention.Joins+`
		WHERE d.tenant_id = $1 AND `+may[access.ViewDocuments]+` AND (d.deleted_at IS NULL OR `+manage+`) AND `+filter, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (d Document, err error) {
		var dep, folder, kind *uuid.UUID
		var name, folderName, kindName *string
		var version, latest *int
		err = row.Scan(append([]any{&d.ID, &d.Number, &d.Title, &d.Description, &d.Classification, &dep, &name, &folder, &folderName, &d.Owner.ID, &d.Owner.Name,
			&d.CreatedAt, &d.UpdatedAt, &d.DeletedAt, &d.Revision, &d.CanDownload, &d.CanComment, &d.CanEdit, &d.CanManage,
			&d.ArchivedAt, &d.LegalHold, &d.Retention, &d.CanSetRetention, &d.Destruction,
			&kind, &kindName, &version, &latest, &d.Fields, &d.Tags, &d.Workflow}, d.Version.fields()...)...)
		d.CanDownload = d.CanDownload || d.CanEdit || d.CanManage // they could replace or share it
		d.CanComment = d.CanComment || d.CanEdit || d.CanManage
		d.Version.shown()
		if dep != nil {
			d.Department = &named{*dep, *name}
		}
		if folder != nil {
			d.Folder = &named{*folder, *folderName}
		}
		if kind != nil {
			d.Template = &template{ID: *kind, Name: *kindName, Version: *version, Latest: *latest}
		}
		return d, err
	})
}

// Visible returns a document if the user may see it, otherwise httpapi.ErrNotFound.
func Visible(ctx context.Context, tx pgx.Tx, tenant, user, id uuid.UUID) (d Document, err error) {
	found, err := call{ctx, tx, tenant, user}.find(`d.id = $2`, id) //nolint:contextcheck // a call is a context
	if err != nil {
		return d, err
	}
	if len(found) == 0 {
		return d, httpapi.ErrNotFound
	}
	return found[0], nil
}

// All returns those of the documents that the user can see, also in the trash.
func All(ctx context.Context, tx pgx.Tx, tenant, user uuid.UUID, ids []uuid.UUID) ([]Document, error) {
	return call{ctx, tx, tenant, user}.find(`d.id = ANY ($2)`, ids) //nolint:contextcheck // a call is a context
}

// Among returns those of the documents that the user may see and that are not in the trash.
func Among(ctx context.Context, tx pgx.Tx, tenant, user uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]Document, error) {
	found, err := call{ctx, tx, tenant, user}.find(`d.id = ANY ($2) AND d.deleted_at IS NULL`, ids) //nolint:contextcheck // a call is a context
	out := make(map[uuid.UUID]Document, len(found))
	for _, d := range found {
		d.Fields = nil
		out[d.ID] = d
	}
	return out, err
}

// document returns one that the user may see. For others the answer is the same as for an
// ID that does not exist.
func (c call) document(r *http.Request) (d Document, err error) {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return d, err
	}
	return Visible(c, c.Tx, c.tenant, c.user, id)
}

// usable is document for everything that makes no sense in the trash.
func (c call) usable(r *http.Request) (Document, error) {
	d, err := c.document(r)
	if err == nil && d.DeletedAt != nil {
		err = errInTrash
	}
	return d, err
}

func (s *Service) list(w http.ResponseWriter, r *http.Request) error {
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
	nowhere := r.URL.Query().Get("department") == "none"
	var department *uuid.UUID
	if !nowhere {
		if department, err = httpapi.QueryID(r, "department"); err != nil {
			return err
		}
	}
	q := r.URL.Query()
	var folder *uuid.UUID
	loose := q.Get("folder") == "none"
	if !loose {
		if folder, err = httpapi.QueryID(r, "folder"); err != nil {
			return err
		}
	}
	deleted := `NULL`
	switch q.Get("trash") {
	case "", "false":
	case "true":
		deleted = `NOT NULL`
	default:
		return httpapi.Invalid("trash must be true or false.")
	}
	hold, err := httpapi.QueryID(r, "hold")
	if err != nil {
		return err
	}
	only := `true`
	if loose {
		only = `d.folder_id IS NULL`
	}
	if nowhere {
		only += ` AND d.department_id IS NULL`
	}
	if hold != nil { // also in the trash
		deleted = `NOT DISTINCT FROM d.deleted_at`
	}
	policy, err := httpapi.QueryID(r, "retention_policy")
	if err != nil {
		return err
	}
	switch q.Get("retention") {
	case "":
	case "over":
		only += ` AND ` + retention.Over
	case "ending":
		only += ` AND ` + retention.Ending
	default:
		return httpapi.Invalid("retention must be over or ending.")
	}
	var few []string // queries for IDs, if only few documents can fit
	if hold != nil {
		few = append(few, `SELECT document_id AS id FROM legal_hold_documents WHERE tenant_id = $1 AND hold_id = $10 AND removed_at IS NULL`)
	}
	destroy := false
	switch q.Get("destruction") {
	case "":
	case "possible": // now, if somebody asks for it and another person approves
		destroy, deleted = true, `NOT DISTINCT FROM d.deleted_at`
		// CASE keeps the order. Otherwise PostgreSQL asks the function, which is slow, about every document.
		only += ` AND CASE WHEN ` + retention.Over + ` OR y.id IS NULL AND d.deleted_at IS NOT NULL THEN destruction_problem(d.id) = '' ELSE false END
			AND NOT EXISTS (SELECT FROM destruction_items i WHERE i.tenant_id = d.tenant_id AND i.document_id = d.id AND i.state = 'waiting')`
	case "planned": // approved
		deleted = `NOT DISTINCT FROM d.deleted_at`
		few = append(few, `SELECT DISTINCT i.document_id AS id FROM destruction_items i JOIN destruction_requests q ON q.tenant_id = i.tenant_id AND q.id = i.request_id
			WHERE i.tenant_id = $1 AND i.state = 'waiting' AND q.state = 'approved'`)
	default:
		return httpapi.Invalid("destruction must be possible or planned.")
	}
	switch q.Get("archive") {
	case "", "false":
	case "true":
		only += ` AND d.archived_at IS NOT NULL`
	default:
		return httpapi.Invalid("archive must be true or false.")
	}
	template, err := httpapi.QueryID(r, "template")
	if err != nil {
		return err
	}
	tag, err := httpapi.QueryID(r, "tag")
	if err != nil {
		return err
	}
	switch q.Get("shared") {
	case "":
	case "with_me":
		only += ` AND d.owner_id <> $7`
		few = append(few, `SELECT DISTINCT s.document_id AS id FROM document_shares s WHERE `+access.SharedWith("$1", "$7"))
	case "by_me":
		few = append(few, `SELECT DISTINCT s.document_id AS id FROM document_shares s WHERE s.tenant_id = $1 AND s.created_by = $7 AND `+access.ShareCounts)
	case "outside": // only for those who can also revoke the links
		few = append(few, `SELECT DISTINCT l.document_id AS id FROM external_links l WHERE l.tenant_id = $1 AND l.revoked_at IS NULL AND l.expires_at > now()`)
	default:
		return httpapi.Invalid("shared must be with_me, by_me or outside.")
	}
	var owner *uuid.UUID
	switch q.Get("owner") {
	case "":
	case "me":
		me := identity.From(r.Context()).UserID
		owner = &me
	default:
		return httpapi.Invalid("owner must be me.")
	}
	found, next := []Document{}, (*string)(nil)
	err = s.in(r, func(c call) error { //nolint:contextcheck // call carries the context
		args := []any{c.tenant, last, department, owner, strings.TrimSpace(q.Get("q")), limit + 1, c.user, template, tag, hold, policy, folder}
		scopes, err := access.Scopes(c, c.Tx, c.tenant, c.user, access.ViewDocuments, access.ManageDocuments)
		if err != nil {
			return err
		}
		view, manage := scopes[access.ViewDocuments], scopes[access.ManageDocuments]
		if hold != nil {
			if err := c.allowed(access.Can(c, c.Tx, c.tenant, c.user, access.ManageHolds, nil)); err != nil {
				return err
			}
		}
		if destroy {
			if err := c.allowed(access.Can(c, c.Tx, c.tenant, c.user, access.DestroyDocuments, nil)); err != nil {
				return err
			}
		}
		if q.Get("shared") == "outside" {
			only += ` AND ` + manage.Where(&args)
		}
		if folder != nil {
			if _, err := folders.Visible(c, c.Tx, c.tenant, c.user, *folder); err != nil {
				return err
			}
			only += ` AND d.folder_id = $12`
		}
		var from []access.Source
		if folder != nil && len(few) == 0 {
			from = []access.Source{access.Everywhere} // of which the condition leaves only the folder
		} else if len(few) == 0 {
			from = view.Sources(&args)
		} else {
			from = []access.Source{access.Single(few[0])}
			for _, q := range few[1:] {
				only += ` AND d.id IN (` + q + `)`
			}
		}
		joins := ""
		if policy != nil || strings.Contains(only, "e.day") {
			joins = retention.Joins
			only += ` AND ($11::uuid IS NULL OR r.policy_id = $11)`
		}
		// The IDs grow with time, so this is "newest first".
		// First only which ones, because everything else about a document takes much longer.
		rows, err := c.Query(c, access.Newest(from, joins, `d.deleted_at IS `+deleted+` AND ($2::uuid IS NULL OR d.id < $2) AND ($3::uuid IS NULL OR d.department_id = $3)
			AND ($4::uuid IS NULL OR d.owner_id = $4) AND ($5 = '' OR strpos(lower(d.title), lower($5)) > 0 OR strpos(lower(d.number), lower($5)) > 0)
			AND ($8::uuid IS NULL OR d.template_id = $8) AND ($9::uuid IS NULL OR d.id IN (SELECT document_id FROM document_tags WHERE tenant_id = $1 AND tag_id = $9))
			AND $7::uuid IS NOT NULL AND ($10::uuid IS NULL OR true) AND ($11::uuid IS NULL OR true) AND ($12::uuid IS NULL OR true)
			AND `+view.Where(&args)+` AND (d.deleted_at IS NULL OR `+manage.Where(&args)+`) AND `+only, `$6`), args...)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		ids, next = httpapi.Cut(ids, limit, uuid.UUID.String)
		found, err = c.find(`d.id = ANY ($2) ORDER BY d.id DESC`, ids)
		return err
	})
	if err != nil {
		return err
	}
	for i := range found {
		found[i].Fields = nil
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"documents": found, "next_cursor": next})
	return nil
}

func (s *Service) get(w http.ResponseWriter, r *http.Request) (err error) {
	var d Document
	if err := s.in(r, func(c call) error {
		if d, err = c.document(r); err != nil {
			return err
		}
		return c.explain(&d)
	}); err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, d)
	return nil
}

func (s *Service) listVersions(w http.ResponseWriter, r *http.Request) error {
	var versions []Version
	err := s.in(r, func(c call) error {
		d, err := c.document(r)
		if err != nil {
			return err
		}
		rows, err := c.Query(c, `SELECT `+versionColumns+` FROM document_versions v `+versionJoins+`
			WHERE v.tenant_id = $1 AND v.document_id = $2 ORDER BY v.number DESC`, c.tenant, d.ID)
		if err != nil {
			return err
		}
		versions, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (v Version, err error) {
			err = row.Scan(v.fields()...)
			v.shown()
			return v, err
		})
		return err
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"versions": versions})
	return nil
}

func (v *Version) shown() {
	v.Preview, _ = Preview(v.MediaType)
	v.Pages = pages.Drawable(v.MediaType)
}

// Preview tells how a page can show a type of file, and the type that the browser is told.
// Everything that could contain a program, such as HTML and SVG, can only be downloaded.
func Preview(mediaType string) (kind, show string) {
	name, parameters, _ := strings.Cut(mediaType, ";")
	switch name {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return "image", name
	case "application/pdf":
		return "pdf", name
	case "text/plain", "text/csv":
		if strings.TrimSpace(parameters) == "charset=utf-8" {
			return "text", "text/plain; charset=utf-8"
		}
		return "text", "text/plain"
	}
	return "", ""
}

// download sends the current version, or the one in the address.
func (s *Service) download(w http.ResponseWriter, r *http.Request) error {
	return s.send(w, r, "document.downloaded", func(string) (string, error) { return "", nil })
}

// preview sends a version so that a page of this website can show it.
func (s *Service) preview(w http.ResponseWriter, r *http.Request) error {
	return s.send(w, r, "document.previewed", func(mediaType string) (string, error) {
		_, show := Preview(mediaType)
		if show == "" {
			return "", errNoPreview
		}
		return show, nil
	})
}

func (s *Service) send(w http.ResponseWriter, r *http.Request, action string, as func(mediaType string) (string, error)) error {
	var f content
	var show string
	err := s.in(r, func(c call) error {
		d, err := c.usable(r)
		if err != nil {
			return err
		}
		if !d.CanDownload {
			return errOnlyLook
		}
		if f, err = c.content(r, d); err != nil {
			return err
		}
		if show, err = as(f.mediaType); err != nil {
			return err
		}
		return c.audit(action, d.ID, map[string]any{"version": f.number})
	})
	if err != nil {
		return err
	}
	return s.files.Send(w, r, f.file, f.name, show)
}

// content is what a version consists of.
type content struct {
	number          int
	file            uuid.UUID
	name, mediaType string
}

// content returns the version in the address, or the current one.
func (c call) content(r *http.Request, d Document) (f content, err error) {
	f.number = d.Version.Number
	if v := r.PathValue("number"); v != "" {
		if f.number, err = strconv.Atoi(v); err != nil || f.number < 1 || f.number > 1<<30 {
			return f, httpapi.ErrNotFound
		}
	}
	err = c.QueryRow(c, `SELECT v.file_id, v.name, f.media_type FROM document_versions v JOIN files f ON f.tenant_id = v.tenant_id AND f.id = v.file_id
		WHERE v.tenant_id = $1 AND v.document_id = $2 AND v.number = $3`, c.tenant, d.ID, f.number).Scan(&f.file, &f.name, &f.mediaType)
	if errors.Is(err, pgx.ErrNoRows) {
		err = httpapi.ErrNotFound
	}
	return f, err
}

// askPages tells how far the pictures of the pages of a version are, and has them drawn.
func (s *Service) askPages(w http.ResponseWriter, r *http.Request) error {
	var out pages.Pages
	err := s.in(r, func(c call) error {
		d, err := c.usable(r)
		if err != nil {
			return err
		}
		f, err := c.content(r, d)
		if err != nil {
			return err
		}
		out, err = pages.Ask(c, c.Tx, c.tenant, f.file, f.mediaType)
		return err
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, out)
	return nil
}

// page sends the picture of one page with the email address of the reader on it.
func (s *Service) page(w http.ResponseWriter, r *http.Request) error {
	var f content
	var number int
	var who string
	err := s.in(r, func(c call) error {
		d, err := c.usable(r)
		if err != nil {
			return err
		}
		if f, err = c.content(r, d); err != nil {
			return err
		}
		var first bool
		if number, first, err = pages.Look(c, c.Tx, c.tenant, c.user, f.file, f.mediaType, r.PathValue("page")); err != nil {
			return err
		}
		if err := c.QueryRow(c, `SELECT email FROM users WHERE tenant_id = $1 AND id = $2`, c.tenant, c.user).Scan(&who); err != nil || !first {
			return err
		}
		return c.audit("document.read", d.ID, map[string]any{"version": f.number})
	})
	if err != nil {
		return err
	}
	return s.pages.Send(w, r, f.file, number, who)
}

// optional tells a missing field from null.
type optional[T any] struct {
	set   bool
	value *T
}

func (o *optional[T]) UnmarshalJSON(b []byte) error {
	o.set = true
	return json.Unmarshal(b, &o.value)
}

func (s *Service) change(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Revision       int
		Title          *string
		Description    *string
		Classification *string
		DepartmentID   optional[uuid.UUID] `json:"department_id"`
		OwnerID        *uuid.UUID          `json:"owner_id"`
		Tags           *[]uuid.UUID
		TemplateID     optional[uuid.UUID] `json:"template_id"`
		Fields         map[string]json.RawMessage
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	err := s.in(r, func(c call) error {
		d, err := c.usable(r)
		if err != nil {
			return err
		}
		changes := map[string]any{}
		from := func(name string, before, after any) { changes[name] = map[string]any{"from": before, "to": after} }
		if in.Title != nil {
			title, err := cleanTitle(*in.Title)
			if err != nil {
				return err
			}
			if title != d.Title {
				from("title", d.Title, title)
				d.Title = title
			}
		}
		if in.Description != nil {
			text, err := cleanText(*in.Description, 5000, "The description")
			if err != nil {
				return err
			}
			if text != d.Description {
				changes["description"] = "changed" // too long for the audit log
				d.Description = text
			}
		}
		if in.TemplateID.set || in.Fields != nil {
			if err := c.changeFields(&d, in.TemplateID, in.Fields, changes); err != nil {
				return err
			}
		}
		if len(changes) > 0 && !d.CanEdit {
			return errForbidden
		}

		// These decide who can reach the document.
		edits := len(changes)
		if in.Classification != nil && *in.Classification != d.Classification {
			if err := checkClassification(*in.Classification); err != nil {
				return err
			}
			from("classification", d.Classification, *in.Classification)
			d.Classification = *in.Classification
		}
		var place *uuid.UUID
		if d.Department != nil {
			place = &d.Department.ID
		}
		if to := in.DepartmentID; to.set && !same(place, to.value) {
			if to.value != nil {
				if err := c.mayCreateIn(to.value); err != nil {
					return err
				}
			}
			from("department_id", place, to.value)
			place = to.value
		}
		if in.OwnerID != nil && *in.OwnerID != d.Owner.ID {
			if err := c.checkOwner(*in.OwnerID); err != nil {
				return err
			}
			from("owner_id", d.Owner.ID, *in.OwnerID)
			d.Owner.ID = *in.OwnerID
		}
		if len(changes) > edits && !d.CanManage {
			return errForbidden
		}
		if len(changes) > 0 { // tags can always be changed
			if err := c.notInWorkflow(d.ID, false); err != nil {
				return err
			}
		}
		var add, remove []uuid.UUID
		if in.Tags != nil {
			if add, remove, err = tags.Difference(c, c.Tx, c.tenant, c.user, place, ids(d.Tags), *in.Tags); err != nil {
				return err
			}
			if len(add)+len(remove) > 0 {
				if !d.CanEdit {
					return errForbidden
				}
				changes["tags"] = map[string]any{"added": add, "removed": remove}
			}
		}
		if len(changes) == 0 {
			return nil
		}
		if edits > 0 || changes["tags"] != nil {
			if err := c.unprotected(d.ID, true); err != nil {
				return err
			}
		}
		kind, version := d.Template.pin()
		tag, err := c.Exec(c, `UPDATE documents SET title = $4, description = $5, classification = $6, department_id = $7, owner_id = $8,
				template_id = $9, template_version = $10, fields = $11, revision = revision + 1, updated_at = now()
			WHERE tenant_id = $1 AND id = $2 AND revision = $3 AND deleted_at IS NULL`,
			c.tenant, d.ID, in.Revision, d.Title, d.Description, d.Classification, place, d.Owner.ID, kind, version, d.Fields)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errChanged
		}
		if err := tags.Remove(c, c.Tx, c.tenant, d.ID, remove); err != nil {
			return err
		}
		if err := tags.Add(c, c.Tx, c.tenant, d.ID, add); err != nil {
			return err
		}
		// Owners need no share. An old one would come back to life when they give the document away.
		if _, err := c.Exec(c, `DELETE FROM document_shares WHERE tenant_id = $1 AND document_id = $2 AND user_id = $3`, c.tenant, d.ID, d.Owner.ID); err != nil {
			return err
		}
		if changes["department_id"] != nil || changes["template"] != nil {
			given, err := retention.Give(c, c.Tx, c.tenant, d.ID)
			if err != nil {
				return err
			}
			if given != nil {
				changes["retention_policy_id"] = given
			}
		}
		return c.audit("document.changed", d.ID, changes)
	})
	return noContent(w, err)
}

// notInWorkflow protects what others are deciding about. The author can correct a document
// that was sent back to them, but not throw it away: the workflow must be cancelled first.
func (c call) notInWorkflow(id uuid.UUID, returned bool) error {
	state, err := access.InWorkflow(c, c.Tx, c.tenant, id)
	if err == nil && (state == "running" || returned && state != "") {
		err = errInWorkflow
	}
	return err
}

func same(a, b *uuid.UUID) bool { return a == b || a != nil && b != nil && *a == *b }

// trash hides a document. Its files stay until it is destroyed, which needs an approval (package destruction). A document in the
// archive or under a legal hold cannot go there.
func (s *Service) trash(w http.ResponseWriter, r *http.Request) error {
	return s.move(w, r, "document.trashed", `deleted_at = now(), deleted_by = $3`, `deleted_at IS NULL AND archived_at IS NULL`)
}

func (s *Service) restore(w http.ResponseWriter, r *http.Request) error {
	return s.move(w, r, "document.restored", `deleted_at = NULL, deleted_by = NULL`, `deleted_at IS NOT NULL`)
}

func (s *Service) move(w http.ResponseWriter, r *http.Request, action, set, unless string) error {
	return noContent(w, s.in(r, func(c call) error {
		d, err := c.document(r)
		if err != nil {
			return err
		}
		if !d.CanManage {
			return errForbidden
		}
		if err := c.notInWorkflow(d.ID, true); err != nil {
			return err
		}
		if action == "document.trashed" {
			if err := c.unprotected(d.ID, true); err != nil {
				return err
			}
		}
		tag, err := c.Exec(c, `UPDATE documents SET `+set+`, revision = revision + 1, updated_at = now() WHERE tenant_id = $1 AND id = $2 AND $3::uuid IS NOT NULL AND `+unless,
			c.tenant, d.ID, c.user)
		if err != nil || tag.RowsAffected() == 0 { // it is there already
			return err
		}
		return c.audit(action, d.ID, nil)
	}))
}

// mayCreateIn checks that the user may put documents into a department; nil means none.
func (c call) mayCreateIn(department *uuid.UUID) error {
	if department == nil {
		return c.allowed(access.Somewhere(c, c.Tx, c.tenant, c.user, access.CreateDocuments))
	}
	var exists bool
	if err := c.QueryRow(c, `SELECT EXISTS (SELECT FROM departments WHERE tenant_id = $1 AND id = $2)`, c.tenant, department).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return httpapi.Invalid("This department does not exist.")
	}
	return c.allowed(access.Can(c, c.Tx, c.tenant, c.user, access.CreateDocuments, department))
}

func (c call) allowed(ok bool, err error) error {
	if err == nil && !ok {
		return errForbidden
	}
	return err
}

func (c call) checkOwner(user uuid.UUID) error {
	return c.checkPerson(user, "The owner must be an active person of your organization.")
}

func (c call) checkPerson(user uuid.UUID, message string) error {
	var ok bool
	err := c.QueryRow(c, `SELECT EXISTS (SELECT FROM users WHERE tenant_id = $1 AND id = $2 AND status <> 'disabled')`, c.tenant, user).Scan(&ok)
	if err == nil && !ok {
		return httpapi.Invalid(message)
	}
	return err
}

func checkClassification(v string) error {
	if v != "internal" && v != "confidential" {
		return httpapi.Invalid("classification must be internal or confidential.")
	}
	return nil
}

func cleanTitle(title string) (string, error) {
	title, ok := text.Line(title, 500)
	if !ok || title == "" {
		return "", httpapi.Invalid("The title must have 1 to 500 visible characters.")
	}
	return title, nil
}

// cleanText accepts several lines.
func cleanText(s string, longest int, what string) (string, error) {
	s, ok := text.Lines(s, longest)
	if !ok {
		return "", httpapi.Invalid(what + " can have up to " + strconv.Itoa(longest) + " visible characters.")
	}
	return s, nil
}

// titleOf turns the name of a file into a title.
func titleOf(name string) string {
	if t := strings.TrimSpace(strings.TrimSuffix(name, path.Ext(name))); t != "" {
		return t
	}
	return name
}

func noContent(w http.ResponseWriter, err error) error {
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
	}
	return err
}
