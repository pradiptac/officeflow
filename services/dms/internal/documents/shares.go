package documents

import (
	"net/http"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/notifications"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
)

// maxShares keeps the list readable. Groups and departments are there for more people.
const maxShares = 200

// Share lets a person, or the members of a group or department, reach one document.
type Share struct {
	ID          uuid.UUID  `json:"id"`
	Kind        string     `json:"kind"` // user, group or department
	With        person     `json:"with"`
	CanDownload bool       `json:"can_download"` // false: only the pages as pictures
	CanComment  bool       `json:"can_comment"`
	CanEdit     bool       `json:"can_edit"`
	ExpiresAt   *time.Time `json:"expires_at"`
	CreatedBy   person     `json:"created_by"`
	CreatedAt   time.Time  `json:"created_at"`
}

// sharing returns a document whose shares the user may see and change.
func (c call) sharing(r *http.Request) (Document, error) {
	d, err := c.usable(r)
	if err == nil && !d.CanManage {
		err = errForbidden
	}
	return d, err
}

func (s *Service) listShares(w http.ResponseWriter, r *http.Request) error {
	var shares []Share
	err := s.in(r, func(c call) error {
		d, err := c.sharing(r)
		if err != nil {
			return err
		}
		rows, err := c.Query(c, `
			SELECT s.id, CASE WHEN s.user_id IS NOT NULL THEN 'user' WHEN s.group_id IS NOT NULL THEN 'group' ELSE 'department' END,
				coalesce(s.user_id, s.group_id, s.department_id), coalesce(nullif(u.display_name, ''), u.email, g.name, p.name) AS name,
				s.can_download, s.can_comment, s.can_edit, s.expires_at, s.created_by, coalesce(nullif(a.display_name, ''), a.email), s.created_at
			FROM document_shares s
			LEFT JOIN users u ON u.tenant_id = s.tenant_id AND u.id = s.user_id
			LEFT JOIN groups g ON g.tenant_id = s.tenant_id AND g.id = s.group_id
			LEFT JOIN departments p ON p.tenant_id = s.tenant_id AND p.id = s.department_id
			JOIN users a ON a.tenant_id = s.tenant_id AND a.id = s.created_by
			WHERE s.tenant_id = $1 AND s.document_id = $2 AND (s.expires_at IS NULL OR s.expires_at > now())
			ORDER BY lower(coalesce(nullif(u.display_name, ''), u.email, g.name, p.name)), s.id`, c.tenant, d.ID)
		if err != nil {
			return err
		}
		shares, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (s Share, err error) {
			return s, row.Scan(&s.ID, &s.Kind, &s.With.ID, &s.With.Name, &s.CanDownload, &s.CanComment, &s.CanEdit, &s.ExpiresAt, &s.CreatedBy.ID, &s.CreatedBy.Name, &s.CreatedAt)
		})
		return err
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"shares": shares})
	return nil
}

