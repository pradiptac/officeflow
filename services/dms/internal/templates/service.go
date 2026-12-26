package templates

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/audit"
	"github.com/pradiptac/officeflow/services/dms/internal/identity"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/text"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

// Service answers requests about templates.
type Service struct{ db *postgres.DB }

// New returns the service.
func New(db *postgres.DB) *Service { return &Service{db} }

// Routes returns the endpoints of this package. All need a session. Everybody can read what
// is published; the rest needs templates.manage.
func (s *Service) Routes() []httpapi.Route {
	return []httpapi.Route{
		{Pattern: "GET /api/v1/document-templates", Handler: s.list},
		{Pattern: "POST /api/v1/document-templates", Handler: s.create},
		{Pattern: "GET /api/v1/document-templates/{id}", Handler: s.get},
		{Pattern: "PATCH /api/v1/document-templates/{id}", Handler: s.change},
		{Pattern: "DELETE /api/v1/document-templates/{id}", Handler: s.delete},
		{Pattern: "POST /api/v1/document-templates/{id}/publish", Handler: s.publish},
		{Pattern: "GET /api/v1/document-templates/{id}/versions/{number}", Handler: s.version},
	}
}

var (
	errForbidden = &httpapi.Problem{Status: http.StatusForbidden, Code: "FORBIDDEN", Message: "You do not have permission to do this."}
	errChanged   = &httpapi.Problem{Status: http.StatusConflict, Code: "CHANGED_MEANWHILE", Message: "Somebody else has changed this template. Load it again."}
	errNameTaken = &httpapi.Problem{Status: http.StatusConflict, Code: "NAME_TAKEN", Message: "This name is already in use."}
	errNoDraft   = &httpapi.Problem{Status: http.StatusConflict, Code: "NOTHING_TO_PUBLISH", Message: "There are no changes to publish."}
	errPublished = &httpapi.Problem{Status: http.StatusConflict, Code: "TEMPLATE_PUBLISHED", Message: "A published template cannot be deleted, because documents need it. Switch it off instead."}
)

// Template is one kind of document.
type Template struct {
	ID         uuid.UUID   `json:"id"`
	Name       string      `json:"name"`
	Code       *string     `json:"code"`
	Active     bool        `json:"active"`
	Version    *int        `json:"version"` // null: never published
	HasDraft   bool        `json:"has_draft"`
	Revision   int         `json:"revision"`
	UpdatedAt  time.Time   `json:"updated_at"`
	Definition *Definition `json:"definition"` // of the published version
	// Only for people who manage templates.
	Draft    *Definition `json:"draft,omitempty"`
	Versions []Version   `json:"versions,omitempty"`
	// Suggested are the tags of the draft, or without one of the published version, as they
	// are today: a merged one is replaced, a deleted one is missing.
	Suggested []Tag             `json:"suggested_tags,omitempty"`
	Keys      map[string]string `json:"keys,omitempty"` // the type of every key that was ever published
}

// Tag is a suggested tag.
type Tag struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// Version says when a definition was published.
type Version struct {
	Number      int       `json:"number"`
	PublishedAt time.Time `json:"published_at"`
	PublishedBy string    `json:"published_by"`
}

const columns = `t.id, t.name, t.code, t.active, t.current_version, t.draft IS NOT NULL, t.revision, t.updated_at, v.definition, t.draft`

const joins = `FROM document_templates t LEFT JOIN document_template_versions v ON v.tenant_id = t.tenant_id AND v.template_id = t.id AND v.number = t.current_version`

func scan(row pgx.CollectableRow) (t Template, err error) {
	return t, row.Scan(&t.ID, &t.Name, &t.Code, &t.Active, &t.Version, &t.HasDraft, &t.Revision, &t.UpdatedAt, &t.Definition, &t.Draft)
}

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

func (c call) mayManage() (bool, error) {
	return access.Can(c, c.Tx, c.tenant, c.user, access.ManageTemplates, nil)
}

// manage runs f if the user may manage templates.
func (s *Service) manage(r *http.Request, f func(call) error) error {
	return s.in(r, func(c call) error {
		if ok, err := c.mayManage(); err != nil {
			return err
		} else if !ok {
			return errForbidden
		}
		return f(c)
	})
}

