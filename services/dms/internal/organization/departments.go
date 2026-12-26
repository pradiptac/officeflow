package organization

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
)

type department struct {
	ID                uuid.UUID   `json:"id"`
	ParentID          *uuid.UUID  `json:"parent_id"`
	Name              string      `json:"name"`
	Code              *string     `json:"code"` // in document numbers
	Managers          []uuid.UUID `json:"managers"`
	Members           int         `json:"members"`
	RetentionPolicyID *uuid.UUID  `json:"retention_policy_id"` // for its new documents and those below
	// For the website, to show only what works. Every request is checked again.
	CanManage       bool `json:"can_manage" db:"-"`
	CanCreate       bool `json:"can_create" db:"-"` // documents
	CanSetRetention bool `json:"can_set_retention" db:"-"`
}

// listDepartments returns all of them, because a tree cannot be shown in parts.
func (s *Service) listDepartments(w http.ResponseWriter, r *http.Request) error {
	var departments []department
	err := s.read(r, func(c call) error {
		rows, err := c.Query(c, `
			SELECT d.id, d.parent_id, d.name, d.code, coalesce(array_agg(m.user_id ORDER BY m.user_id) FILTER (WHERE m.manager), '{}'), count(m.user_id), d.retention_policy_id
			FROM departments d LEFT JOIN department_members m ON m.tenant_id = d.tenant_id AND m.department_id = d.id
			WHERE d.tenant_id = $1 GROUP BY d.id ORDER BY lower(d.name), d.id`, c.tenant)
		if err != nil {
			return err
		}
		if departments, err = pgx.CollectRows(rows, pgx.RowToStructByPos[department]); err != nil {
			return err
		}
		manage, err := access.Departments(c, c.Tx, c.tenant, c.user, access.ManageDepartments)
		if err != nil {
			return err
		}
		create, err := access.Departments(c, c.Tx, c.tenant, c.user, access.CreateDocuments)
		if err != nil {
			return err
		}
		keep, err := access.Departments(c, c.Tx, c.tenant, c.user, access.ManageRetention)
		for i, d := range departments {
			departments[i].CanManage, departments[i].CanCreate, departments[i].CanSetRetention = manage[d.ID], create[d.ID], keep[d.ID]
		}
		return err
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"departments": departments})
	return nil
}

var errDepartmentName = conflict("NAME_TAKEN", "There is already a department with this name at this place.")

func (s *Service) createDepartment(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name     string
		Code     *string
		ParentID *uuid.UUID `json:"parent_id"`
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	name, err := cleanName(in.Name)
	if err != nil {
		return err
	}
	code, err := cleanCode(in.Code)
	if err != nil {
		return err
	}
	d := department{ID: uuid.NewV7(), ParentID: in.ParentID, Name: name, Code: code, Managers: []uuid.UUID{}, CanManage: true}
	err = s.change(r, func(c call) error {
		if err := c.place(in.ParentID); err != nil {
			return err
		}
		if _, err := c.Exec(c, `INSERT INTO departments (id, tenant_id, parent_id, name, code) VALUES ($1, $2, $3, $4, $5)`, d.ID, c.tenant, in.ParentID, name, code); err != nil {
			return err
		}
		if d.CanCreate, err = access.Can(c, c.Tx, c.tenant, c.user, access.CreateDocuments, &d.ID); err != nil {
			return err
		}
		if d.CanSetRetention, err = access.Can(c, c.Tx, c.tenant, c.user, access.ManageRetention, &d.ID); err != nil {
			return err
		}
		return c.audit("department.created", "department", d.ID, map[string]any{"name": name, "code": code, "parent_id": in.ParentID})
	})
	if postgres.Violates(err, "departments_name") {
		return errDepartmentName
	}
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusCreated, d)
	return nil
}

// cleanCode checks the code for document numbers. An empty one takes the code away.
func cleanCode(code *string) (*string, error) {
	if code == nil || *code == "" {
		return nil, nil
	}
	if len(*code) > 10 || strings.Trim(*code, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") != "" {
		return nil, httpapi.Invalid("The code must have 1 to 10 characters from A to Z and 0 to 9.")
	}
	return code, nil
}

// place checks that a department exists and that the user may put something under it.
// nil is the top level, which concerns the whole tenant.
func (c call) place(parent *uuid.UUID) error {
	if parent != nil {
		if err := c.must(`SELECT FROM departments WHERE tenant_id = $1 AND id = $2`, parent); err != nil {
			return err
		}
	}
	return c.requireIn(access.ManageDepartments, parent)
}

// optionalID tells a missing field from null, which means "to the top level".
type optionalID struct {
	set bool
	id  *uuid.UUID
}

func (o *optionalID) UnmarshalJSON(b []byte) error {
	o.set = true
	return json.Unmarshal(b, &o.id)
}