// share gives access. Sharing again with the same person changes the level and the end.
func (s *Service) share(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		UserID       *uuid.UUID `json:"user_id"`
		GroupID      *uuid.UUID `json:"group_id"`
		DepartmentID *uuid.UUID `json:"department_id"`
		CanDownload  *bool      `json:"can_download"` // missing: true
		CanComment   *bool      `json:"can_comment"`  // missing: true
		CanEdit      bool       `json:"can_edit"`
		ExpiresAt    *time.Time `json:"expires_at"`
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	targets := 0
	for _, id := range []*uuid.UUID{in.UserID, in.GroupID, in.DepartmentID} {
		if id != nil {
			targets++
		}
	}
	if targets != 1 {
		return httpapi.Invalid("Share with one person, one group or one department.")
	}
	if in.ExpiresAt != nil && !in.ExpiresAt.After(time.Now()) {
		return httpapi.Invalid("expires_at must be in the future.")
	}
	download, comment := in.CanDownload == nil || *in.CanDownload, in.CanComment == nil || *in.CanComment
	if in.CanEdit && (!download || !comment) {
		return httpapi.Invalid("People who can edit a document can also download it and write comments.")
	}
	err := s.in(r, func(c call) error {
		d, err := c.sharing(r)
		if err != nil {
			return err
		}
		if in.UserID != nil {
			if *in.UserID == d.Owner.ID {
				return httpapi.Invalid("This person owns the document.")
			}
			if err := c.checkPerson(*in.UserID, "Share with an active person of your organization."); err != nil {
				return err
			}
		}
		// One after the other, so that the limit holds.
		if err := c.lock(d.ID); err != nil {
			return err
		}
		if _, err := c.Exec(c, `DELETE FROM document_shares WHERE tenant_id = $1 AND document_id = $2 AND expires_at <= now()`, c.tenant, d.ID); err != nil {
			return err
		}
		news, err := c.withoutShare(d, in.UserID, in.GroupID, in.DepartmentID)
		if err != nil {
			return err
		}
		if _, err := c.Exec(c, `
			INSERT INTO document_shares (id, tenant_id, document_id, user_id, group_id, department_id, can_edit, expires_at, created_by, can_download, can_comment) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			ON CONFLICT ON CONSTRAINT document_shares_unique DO UPDATE SET can_download = excluded.can_download, can_comment = excluded.can_comment, can_edit = excluded.can_edit, expires_at = excluded.expires_at, created_by = excluded.created_by, created_at = now()`,
			uuid.NewV7(), c.tenant, d.ID, in.UserID, in.GroupID, in.DepartmentID, in.CanEdit, in.ExpiresAt, c.user, download, comment); err != nil {
			if postgres.Violates(err, "document_shares_group") || postgres.Violates(err, "document_shares_department") {
				return httpapi.Invalid("This group or department does not exist.")
			}
			return err
		}
		var count int
		if err := c.QueryRow(c, `SELECT count(*) FROM document_shares WHERE tenant_id = $1 AND document_id = $2`, c.tenant, d.ID).Scan(&count); err != nil {
			return err
		}
		if count > maxShares {
			return errTooManyShares
		}
		if err := notifications.TellShared(c, c.Tx, c.tenant, c.user, d.ID, news); err != nil {
			return err
		}
		return c.audit("document.shared", d.ID, map[string]any{"user_id": in.UserID, "group_id": in.GroupID, "department_id": in.DepartmentID,
			"can_download": download, "can_comment": comment, "can_edit": in.CanEdit, "expires_at": in.ExpiresAt})
	})
	return noContent(w, err)
}

// withoutShare returns those of the people named by a new share who should get a message about it:
// not the user, not the owner, nobody whom a share reaches already or to whom a role denies documents.
func (c call) withoutShare(d Document, user, group, department *uuid.UUID) ([]uuid.UUID, error) {
	rows, err := c.Query(c, `
		SELECT u.id FROM users u WHERE u.tenant_id = $1 AND u.status <> 'disabled' AND u.id <> $3 AND u.id <> $4
			AND (u.id = $5 OR u.id IN (SELECT user_id FROM group_members WHERE tenant_id = $1 AND group_id = $6) OR u.id IN (SELECT user_id FROM department_members WHERE tenant_id = $1 AND department_id = $7))
			AND NOT EXISTS (SELECT FROM document_shares s WHERE s.tenant_id = $1 AND s.document_id = $2 AND (s.expires_at IS NULL OR s.expires_at > now()) AND (s.user_id = u.id
				OR s.group_id IN (SELECT m.group_id FROM group_members m WHERE m.tenant_id = $1 AND m.user_id = u.id)
				OR s.department_id IN (SELECT m.department_id FROM department_members m WHERE m.tenant_id = $1 AND m.user_id = u.id)))`,
		c.tenant, d.ID, c.user, d.Owner.ID, user, group, department)
	if err != nil {
		return nil, err
	}
	people, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil || len(people) == 0 {
		return nil, err
	}
	var place *uuid.UUID
	if d.Department != nil {
		place = &d.Department.ID
	}
	denied, err := access.Denied(c, c.Tx, c.tenant, people, access.ViewDocuments, place)
	return slices.DeleteFunc(people, func(p uuid.UUID) bool { return slices.Contains(denied, p) }), err
}

func (s *Service) unshare(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "share")
	if err != nil {
		return err
	}
	return noContent(w, s.in(r, func(c call) error {
		d, err := c.sharing(r)
		if err != nil {
			return err
		}
		rows, err := c.Query(c, `DELETE FROM document_shares WHERE tenant_id = $1 AND document_id = $2 AND id = $3 RETURNING user_id, group_id, department_id`, c.tenant, d.ID, id)
		if err != nil {
			return err
		}
		ended, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (map[string]any, error) {
			var user, group, department *uuid.UUID
			err := row.Scan(&user, &group, &department)
			return map[string]any{"user_id": user, "group_id": group, "department_id": department}, err
		})
		if err != nil {
			return err
		}
		if len(ended) == 0 {
			return httpapi.ErrNotFound
		}
		return c.audit("document.unshared", d.ID, ended[0])
	}))
}