func (c call) audit(action string, id uuid.UUID, details map[string]any) error {
	return audit.Write(c, c.Tx, audit.Event{Tenant: c.tenant, Actor: audit.User(c.user), Action: action, ResourceType: "template", ResourceID: id.String(), Details: details})
}

// list returns the templates for new documents, or with all=true every one.
func (s *Service) list(w http.ResponseWriter, r *http.Request) error {
	all := false
	switch r.URL.Query().Get("all") {
	case "", "false":
	case "true":
		all = true
	default:
		return httpapi.Invalid("all must be true or false.")
	}
	var found []Template
	read := func(c call) error {
		rows, err := c.Query(c, `SELECT `+columns+` `+joins+` WHERE t.tenant_id = $1 AND ($2 OR t.active AND t.current_version IS NOT NULL) ORDER BY lower(t.name)`, c.tenant, all)
		if err != nil {
			return err
		}
		found, err = pgx.CollectRows(rows, scan)
		return err
	}
	var err error
	if all {
		err = s.manage(r, read)
	} else {
		err = s.in(r, read)
	}
	if err != nil {
		return err
	}
	for i := range found {
		found[i].Draft = nil // only with a single one
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"templates": found})
	return nil
}

func (c call) template(id uuid.UUID, lock string) (Template, error) {
	rows, err := c.Query(c, `SELECT `+columns+` `+joins+` WHERE t.tenant_id = $1 AND t.id = $2 `+lock, c.tenant, id)
	if err != nil {
		return Template{}, err
	}
	t, err := pgx.CollectExactlyOneRow(rows, scan)
	if errors.Is(err, pgx.ErrNoRows) {
		err = httpapi.ErrNotFound
	}
	return t, err
}

func (s *Service) get(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var t Template
	err = s.in(r, func(c call) error {
		if t, err = c.template(id, ""); err != nil {
			return err
		}
		manager, err := c.mayManage()
		if err != nil {
			return err
		}
		if !manager {
			t.Draft = nil
			if t.Version == nil {
				return httpapi.ErrNotFound
			}
			return nil
		}
		rows, err := c.Query(c, `SELECT v.number, v.published_at, coalesce(nullif(u.display_name, ''), u.email) FROM document_template_versions v
			JOIN users u ON u.tenant_id = v.tenant_id AND u.id = v.published_by WHERE v.tenant_id = $1 AND v.template_id = $2 ORDER BY v.number DESC`, c.tenant, id)
		if err != nil {
			return err
		}
		if t.Versions, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Version]); err != nil {
			return err
		}
		older, err := Published(c, c.Tx, c.tenant, id)
		if err != nil {
			return err
		}
		t.Keys = map[string]string{}
		for _, d := range older {
			for _, f := range d.Fields {
				t.Keys[f.Key] = f.Type
			}
		}
		shown := t.Draft
		if shown == nil {
			shown = t.Definition
		}
		rows, err = c.Query(c, `SELECT DISTINCT n.tag_id, n.name FROM tags t JOIN tag_names n ON n.tenant_id = t.tenant_id AND n.tag_id = coalesce(t.merged_into, t.id) AND n.main
			WHERE t.tenant_id = $1 AND t.id = ANY ($2) ORDER BY n.name`, c.tenant, shown.Tags)
		if err != nil {
			return err
		}
		t.Suggested, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Tag])
		return err
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, t)
	return nil
}

func (s *Service) version(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	number, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || number < 1 || number > 1<<30 {
		return httpapi.ErrNotFound
	}
	var d Definition
	if err := s.in(r, func(c call) error { d, err = Load(c, c.Tx, c.tenant, id, number); return err }); err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, d)
	return nil
}

var codePattern = regexp.MustCompile(`^[A-Z0-9]{1,10}$`)

func cleanName(name string) (string, error) {
	name, ok := text.Line(name, 200)
	if !ok || name == "" {
		return "", httpapi.Invalid("The name must have 1 to 200 visible characters.")
	}
	return name, nil
}

