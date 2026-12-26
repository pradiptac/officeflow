package documents

import (
	"net/http"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/retention"
)

var (
	errArchived = problem(http.StatusConflict, "ARCHIVED", "This document is in the archive. Only who can reach it can be changed.")
	errHeld     = problem(http.StatusConflict, "LEGAL_HOLD", "This document is under a legal hold. Until the hold is released, nothing about it may be lost.")
	errPending  = problem(http.StatusConflict, "VERSION_PENDING", "A new version of this document is still being checked. Try again in a moment.")
)

// unprotected locks a document and refuses to go on if it is archived. With loses it also
// refuses if a legal hold is on it, for everything that takes something away.
func (c call) unprotected(id uuid.UUID, loses bool) error {
	if err := c.lock(id); err != nil {
		return err
	}
	archived, held, err := retention.State(c, c.Tx, c.tenant, id)
	switch {
	case err != nil:
		return err
	case held && loses:
		return errHeld
	case archived:
		return errArchived
	}
	return nil
}

// archive ends the work on a document. Whoever manages it can do that.
func (s *Service) archive(w http.ResponseWriter, r *http.Request) error {
	return noContent(w, s.in(r, func(c call) error {
		d, err := c.usable(r)
		if err != nil {
			return err
		}
		if !d.CanManage {
			return errForbidden
		}
		if err := c.notInWorkflow(d.ID, true); err != nil {
			return err
		}
		var already, trash, pending bool
		if err := c.QueryRow(c, `SELECT d.archived_at IS NOT NULL, d.deleted_at IS NOT NULL, EXISTS (SELECT FROM document_requests q JOIN uploads u ON u.tenant_id = q.tenant_id AND u.id = q.upload_id
				WHERE q.tenant_id = $1 AND q.document_id = $2 AND u.state IN ('waiting', 'checking')) FROM documents d WHERE d.tenant_id = $1 AND d.id = $2`,
			c.tenant, d.ID).Scan(&already, &trash, &pending); err != nil {
			return err
		}
		switch {
		case already:
			return nil
		case trash: // meanwhile
			return errInTrash
		case pending: // it would still be added
			return errPending
		}
		return retention.Archive(c, c.Tx, c.tenant, d.ID, &c.user, map[string]any{})
	}))
}

// unarchive needs the permission for retention: who archives a document says that it is
// finished, and should not be able to change it afterwards without anybody else.
func (s *Service) unarchive(w http.ResponseWriter, r *http.Request) error {
	return noContent(w, s.in(r, func(c call) error {
		d, err := c.usable(r)
		if err != nil {
			return err
		}
		if !d.CanSetRetention {
			return errForbidden
		}
		tag, err := c.Exec(c, `UPDATE documents SET archived_at = NULL, archived_by = NULL, revision = revision + 1, updated_at = now() WHERE tenant_id = $1 AND id = $2 AND archived_at IS NOT NULL`, c.tenant, d.ID)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return c.audit("document.unarchived", d.ID, nil)
	}))
}

