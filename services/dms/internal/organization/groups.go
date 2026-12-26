package organization

import (
	"net/http"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
)

type group struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Members int       `json:"members"`
}

func (s *Service) listGroups(w http.ResponseWriter, r *http.Request) error {
	limit, after, err := httpapi.Page(r)
	if err != nil {
		return err
	}
	var groups []group
	err = s.read(r, func(c call) error {
		rows, err := c.Query(c, `
			SELECT id, name, (SELECT count(*) FROM group_members m WHERE m.tenant_id = $1 AND m.group_id = g.id)
			FROM groups g WHERE tenant_id = $1 AND lower(name) > $2 ORDER BY lower(name) LIMIT $3`, c.tenant, after, limit+1)
		if err != nil {
			return err
		}
		groups, err = pgx.CollectRows(rows, pgx.RowToStructByPos[group])
		return err
	})
	if err != nil {
		return err
	}
	groups, next := httpapi.Cut(groups, limit, func(g group) string { return strings.ToLower(g.Name) })
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"groups": groups, "next_cursor": next})
	return nil
}

func (s *Service) getGroup(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var g group
	err = s.read(r, func(c call) error {
		return noRows(c.QueryRow(c, `
			SELECT id, name, (SELECT count(*) FROM group_members m WHERE m.tenant_id = $1 AND m.group_id = g.id)
			FROM groups g WHERE tenant_id = $1 AND id = $2`, c.tenant, id).Scan(&g.ID, &g.Name, &g.Members))
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, g)
	return nil
}

func readName(w http.ResponseWriter, r *http.Request) (string, error) {
	var in struct{ Name string }
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return "", err
	}
	return cleanName(in.Name)
}

func (s *Service) createGroup(w http.ResponseWriter, r *http.Request) error {
	name, err := readName(w, r)
	if err != nil {
		return err
	}
	g := group{ID: uuid.NewV7(), Name: name}
	err = s.change(r, func(c call) error {
		if err := c.require(access.ManageGroups); err != nil {
			return err
		}
		if _, err := c.Exec(c, `INSERT INTO groups (id, tenant_id, name) VALUES ($1, $2, $3)`, g.ID, c.tenant, name); err != nil {
			return err
		}
		return c.audit("group.created", "group", g.ID, map[string]any{"name": name})
	})
	if postgres.Violates(err, "groups_name") {
		return errNameTaken
	}
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusCreated, g)
	return nil
}

func (s *Service) renameGroup(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	name, err := readName(w, r)
	if err != nil {
		return err
	}
	err = s.change(r, func(c call) error {
		if err := c.requireForGroup(id); err != nil {
			return err
		}
		if err := c.must(`UPDATE groups SET name = $3, updated_at = now() WHERE tenant_id = $1 AND id = $2`, id, name); err != nil {
			return err
		}
		return c.audit("group.changed", "group", id, map[string]any{"name": name})
	})
	if postgres.Violates(err, "groups_name") {
		return errNameTaken
	}
	return noContent(w, err)
}

func (s *Service) deleteGroup(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	err = s.change(r, func(c call) error {
		if err := c.requireForGroup(id); err != nil {
			return err
		}
		var name string
		if err := noRows(c.QueryRow(c, `DELETE FROM groups WHERE tenant_id = $1 AND id = $2 RETURNING name`, c.tenant, id).Scan(&name)); err != nil {
			return err
		}
		return c.audit("group.deleted", "group", id, map[string]any{"name": name})
	})
	if postgres.StillReferenced(err) {
		return conflict("GROUP_IN_USE", "Remove the roles of this group first.")
	}
	return noContent(w, err)
}

// requireForGroup also asks for the right to give roles if the group has one. Otherwise
// people could join such a group and give themselves its permissions.
func (c call) requireForGroup(id uuid.UUID) error {
	if err := c.require(access.ManageGroups); err != nil {
		return err
	}
	holds, err := access.GroupHoldsRole(c, c.Tx, c.tenant, id)
	if err != nil || !holds {
		return err
	}
	return c.require(access.ManageRoles)
}

func (s *Service) addGroupMember(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		UserID uuid.UUID `json:"user_id"`
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	err = s.change(r, func(c call) error {
		if err := c.requireForGroup(id); err != nil {
			return err
		}
		tag, err := c.Exec(c, `INSERT INTO group_members (tenant_id, group_id, user_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, c.tenant, id, in.UserID)
		if err != nil {
			return memberProblem(err, "group_members_group", "group_members_user")
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		return c.audit("group.member_added", "group", id, map[string]any{"user_id": in.UserID})
	})
	return noContent(w, err)
}

func (s *Service) removeGroupMember(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	member, err := httpapi.PathID(r, "user")
	if err != nil {
		return err
	}
	err = s.change(r, func(c call) error {
		if err := c.requireForGroup(id); err != nil {
			return err
		}
		if err := c.must(`DELETE FROM group_members WHERE tenant_id = $1 AND group_id = $2 AND user_id = $3`, id, member); err != nil {
			return err
		}
		return c.audit("group.member_removed", "group", id, map[string]any{"user_id": member})
	})
	return noContent(w, err)
}