func checkCode(code *string) error {
	if code != nil && !codePattern.MatchString(*code) {
		return httpapi.Invalid("The code must have 1 to 10 characters: A to Z and 0 to 9.")
	}
	return nil
}

func (s *Service) create(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name string
		Code *string
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	name, err := cleanName(in.Name)
	if err != nil {
		return err
	}
	if err := checkCode(in.Code); err != nil {
		return err
	}
	var draft Definition
	if err := draft.clean(); err != nil {
		return err
	}
	var t Template
	err = s.manage(r, func(c call) error {
		id := uuid.NewV7()
		if _, err := c.Exec(c, `INSERT INTO document_templates (id, tenant_id, name, code, draft) VALUES ($1, $2, $3, $4, $5)`, id, c.tenant, name, in.Code, draft); err != nil {
			return err
		}
		if t, err = c.template(id, ""); err != nil {
			return err
		}
		return c.audit("template.created", id, map[string]any{"name": name, "code": in.Code})
	})
	if postgres.Violates(err, "document_templates_name") {
		return errNameTaken
	}
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusCreated, t)
	return nil
}

// change saves the name, the code, whether the template is offered, and the draft.
// Documents only notice a new draft when it is published.
func (s *Service) change(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Revision int
		Name     *string
		Code     json.RawMessage // null takes it away
		Active   *bool
		Draft    *Definition
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	err = s.manage(r, func(c call) error {
		t, err := c.template(id, `FOR UPDATE OF t`)
		if err != nil {
			return err
		}
		if t.Revision != in.Revision {
			return errChanged
		}
		changes := map[string]any{}
		if in.Name != nil {
			if t.Name, err = cleanName(*in.Name); err != nil {
				return err
			}
			changes["name"] = t.Name
		}
		if in.Code != nil {
			t.Code = nil
			if json.Unmarshal(in.Code, &t.Code) != nil {
				return httpapi.Invalid("code must be a text or null.")
			}
			if err := checkCode(t.Code); err != nil {
				return err
			}
			changes["code"] = t.Code
		}
		if in.Active != nil {
			t.Active = *in.Active
			changes["active"] = t.Active
		}
		if in.Draft != nil {
			if err := in.Draft.clean(); err != nil {
				return err
			}
			if err := c.checkTags(in.Draft.Tags); err != nil {
				return err
			}
			if err := c.checkWorkflow(in.Draft.Workflow, id); err != nil {
				return err
			}
			if err := c.checkRetention(in.Draft.Retention, id); err != nil {
				return err
			}
			t.Draft = in.Draft
			changes["draft"] = "changed"
		}
		if len(changes) == 0 {
			return nil
		}
		if _, err := c.Exec(c, `UPDATE document_templates SET name = $3, code = $4, active = $5, draft = $6, revision = revision + 1, updated_at = now() WHERE tenant_id = $1 AND id = $2`,
			c.tenant, id, t.Name, t.Code, t.Active, t.Draft); err != nil {
			return err
		}
		return c.audit("template.changed", id, changes)
	})
	if postgres.Violates(err, "document_templates_name") {
		return errNameTaken
	}
	return noContent(w, err)
}

func (c call) checkTags(ids []uuid.UUID) error {
	var count int
	if err := c.QueryRow(c, `SELECT count(*) FROM tags WHERE tenant_id = $1 AND id = ANY ($2)`, c.tenant, ids).Scan(&count); err != nil {
		return err
	}
	if count != len(ids) {
		return httpapi.Invalid("One of the tags does not exist.")
	}
	return nil
}

// checkWorkflow refuses a workflow that documents with this template could never start. One
// that is switched off stays, because it can be switched on again.
func (c call) checkWorkflow(id *uuid.UUID, template uuid.UUID) error {
	if id == nil {
		return nil
	}
	var fits bool
	if err := c.QueryRow(c, `SELECT EXISTS (SELECT FROM workflow_templates w JOIN workflow_template_versions v ON v.tenant_id = w.tenant_id AND v.template_id = w.id AND v.number = w.current_version
		WHERE w.tenant_id = $1 AND w.id = $2 AND coalesce(v.definition->>'template_id', $3) = $3)`, c.tenant, id, template.String()).Scan(&fits); err != nil {
		return err
	}
	if !fits {
		return httpapi.Invalid("The suggested workflow does not exist, is not published, or is for another kind of document.")
	}
	return nil
}

