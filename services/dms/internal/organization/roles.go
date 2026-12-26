package organization

import (
	"net/http"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
)

type role struct {
	ID            uuid.UUID `json:"id"`
	Name          string    `json:"name"`
	Administrator bool      `json:"administrator"` // built in, cannot be changed
	Permissions   []string  `json:"permissions"`
}

func (s *Service) listRoles(w http.ResponseWriter, r *http.Request) error {
	var roles []role
	err := s.read(r, func(c call) error {
		if err := c.require(access.ManageRoles); err != nil {
			return err
		}
		rows, err := c.Query(c, `
			SELECT id, name, administrator, CASE WHEN administrator THEN $2::text[] ELSE
				(SELECT coalesce(array_agg(permission ORDER BY permission), '{}') FROM role_permissions p WHERE p.tenant_id = $1 AND p.role_id = r.id) END
			FROM roles r WHERE tenant_id = $1 ORDER BY lower(name)`, c.tenant, access.Permissions)
		if err != nil {
			return err
		}
		roles, err = pgx.CollectRows(rows, pgx.RowToStructByPos[role])
		return err
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"roles": roles, "available_permissions": access.Permissions})
	return nil
}

func readRole(w http.ResponseWriter, r *http.Request) (role, error) {
	var in struct {
		Name        string
		Permissions []string
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return role{}, err
	}
	name, err := cleanName(in.Name)
	if err != nil {
		return role{}, err
	}
	slices.Sort(in.Permissions)
	permissions := slices.Compact(in.Permissions)
	if len(permissions) == 0 {
		return role{}, httpapi.Invalid("A role needs at least one permission.")
	}
	for _, p := range permissions {
		if !slices.Contains(access.Permissions, p) {
			return role{}, httpapi.Invalid("There is an unknown permission in the list.")
		}
	}
	return role{Name: name, Permissions: permissions}, nil
}

func (c call) setPermissions(ro role) error {
	if _, err := c.Exec(c, `DELETE FROM role_permissions WHERE tenant_id = $1 AND role_id = $2`, c.tenant, ro.ID); err != nil {
		return err
	}
	_, err := c.Exec(c, `INSERT INTO role_permissions (tenant_id, role_id, permission) SELECT $1, $2, unnest($3::text[])`, c.tenant, ro.ID, ro.Permissions)
	return err
}

func (s *Service) createRole(w http.ResponseWriter, r *http.Request) error {
	ro, err := readRole(w, r)
	if err != nil {
		return err
	}
	ro.ID = uuid.NewV7()
	err = s.change(r, func(c call) error {
		if err := c.require(access.ManageRoles); err != nil {
			return err
		}
		if _, err := c.Exec(c, `INSERT INTO roles (id, tenant_id, name) VALUES ($1, $2, $3)`, ro.ID, c.tenant, ro.Name); err != nil {
			return err
		}
		if err := c.setPermissions(ro); err != nil {
			return err
		}
		return c.audit("role.created", "role", ro.ID, map[string]any{"name": ro.Name, "permissions": ro.Permissions})
	})
	if postgres.Violates(err, "roles_name") {
		return errNameTaken
	}
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusCreated, ro)
	return nil
}

// builtIn refuses to touch the administrator role.
func (c call) builtIn(id uuid.UUID) error {
	var administrator bool
	err := c.QueryRow(c, `SELECT coalesce(bool_or(administrator), false) FROM roles WHERE tenant_id = $1 AND id = $2`, c.tenant, id).Scan(&administrator)
	if err == nil && administrator {
		return conflict("BUILT_IN_ROLE", "The administrator role cannot be changed or deleted.")
	}
	return err
}

func (s *Service) changeRole(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	ro, err := readRole(w, r)
	if err != nil {
		return err
	}
	ro.ID = id
	err = s.change(r, func(c call) error {
		if err := c.require(access.ManageRoles); err != nil {
			return err
		}
		if err := c.builtIn(id); err != nil {
			return err
		}
		if err := c.must(`UPDATE roles SET name = $3, updated_at = now() WHERE tenant_id = $1 AND id = $2`, id, ro.Name); err != nil {
			return err
		}
		if err := c.setPermissions(ro); err != nil {
			return err
		}
		return c.audit("role.changed", "role", id, map[string]any{"name": ro.Name, "permissions": ro.Permissions})
	})
	if postgres.Violates(err, "roles_name") {
		return errNameTaken
	}
	return noContent(w, err)
}

func (s *Service) deleteRole(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	err = s.change(r, func(c call) error {
		if err := c.require(access.ManageRoles); err != nil {
			return err
		}
		if err := c.builtIn(id); err != nil {
			return err
		}
		var name string
		if err := noRows(c.QueryRow(c, `DELETE FROM roles WHERE tenant_id = $1 AND id = $2 RETURNING name`, c.tenant, id).Scan(&name)); err != nil {
			return err
		}
		return c.audit("role.deleted", "role", id, map[string]any{"name": name})
	})
	if postgres.StillReferenced(err) {
		return conflict("ROLE_IN_USE", "Somebody still has this role.")
	}
	return noContent(w, err)
}

