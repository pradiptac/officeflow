// Package folders keeps the folders in which people sort documents (ADR-055). A folder belongs
// to a department, or to one person for own documents without a department. It never
// decides who sees a document: package access does.
package folders

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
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

const (
	deepest = 10   // folders inside each other
	most    = 1000 // of one department or person
)

// Service answers requests about folders.
type Service struct{ db *postgres.DB }

// New returns the service.
func New(db *postgres.DB) *Service { return &Service{db} }

// Routes returns the endpoints of this package. All need a session.
func (s *Service) Routes() []httpapi.Route {
	return []httpapi.Route{
		{Pattern: "GET /api/v1/folders", Handler: s.list},
		{Pattern: "POST /api/v1/folders", Handler: s.create},
		{Pattern: "PATCH /api/v1/folders/{id}", Handler: s.change},
		{Pattern: "DELETE /api/v1/folders/{id}", Handler: s.delete},
	}
}

func conflict(code, message string) *httpapi.Problem {
	return &httpapi.Problem{Status: http.StatusConflict, Code: code, Message: message}
}

var (
	errForbidden = &httpapi.Problem{Status: http.StatusForbidden, Code: "FORBIDDEN", Message: "You do not have permission to do this."}
	errName      = conflict("NAME_TAKEN", "There is already a folder with this name at this place.")
	errNotEmpty  = conflict("FOLDER_NOT_EMPTY", "Only an empty folder can be deleted. Move its folders and documents first. There can be documents in it that you cannot see.")
	errCircle    = conflict("FOLDER_CIRCLE", "A folder cannot be inside itself.")
	errTooDeep   = conflict("FOLDERS_TOO_DEEP", "Up to 10 folders can be inside each other.")
	errTooMany   = conflict("TOO_MANY_FOLDERS", "There can be up to 1,000 folders here.")
)

// Folder is one of a department, or of a person if Department is nil.
type Folder struct {
	ID         uuid.UUID  `json:"id"`
	Department *uuid.UUID `json:"department_id"` // null: one's own
	Parent     *uuid.UUID `json:"parent_id"`
	Name       string     `json:"name"`
}

const columns = `fd.id, fd.department_id, fd.parent_id, fd.name`

// Visible returns a folder if the user may see it, otherwise httpapi.ErrNotFound.
func Visible(ctx context.Context, tx pgx.Tx, tenant, user, id uuid.UUID) (Folder, error) {
	return call{ctx, tx, tenant, user}.folder(id) //nolint:contextcheck // a call is a context
}