func (s *Service) changeDepartment(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Name     *string
		Code     *string
		ParentID optionalID `json:"parent_id"`
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	err = s.change(r, func(c call) error {
		if err := c.place(&id); err != nil {
			return err
		}
		var name string
		var code *string
		var parent *uuid.UUID
		if err := c.QueryRow(c, `SELECT name, code, parent_id FROM departments WHERE tenant_id = $1 AND id = $2`, c.tenant, id).Scan(&name, &code, &parent); err != nil {
			return err
		}
		details := map[string]any{}
		if in.Name != nil {
			if name, err = cleanName(*in.Name); err != nil {
				return err
			}
			details["name"] = name
		}
		if in.Code != nil {
			if code, err = cleanCode(in.Code); err != nil {
				return err
			}
			details["code"] = code
		}
		if in.ParentID.set {
			// Moving takes it away from the old place and adds it to the new one.
			if err := c.requireIn(access.ManageDepartments, parent); err != nil {
				return err
			}
			if err := c.place(in.ParentID.id); err != nil {
				return err
			}
			if err := c.notBelow(in.ParentID.id, id); err != nil {
				return err
			}
			parent = in.ParentID.id
			details["parent_id"] = parent
		}
		if len(details) == 0 {
			return httpapi.Invalid("Nothing to change.")
		}
		if err := c.must(`UPDATE departments SET name = $3, code = $4, parent_id = $5, updated_at = now() WHERE tenant_id = $1 AND id = $2`, id, name, code, parent); err != nil {
			return err
		}
		return c.audit("department.changed", "department", id, details)
	})
	if postgres.Violates(err, "departments_name") {
		return errDepartmentName
	}
	return noContent(w, err)
}

// notBelow refuses to put a department under itself or one of its own departments.
func (c call) notBelow(place *uuid.UUID, department uuid.UUID) error {
	var below bool
	err := c.QueryRow(c, `
		WITH RECURSIVE above AS (
			SELECT id, parent_id FROM departments WHERE tenant_id = $1 AND id = $2
			UNION
			SELECT d.id, d.parent_id FROM departments d JOIN above a ON d.id = a.parent_id WHERE d.tenant_id = $1
		) SELECT EXISTS (SELECT FROM above WHERE id = $3)`, c.tenant, place, department).Scan(&below)
	if err == nil && below {
		return conflict("DEPARTMENT_CIRCLE", "A department cannot be below itself.")
	}
	return err
}

func (s *Service) deleteDepartment(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	err = s.change(r, func(c call) error {
		if err := c.place(&id); err != nil {
			return err
		}
		var name string
		if err := noRows(c.QueryRow(c, `DELETE FROM departments WHERE tenant_id = $1 AND id = $2 RETURNING name`, c.tenant, id).Scan(&name)); err != nil {
			return err
		}
		return c.audit("department.deleted", "department", id, map[string]any{"name": name})
	})
	if postgres.StillReferenced(err) {
		return conflict("DEPARTMENT_IN_USE", "Move or remove its documents (also those in the trash), departments, members, roles and tags first.")
	}
	return noContent(w, err)
}

func (s *Service) addDepartmentMember(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		UserID  uuid.UUID `json:"user_id"`
		Manager bool
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	err = s.change(r, func(c call) error {
		if err := c.place(&id); err != nil {
			return err
		}
		var before *bool
		err := c.QueryRow(c, `SELECT manager FROM department_members WHERE tenant_id = $1 AND department_id = $2 AND user_id = $3`, c.tenant, id, in.UserID).Scan(&before)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if before != nil && *before == in.Manager {
			return nil
		}
		if _, err := c.Exec(c, `
			INSERT INTO department_members (tenant_id, department_id, user_id, manager) VALUES ($1, $2, $3, $4)
			ON CONFLICT (tenant_id, department_id, user_id) DO UPDATE SET manager = excluded.manager`, c.tenant, id, in.UserID, in.Manager); err != nil {
			return memberProblem(err, "department_members_user")
		}
		return c.audit("department.member_set", "department", id, map[string]any{"user_id": in.UserID, "manager": in.Manager})
	})
	return noContent(w, err)
}

func (s *Service) removeDepartmentMember(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	member, err := httpapi.PathID(r, "user")
	if err != nil {
		return err
	}
	err = s.change(r, func(c call) error {
		if err := c.place(&id); err != nil {
			return err
		}
		if err := c.must(`DELETE FROM department_members WHERE tenant_id = $1 AND department_id = $2 AND user_id = $3`, id, member); err != nil {
			return err
		}
		return c.audit("department.member_removed", "department", id, map[string]any{"user_id": member})
	})
	return noContent(w, err)
}
