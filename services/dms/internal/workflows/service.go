package workflows

import (
	"context"
	"errors"
	"net/http"
	"slices"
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
	"github.com/pradiptac/officeflow/services/dms/internal/templates"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

// Service answers requests about workflows.
type Service struct{ db *postgres.DB }

// New returns the service.
func New(db *postgres.DB) *Service { return &Service{db} }

// Routes returns the endpoints of this package. All need a session.
func (s *Service) Routes() []httpapi.Route {
	return []httpapi.Route{
		// Definitions. Everybody can read what is published; the rest needs workflows.manage.
		{Pattern: "GET /api/v1/workflow-templates", Handler: s.list},
		{Pattern: "POST /api/v1/workflow-templates", Handler: s.create},
		{Pattern: "GET /api/v1/workflow-templates/{id}", Handler: s.get},
		{Pattern: "PATCH /api/v1/workflow-templates/{id}", Handler: s.change},
		{Pattern: "DELETE /api/v1/workflow-templates/{id}", Handler: s.delete},
		{Pattern: "POST /api/v1/workflow-templates/{id}/publish", Handler: s.publish},
		{Pattern: "GET /api/v1/workflow-templates/{id}/versions/{number}", Handler: s.version},
		// Running and finished ones.
		{Pattern: "GET /api/v1/documents/{id}/workflows", Handler: s.ofDocument},
		{Pattern: "POST /api/v1/documents/{id}/workflows", Handler: s.start},
		{Pattern: "GET /api/v1/workflow-instances", Handler: s.instances},
		{Pattern: "GET /api/v1/workflow-instances/{id}", Handler: s.instance},
		{Pattern: "POST /api/v1/workflow-instances/{id}/cancel", Handler: s.cancel},
		{Pattern: "POST /api/v1/workflow-instances/{id}/steps/{step}/people", Handler: s.addPerson},
		{Pattern: "GET /api/v1/workflow-tasks", Handler: s.myTasks},
		{Pattern: "POST /api/v1/workflow-tasks/{id}/approve", Handler: s.decide("approved")},
		{Pattern: "POST /api/v1/workflow-tasks/{id}/reject", Handler: s.decide("rejected")},
		{Pattern: "POST /api/v1/workflow-tasks/{id}/return", Handler: s.decide("returned")},
		{Pattern: "POST /api/v1/workflow-tasks/{id}/complete", Handler: s.decide("")},
		{Pattern: "POST /api/v1/workflow-tasks/{id}/reassign", Handler: s.reassign},
		{Pattern: "GET /api/v1/users/{id}/absence", Handler: s.absence},
		{Pattern: "PUT /api/v1/users/{id}/absence", Handler: s.setAbsence},
		{Pattern: "DELETE /api/v1/users/{id}/absence", Handler: s.endAbsence},
	}
}

func problem(status int, code, message string) *httpapi.Problem {
	return &httpapi.Problem{Status: status, Code: code, Message: message}
}

var (
	errForbidden = problem(http.StatusForbidden, "FORBIDDEN", "You do not have permission to do this.")
	errChanged   = problem(http.StatusConflict, "CHANGED_MEANWHILE", "Somebody else has changed this workflow. Load it again.")
	errNameTaken = problem(http.StatusConflict, "NAME_TAKEN", "This name is already in use.")
	errNoDraft   = problem(http.StatusConflict, "NOTHING_TO_PUBLISH", "There are no changes to publish.")
	errPublished = problem(http.StatusConflict, "WORKFLOW_PUBLISHED", "A published workflow cannot be deleted, because documents need it. Switch it off instead.")
)

// Template is a workflow that people can start.
type Template struct {
	ID         uuid.UUID   `json:"id"`
	Name       string      `json:"name"`
	Active     bool        `json:"active"`
	Version    *int        `json:"version"` // null: never published
	HasDraft   bool        `json:"has_draft"`
	Revision   int         `json:"revision"`
	UpdatedAt  time.Time   `json:"updated_at"`
	Definition *Definition `json:"definition"` // of the published version
	// Only for people who manage workflows.
	Draft    *Definition          `json:"draft,omitempty"`
	Versions []Version            `json:"versions,omitempty"`
	Names    map[uuid.UUID]string `json:"names,omitempty"` // of all people in the draft and the versions
}

// Version says when a definition was published.
type Version struct {
	Number      int       `json:"number"`
	PublishedAt time.Time `json:"published_at"`
	PublishedBy string    `json:"published_by"`
}

const templateColumns = `t.id, t.name, t.active, t.current_version, t.draft IS NOT NULL, t.revision, t.updated_at, v.definition, t.draft`

const templateJoins = `FROM workflow_templates t LEFT JOIN workflow_template_versions v ON v.tenant_id = t.tenant_id AND v.template_id = t.id AND v.number = t.current_version`

func scanTemplate(row pgx.CollectableRow) (t Template, err error) {
	return t, row.Scan(&t.ID, &t.Name, &t.Active, &t.Version, &t.HasDraft, &t.Revision, &t.UpdatedAt, &t.Definition, &t.Draft)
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

// mayManage asks for one department, or with nil for the whole tenant.
func (c call) mayManage(department *uuid.UUID) (bool, error) {
	return access.Can(c, c.Tx, c.tenant, c.user, access.ManageWorkflows, department)
}

// manage runs f if the user may change definitions.
func (s *Service) manage(r *http.Request, f func(call) error) error {
	return s.in(r, func(c call) error {
		if ok, err := c.mayManage(nil); err != nil {
			return err
		} else if !ok {
			return errForbidden
		}
		return f(c)
	})
}

func (c call) audit(action, kind string, id uuid.UUID, details map[string]any) error {
	return audit.Write(c, c.Tx, audit.Event{Tenant: c.tenant, Actor: audit.User(c.user), Action: action, ResourceType: kind, ResourceID: id.String(), Details: details})
}

func (s *Service) list(w http.ResponseWriter, r *http.Request) error {
	all, err := flag(r, "all")
	if err != nil {
		return err
	}
	var found []Template
	run := s.in
	if all {
		run = s.manage
	}
	if err := run(r, func(c call) error {
		rows, err := c.Query(c, `SELECT `+templateColumns+` `+templateJoins+` WHERE t.tenant_id = $1 AND ($2 OR t.active AND t.current_version IS NOT NULL) ORDER BY lower(t.name)`, c.tenant, all)
		if err != nil {
			return err
		}
		found, err = pgx.CollectRows(rows, scanTemplate)
		return err
	}); err != nil {
		return err
	}
	for i := range found {
		found[i].Draft = nil // only with a single one
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"workflows": found})
	return nil
}

func flag(r *http.Request, name string) (bool, error) {
	switch r.URL.Query().Get(name) {
	case "", "false":
		return false, nil
	case "true":
		return true, nil
	}
	return false, httpapi.Invalid(name + " must be true or false.")
}

func (c call) template(id uuid.UUID, lock string) (Template, error) {
	rows, err := c.Query(c, `SELECT `+templateColumns+` `+templateJoins+` WHERE t.tenant_id = $1 AND t.id = $2 `+lock, c.tenant, id)
	if err != nil {
		return Template{}, err
	}
	t, err := pgx.CollectExactlyOneRow(rows, scanTemplate)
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
	if err := s.in(r, func(c call) error {
		if t, err = c.template(id, ""); err != nil {
			return err
		}
		manager, err := c.mayManage(nil)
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
		rows, err := c.Query(c, `SELECT v.number, v.published_at, coalesce(nullif(u.display_name, ''), u.email) FROM workflow_template_versions v
			JOIN users u ON u.tenant_id = v.tenant_id AND u.id = v.published_by WHERE v.tenant_id = $1 AND v.template_id = $2 ORDER BY v.number DESC`, c.tenant, id)
		if err != nil {
			return err
		}
		if t.Versions, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Version]); err != nil {
			return err
		}
		rows, err = c.Query(c, `SELECT u.id, `+name+` FROM users u WHERE u.tenant_id = $1 AND u.id::text IN (
			SELECT jsonb_path_query(definition, 'strict $.** ? (@.type() == "string")') #>> '{}' FROM (
				SELECT definition FROM workflow_template_versions WHERE tenant_id = $1 AND template_id = $2
				UNION ALL SELECT draft FROM workflow_templates WHERE tenant_id = $1 AND id = $2 AND draft IS NOT NULL) d)`, c.tenant, id)
		if err != nil {
			return err
		}
		t.Names = map[uuid.UUID]string{}
		var p person
		_, err = pgx.ForEachRow(rows, []any{&p.ID, &p.Name}, func() error { t.Names[p.ID] = p.Name; return nil })
		return err
	}); err != nil {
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
	err = s.in(r, func(c call) error {
		return c.QueryRow(c, `SELECT definition FROM workflow_template_versions WHERE tenant_id = $1 AND template_id = $2 AND number = $3`, c.tenant, id, number).Scan(&d)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.ErrNotFound
	}
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, d)
	return nil
}