type grant struct {
	ID           uuid.UUID  `json:"id"`
	RoleID       uuid.UUID  `json:"role_id"`
	UserID       *uuid.UUID `json:"user_id"`
	GroupID      *uuid.UUID `json:"group_id"`
	DepartmentID *uuid.UUID `json:"department_id"` // null: whole tenant
	Effect       string     `json:"effect"`
	ExpiresAt    *time.Time `json:"expires_at"`
}

type listedGrant struct {
	grant
	UserName       *string `json:"user_name"`
	GroupName      *string `json:"group_name"`
	DepartmentName *string `json:"department_name"`
}

func (s *Service) listGrants(w http.ResponseWriter, r *http.Request) error {
	limit, after, err := httpapi.Page(r)
	if err != nil {
		return err
	}
	role, err := httpapi.QueryID(r, "role")
	if err != nil {
		return err
	}
	var last uuid.UUID // the lowest one is before all others
	if after != "" {
		if last, err = uuid.Parse(after); err != nil {
			return httpapi.Invalid("cursor is not valid.")
		}
	}
	var grants []listedGrant
	err = s.read(r, func(c call) error {
		if err := c.require(access.ManageRoles); err != nil {
			return err
		}
		rows, err := c.Query(c, `
			SELECT g.id, g.role_id, g.user_id, g.group_id, g.department_id, g.effect, g.expires_at,
				coalesce(nullif(u.display_name, ''), u.email), gr.name, d.name
			FROM role_grants g
			LEFT JOIN users u ON u.tenant_id = g.tenant_id AND u.id = g.user_id
			LEFT JOIN groups gr ON gr.tenant_id = g.tenant_id AND gr.id = g.group_id
			LEFT JOIN departments d ON d.tenant_id = g.tenant_id AND d.id = g.department_id
			WHERE g.tenant_id = $1 AND g.id > $2 AND ($4::uuid IS NULL OR g.role_id = $4) ORDER BY g.id LIMIT $3`, c.tenant, last, limit+1, role)
		if err != nil {
			return err
		}
		grants, err = pgx.CollectRows(rows, pgx.RowToStructByPos[listedGrant])
		return err
	})
	if err != nil {
		return err
	}
	grants, next := httpapi.Cut(grants, limit, func(g listedGrant) string { return g.ID.String() })
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"grants": grants, "next_cursor": next})
	return nil
}

func (s *Service) createGrant(w http.ResponseWriter, r *http.Request) error {
	var g grant
	if err := httpapi.ReadJSON(w, r, &g); err != nil {
		return err
	}
	g.ID = uuid.NewV7()
	if g.Effect == "" {
		g.Effect = "allow"
	}
	switch {
	case (g.UserID == nil) == (g.GroupID == nil):
		return httpapi.Invalid("Give the role to either a user or a group.")
	case g.Effect != "allow" && g.Effect != "deny":
		return httpapi.Invalid("effect must be allow or deny.")
	case g.ExpiresAt != nil && !g.ExpiresAt.After(time.Now()):
		return httpapi.Invalid("expires_at must be in the future.")
	}
	err := s.change(r, func(c call) error {
		if err := c.require(access.ManageRoles); err != nil {
			return err
		}
		// An expired grant must not stand in the way of a new one.
		if _, err := c.Exec(c, `DELETE FROM role_grants WHERE tenant_id = $1 AND expires_at <= now()`, c.tenant); err != nil {
			return err
		}
		_, err := c.Exec(c, `
			INSERT INTO role_grants (id, tenant_id, role_id, user_id, group_id, department_id, effect, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, g.ID, c.tenant, g.RoleID, g.UserID, g.GroupID, g.DepartmentID, g.Effect, g.ExpiresAt)
		if err != nil {
			return memberProblem(err, "role_grants_role", "role_grants_user", "role_grants_group", "role_grants_department")
		}
		return c.audit("role.granted", "role", g.RoleID, map[string]any{"grant_id": g.ID, "user_id": g.UserID, "group_id": g.GroupID,
			"department_id": g.DepartmentID, "effect": g.Effect, "expires_at": g.ExpiresAt})
	})
	if postgres.Violates(err, "role_grants_unique") {
		return conflict("GRANT_EXISTS", "This role was already given in this way.")
	}
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusCreated, g)
	return nil
}

func (s *Service) deleteGrant(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	err = s.change(r, func(c call) error {
		if err := c.require(access.ManageRoles); err != nil {
			return err
		}
		var g grant
		if err := noRows(c.QueryRow(c, `DELETE FROM role_grants WHERE tenant_id = $1 AND id = $2 RETURNING role_id, user_id, group_id, department_id, effect`, c.tenant, id).
			Scan(&g.RoleID, &g.UserID, &g.GroupID, &g.DepartmentID, &g.Effect)); err != nil {
			return err
		}
		return c.audit("role.revoked", "role", g.RoleID, map[string]any{"grant_id": id, "user_id": g.UserID, "group_id": g.GroupID, "department_id": g.DepartmentID, "effect": g.Effect})
	})
	return noContent(w, err)
}