// checkRetention refuses a rule that documents with this template could never get. One that is
// switched off stays, because it can be switched on again.
func (c call) checkRetention(id *uuid.UUID, template uuid.UUID) error {
	if id == nil {
		return nil
	}
	var fits bool
	if err := c.QueryRow(c, `SELECT EXISTS (SELECT FROM retention_policies WHERE tenant_id = $1 AND id = $2 AND coalesce(template_id, $3) = $3)`, c.tenant, id, template).Scan(&fits); err != nil {
		return err
	}
	if !fits {
		return httpapi.Invalid("The retention rule does not exist, or is for another kind of document.")
	}
	return nil
}

// Published returns all versions of a template, the newest first.
func Published(ctx context.Context, tx pgx.Tx, tenant, id uuid.UUID) ([]Definition, error) {
	rows, err := tx.Query(ctx, `SELECT definition FROM document_template_versions WHERE tenant_id = $1 AND template_id = $2 ORDER BY number DESC`, tenant, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[Definition])
}

// publish makes a version of the draft. From then on new documents use it.
func (s *Service) publish(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct{ Revision int }
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	number := 1
	err = s.manage(r, func(c call) error {
		t, err := c.template(id, `FOR UPDATE OF t`)
		if err != nil {
			return err
		}
		if t.Revision != in.Revision {
			return errChanged
		}
		if t.Draft == nil {
			return errNoDraft
		}
		older, err := Published(c, c.Tx, c.tenant, id)
		if err != nil {
			return err
		}
		if err := t.Draft.fits(older); err != nil {
			return err
		}
		if t.Version != nil {
			number = *t.Version + 1
		}
		if _, err := c.Exec(c, `INSERT INTO document_template_versions (tenant_id, template_id, number, definition, published_by) VALUES ($1, $2, $3, $4, $5)`,
			c.tenant, id, number, t.Draft, c.user); err != nil {
			return err
		}
		if _, err := c.Exec(c, `UPDATE document_templates SET current_version = $3, draft = NULL, revision = revision + 1, updated_at = now() WHERE tenant_id = $1 AND id = $2`, c.tenant, id, number); err != nil {
			return err
		}
		return c.audit("template.published", id, map[string]any{"version": number})
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]int{"version": number})
	return nil
}

func (s *Service) delete(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	return noContent(w, s.manage(r, func(c call) error {
		t, err := c.template(id, `FOR UPDATE OF t`)
		if err != nil {
			return err
		}
		if t.Version != nil {
			return errPublished
		}
		if _, err := c.Exec(c, `DELETE FROM document_templates WHERE tenant_id = $1 AND id = $2`, c.tenant, id); err != nil {
			return err
		}
		return c.audit("template.deleted", id, map[string]any{"name": t.Name})
	}))
}

// Current returns the definition for new documents.
func Current(ctx context.Context, tx pgx.Tx, tenant, id uuid.UUID) (d Definition, number int, err error) {
	err = tx.QueryRow(ctx, `SELECT v.definition, v.number FROM document_templates t
		JOIN document_template_versions v ON v.tenant_id = t.tenant_id AND v.template_id = t.id AND v.number = t.current_version
		WHERE t.tenant_id = $1 AND t.id = $2 AND t.active`, tenant, id).Scan(&d, &number)
	if errors.Is(err, pgx.ErrNoRows) {
		err = httpapi.Invalid("This template does not exist or is switched off.")
	}
	return d, number, err
}

// Load returns the definition that a document was made with.
func Load(ctx context.Context, tx pgx.Tx, tenant, id uuid.UUID, number int) (d Definition, err error) {
	err = tx.QueryRow(ctx, `SELECT definition FROM document_template_versions WHERE tenant_id = $1 AND template_id = $2 AND number = $3`, tenant, id, number).Scan(&d)
	if errors.Is(err, pgx.ErrNoRows) {
		err = httpapi.ErrNotFound
	}
	return d, err
}

func noContent(w http.ResponseWriter, err error) error {
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
	}
	return err
}