func cleanName(name string) (string, error) {
	name, ok := text.Line(name, 200)
	if !ok || name == "" {
		return "", httpapi.Invalid("The name must have 1 to 200 visible characters.")
	}
	return name, nil
}

func (s *Service) create(w http.ResponseWriter, r *http.Request) error {
	var in struct{ Name string }
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	name, err := cleanName(in.Name)
	if err != nil {
		return err
	}
	var t Template
	err = s.manage(r, func(c call) error {
		id := uuid.NewV7()
		if _, err := c.Exec(c, `INSERT INTO workflow_templates (id, tenant_id, name, draft) VALUES ($1, $2, $3, $4)`, id, c.tenant, name, Definition{Steps: []Step{}}); err != nil {
			return err
		}
		if t, err = c.template(id, ""); err != nil {
			return err
		}
		return c.audit("workflow_template.created", "workflow_template", id, map[string]any{"name": name})
	})
	if postgres.Violates(err, "workflow_templates_name") {
		return errNameTaken
	}
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusCreated, t)
	return nil
}

// change saves the name, whether the workflow can be started, and the draft.
func (s *Service) change(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Revision int
		Name     *string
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
		if in.Active != nil {
			t.Active = *in.Active
			changes["active"] = t.Active
		}
		if in.Draft != nil {
			if err := c.check(in.Draft); err != nil {
				return err
			}
			t.Draft = in.Draft
			changes["draft"] = "changed"
		}
		if len(changes) == 0 {
			return nil
		}
		if _, err := c.Exec(c, `UPDATE workflow_templates SET name = $3, active = $4, draft = $5, revision = revision + 1, updated_at = now() WHERE tenant_id = $1 AND id = $2`,
			c.tenant, id, t.Name, t.Active, t.Draft); err != nil {
			return err
		}
		return c.audit("workflow_template.changed", "workflow_template", id, changes)
	})
	if postgres.Violates(err, "workflow_templates_name") {
		return errNameTaken
	}
	return noContent(w, err)
}