// setRetention gives a document another rule, or takes its rule away.
func (s *Service) setRetention(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		PolicyID *uuid.UUID `json:"policy_id"`
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	return noContent(w, s.in(r, func(c call) error {
		d, err := c.document(r) // also in the trash
		if err != nil {
			return err
		}
		if !d.CanSetRetention {
			return errForbidden
		}
		if err := c.lock(d.ID); err != nil {
			return err
		}
		var before *uuid.UUID
		if err := c.QueryRow(c, `SELECT (SELECT policy_id FROM document_retention WHERE tenant_id = $1 AND document_id = $2)`, c.tenant, d.ID).Scan(&before); err != nil {
			return err
		}
		if same(before, in.PolicyID) {
			return nil
		}
		if in.PolicyID == nil {
			_, err = c.Exec(c, `DELETE FROM document_retention WHERE tenant_id = $1 AND document_id = $2`, c.tenant, d.ID)
		} else {
			var rule retention.Policy
			if rule, err = retention.Usable(c, c.Tx, c.tenant, *in.PolicyID); err != nil {
				return err
			}
			if of := rule.Period.TemplateID; of != nil && (d.Template == nil || d.Template.ID != *of) {
				return httpapi.Invalid("This retention rule is only for documents with another template.")
			}
			_, err = c.Exec(c, `INSERT INTO document_retention (tenant_id, document_id, policy_id, assigned_by) VALUES ($1, $2, $3, $4)
				ON CONFLICT (tenant_id, document_id) DO UPDATE SET policy_id = excluded.policy_id, assigned_by = excluded.assigned_by, assigned_at = now()`, c.tenant, d.ID, in.PolicyID, c.user)
		}
		if err != nil {
			return err
		}
		return c.audit("document.retention_set", d.ID, map[string]any{"from": before, "to": in.PolicyID})
	}))
}

// holder returns the document if the user may manage legal holds. Those concern the whole
// tenant, so a role for one department is not enough.
func (c call) holder(r *http.Request) (d Document, err error) {
	if err := c.allowed(access.Can(c, c.Tx, c.tenant, c.user, access.ManageHolds, nil)); err != nil {
		return d, err
	}
	return c.document(r) // also in the trash
}

// listDocumentHolds returns the open cases that a document belongs to.
func (s *Service) listDocumentHolds(w http.ResponseWriter, r *http.Request) error {
	var found []retention.Hold
	if err := s.in(r, func(c call) error {
		d, err := c.holder(r)
		if err != nil {
			return err
		}
		found, err = retention.Holds(c, c.Tx, c.tenant, `l.released_at IS NULL AND l.id IN (SELECT hold_id FROM legal_hold_documents WHERE tenant_id = $1 AND document_id = $2 AND removed_at IS NULL) ORDER BY l.id DESC`, d.ID)
		return err
	}); err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"holds": found})
	return nil
}

func (s *Service) addHold(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		HoldID uuid.UUID `json:"hold_id"`
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	return noContent(w, s.in(r, func(c call) error {
		d, err := c.holder(r)
		if err != nil {
			return err
		}
		// Whoever is taking something away at this moment finishes first, or finds the hold.
		if err := c.lock(d.ID); err != nil {
			return err
		}
		if err := retention.Open(c, c.Tx, c.tenant, in.HoldID); err != nil {
			return err
		}
		if _, err := c.Exec(c, `INSERT INTO legal_hold_documents (id, tenant_id, hold_id, document_id, added_by) VALUES ($1, $2, $3, $4, $5)`, uuid.NewV7(), c.tenant, in.HoldID, d.ID, c.user); err != nil {
			if postgres.Violates(err, "legal_hold_documents_once") {
				return problem(http.StatusConflict, "ALREADY_HELD", "This document already belongs to this legal hold.")
			}
			return err
		}
		return c.audit("document.hold_placed", d.ID, map[string]any{"hold_id": in.HoldID})
	}))
}

// endHold takes one document out of a case that goes on.
func (s *Service) endHold(w http.ResponseWriter, r *http.Request) error {
	hold, err := httpapi.PathID(r, "hold")
	if err != nil {
		return err
	}
	return noContent(w, s.in(r, func(c call) error {
		d, err := c.holder(r)
		if err != nil {
			return err
		}
		tag, err := c.Exec(c, `UPDATE legal_hold_documents h SET removed_at = now(), removed_by = $4 FROM legal_holds l
			WHERE l.tenant_id = h.tenant_id AND l.id = h.hold_id AND l.released_at IS NULL AND h.tenant_id = $1 AND h.document_id = $2 AND h.hold_id = $3 AND h.removed_at IS NULL`, c.tenant, d.ID, hold, c.user)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpapi.ErrNotFound
		}
		return c.audit("document.hold_ended", d.ID, map[string]any{"hold_id": hold})
	}))
}