// Below returns a folder that the user may see and all that are inside it.
func Below(ctx context.Context, tx pgx.Tx, tenant, user, id uuid.UUID) ([]uuid.UUID, error) {
	if _, err := Visible(ctx, tx, tenant, user, id); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		WITH RECURSIVE below AS (
			SELECT id FROM folders WHERE tenant_id = $1 AND id = $2
			UNION
			SELECT f.id FROM folders f JOIN below b ON f.parent_id = b.id WHERE f.tenant_id = $1
		) SELECT id FROM below`, tenant, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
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

func (c call) folder(id uuid.UUID) (f Folder, err error) {
	args := []any{c.tenant, id}
	scope, err := access.Documents(c, c.Tx, c.tenant, c.user, access.ViewDocuments)
	if err != nil {
		return f, err
	}
	rows, err := c.Query(c, `SELECT `+columns+` FROM folders fd WHERE fd.tenant_id = $1 AND fd.id = $2 AND `+scope.WhereFolder(&args), args...)
	if err != nil {
		return f, err
	}
	f, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Folder])
	if errors.Is(err, pgx.ErrNoRows) {
		err = httpapi.ErrNotFound
	}
	return f, err
}

// manages tells whether the user may make, rename and delete folders there. nil: the user's own.
func (c call) manages(department *uuid.UUID) (bool, error) {
	if department == nil {
		return true, nil
	}
	return access.Can(c, c.Tx, c.tenant, c.user, access.ManageDocuments, department)
}

func (c call) mustManage(department *uuid.UUID) error {
	may, err := c.manages(department)
	if err == nil && !may {
		err = errForbidden
	}
	return err
}

// lock lets only one change the folders of a department or person at a time. Otherwise two could
// put folders inside each other.
func (c call) lock(department *uuid.UUID) (place uuid.UUID, err error) {
	place = c.user
	if department != nil {
		place = *department
	}
	_, err = c.Exec(c, `SELECT pg_advisory_xact_lock(hashtextextended('folders ' || $1::text, 0))`, place)
	return place, err
}

// audit leaves out what people do with their own folders: that is nobody else's business.
func (c call) audit(action string, f Folder, details map[string]any) error {
	if f.Department == nil {
		return nil
	}
	details["department_id"] = f.Department
	return audit.Write(c, c.Tx, audit.Event{Tenant: c.tenant, Actor: audit.User(c.user), Action: action, ResourceType: "folder", ResourceID: f.ID.String(), Details: details})
}

// list returns all folders of a department or one's own, because a tree cannot be shown in parts.
func (s *Service) list(w http.ResponseWriter, r *http.Request) error {
	department, err := httpapi.QueryID(r, "department")
	if err != nil {
		return err
	}
	var out struct {
		Folders   []Folder `json:"folders"`
		CanManage bool     `json:"can_manage"`
	}
	err = s.in(r, func(c call) error {
		scope, err := access.Documents(c, c.Tx, c.tenant, c.user, access.ViewDocuments)
		if err != nil {
			return err
		}
		args := []any{c.tenant, department, c.user}
		rows, err := c.Query(c, `SELECT `+columns+` FROM folders fd
			WHERE fd.tenant_id = $1 AND fd.place = coalesce($2::uuid, $3) AND `+scope.WhereFolder(&args)+` ORDER BY lower(fd.name), fd.id`, args...)
		if err != nil {
			return err
		}
		if out.Folders, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Folder]); err != nil {
			return err
		}
		out.CanManage, err = c.manages(department)
		return err
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, out)
	return nil
}

func cleanName(name string) (string, error) {
	name, ok := text.Line(name, 100)
	if !ok || name == "" {
		return "", httpapi.Invalid("The name must have 1 to 100 visible characters.")
	}
	return name, nil
}

func (s *Service) create(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name         string
		DepartmentID *uuid.UUID `json:"department_id"`
		ParentID     *uuid.UUID `json:"parent_id"`
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	name, err := cleanName(in.Name)
	if err != nil {
		return err
	}
	f := Folder{ID: uuid.NewV7(), Department: in.DepartmentID, Parent: in.ParentID, Name: name}
	err = s.in(r, func(c call) error {
		// A department that does not exist is answered like one where the user may do nothing.
		if err := c.mustManage(f.Department); err != nil {
			return err
		}
		place, err := c.lock(f.Department)
		if err != nil {
			return err
		}
		var there int
		if err := c.QueryRow(c, `SELECT count(*) FROM folders WHERE tenant_id = $1 AND place = $2`, c.tenant, place).Scan(&there); err != nil {
			return err
		}
		if there >= most {
			return errTooMany
		}
		if err := c.fits(f, 1); err != nil {
			return err
		}
		var owner *uuid.UUID
		if f.Department == nil {
			owner = &c.user
		}
		if _, err := c.Exec(c, `INSERT INTO folders (id, tenant_id, department_id, owner_id, parent_id, name) VALUES ($1, $2, $3, $4, $5, $6)`, f.ID, c.tenant, f.Department, owner, f.Parent, f.Name); err != nil {
			return err
		}
		return c.audit("folder.created", f, map[string]any{"name": f.Name, "parent_id": f.Parent})
	})
	switch {
	case postgres.Violates(err, "folders_name"):
		return errName
	case postgres.Violates(err, "folders_department"): // somebody who may do everything has asked for one that does not exist
		return httpapi.Invalid("This department does not exist.")
	case err != nil:
		return err
	}
	httpapi.WriteJSON(w, http.StatusCreated, f)
	return nil
}

// fits checks the place of a folder that has so many levels, itself included.
func (c call) fits(f Folder, levels int) error {
	if f.Parent == nil {
		return nil
	}
	parent, err := c.folder(*f.Parent)
	if errors.Is(err, httpapi.ErrNotFound) || err == nil && !same(parent.Department, f.Department) {
		return httpapi.Invalid("This folder does not exist here.")
	}
	if err != nil {
		return err
	}
	var above int
	var inside bool
	if err := c.QueryRow(c, `
		WITH RECURSIVE above AS (
			SELECT id, parent_id FROM folders WHERE tenant_id = $1 AND id = $2
			UNION
			SELECT f.id, f.parent_id FROM folders f JOIN above a ON f.id = a.parent_id WHERE f.tenant_id = $1
		) SELECT count(*), coalesce(bool_or(id = $3), false) FROM above`, c.tenant, f.Parent, f.ID).Scan(&above, &inside); err != nil {
		return err
	}
	if inside {
		return errCircle
	}
	if above+levels > deepest {
		return errTooDeep
	}
	return nil
}

func same(a, b *uuid.UUID) bool { return a == b || a != nil && b != nil && *a == *b }

// optionalID tells a missing field from null, which means "to the top".
type optionalID struct {
	set bool
	id  *uuid.UUID
}

func (o *optionalID) UnmarshalJSON(b []byte) error {
	o.set = true
	return json.Unmarshal(b, &o.id)
}

func (s *Service) change(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Name     *string
		ParentID optionalID `json:"parent_id"`
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	if in.Name == nil && !in.ParentID.set {
		return httpapi.Invalid("Nothing to change.")
	}
	err = s.in(r, func(c call) error {
		f, err := c.managed(id)
		if err != nil {
			return err
		}
		details := map[string]any{}
		if in.Name != nil {
			if f.Name, err = cleanName(*in.Name); err != nil {
				return err
			}
			details["name"] = f.Name
		}
		if in.ParentID.set {
			var levels int
			if err := c.QueryRow(c, `
				WITH RECURSIVE below AS (
					SELECT id, 1 AS level FROM folders WHERE tenant_id = $1 AND id = $2
					UNION
					SELECT f.id, b.level + 1 FROM folders f JOIN below b ON f.parent_id = b.id WHERE f.tenant_id = $1
				) SELECT max(level) FROM below`, c.tenant, f.ID).Scan(&levels); err != nil {
				return err
			}
			f.Parent = in.ParentID.id
			if err := c.fits(f, levels); err != nil {
				return err
			}
			details["parent_id"] = f.Parent
		}
		if _, err := c.Exec(c, `UPDATE folders SET name = $3, parent_id = $4, updated_at = now() WHERE tenant_id = $1 AND id = $2`, c.tenant, f.ID, f.Name, f.Parent); err != nil {
			return err
		}
		return c.audit("folder.changed", f, details)
	})
	if postgres.Violates(err, "folders_name") {
		return errName
	}
	return noContent(w, err)
}

// managed returns a folder that the user may change, as it is after others have finished.
func (c call) managed(id uuid.UUID) (Folder, error) {
	f, err := c.folder(id)
	if err != nil {
		return f, err
	}
	if err := c.mustManage(f.Department); err != nil {
		return f, err
	}
	if _, err := c.lock(f.Department); err != nil {
		return f, err
	}
	return c.folder(id)
}

func (s *Service) delete(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	err = s.in(r, func(c call) error {
		f, err := c.managed(id)
		if err != nil {
			return err
		}
		// Those in the trash are restored without a folder.
		if _, err := c.Exec(c, `UPDATE documents SET folder_id = NULL WHERE tenant_id = $1 AND folder_id = $2 AND deleted_at IS NOT NULL`, c.tenant, f.ID); err != nil {
			return err
		}
		if _, err := c.Exec(c, `DELETE FROM folders WHERE tenant_id = $1 AND id = $2`, c.tenant, f.ID); err != nil {
			return err
		}
		return c.audit("folder.deleted", f, map[string]any{"name": f.Name})
	})
	if postgres.StillReferenced(err) {
		return errNotEmpty
	}
	return noContent(w, err)
}

func noContent(w http.ResponseWriter, err error) error {
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
	}
	return err
}