// check does it all: the definition itself, the fields it uses, and whether the people,
// groups and departments in it exist.
func (c call) check(d *Definition) error {
	if err := d.clean(); err != nil {
		return err
	}
	fields := map[string]field{}
	if d.TemplateID != nil {
		versions, err := templates.Published(c, c.Tx, c.tenant, *d.TemplateID)
		if err != nil {
			return err
		}
		if len(versions) == 0 {
			return httpapi.Invalid("This document template does not exist or was never published.")
		}
		fields = fieldsOf(versions)
	}
	if err := d.checkFields(fields); err != nil {
		return err
	}
	return each(d.Steps, func(s *Step) error {
		wanted := map[string][]uuid.UUID{}
		for _, rule := range slices.Concat(s.People, s.EscalateTo) {
			if rule.ID != nil {
				wanted[rule.Type] = append(wanted[rule.Type], *rule.ID)
			}
		}
		for _, b := range s.Branches {
			for _, condition := range b.If {
				if condition.About == "department" {
					for _, v := range condition.Values {
						wanted["manager"] = append(wanted["manager"], uuid.MustParse(v))
					}
				}
			}
		}
		if len(wanted) == 0 {
			return nil
		}
		var missing bool
		err := c.QueryRow(c, `SELECT EXISTS (SELECT unnest($2::uuid[]) EXCEPT SELECT id FROM users WHERE tenant_id = $1 AND status <> 'disabled')
			OR EXISTS (SELECT unnest($3::uuid[]) EXCEPT SELECT id FROM groups WHERE tenant_id = $1)
			OR EXISTS (SELECT unnest($4::uuid[]) EXCEPT SELECT id FROM departments WHERE tenant_id = $1)`,
			c.tenant, wanted["user"], wanted["group"], wanted["manager"]).Scan(&missing)
		if err == nil && missing {
			err = s.wrong("it names a person, group or department that no longer exists.")
		}
		return err
	})
}

// publish makes a version of the draft. Running workflows keep theirs.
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
		if len(t.Draft.Steps) == 0 {
			return errNoSteps
		}
		if err := c.check(t.Draft); err != nil { // something may have been deleted meanwhile
			return err
		}
		if t.Version != nil {
			number = *t.Version + 1
		}
		if _, err := c.Exec(c, `INSERT INTO workflow_template_versions (tenant_id, template_id, number, definition, published_by) VALUES ($1, $2, $3, $4, $5)`,
			c.tenant, id, number, t.Draft, c.user); err != nil {
			return err
		}
		if _, err := c.Exec(c, `UPDATE workflow_templates SET current_version = $3, draft = NULL, revision = revision + 1, updated_at = now() WHERE tenant_id = $1 AND id = $2`, c.tenant, id, number); err != nil {
			return err
		}
		return c.audit("workflow_template.published", "workflow_template", id, map[string]any{"version": number})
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
		if _, err := c.Exec(c, `DELETE FROM workflow_templates WHERE tenant_id = $1 AND id = $2`, c.tenant, id); err != nil {
			return err
		}
		return c.audit("workflow_template.deleted", "workflow_template", id, map[string]any{"name": t.Name})
	}))
}

func noContent(w http.ResponseWriter, err error) error {
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
	}
	return err
}
