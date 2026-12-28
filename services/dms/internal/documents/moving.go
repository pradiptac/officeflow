package documents

import (
	"errors"
	"net/http"
	"slices"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/folders"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/retention"
)

const mostMoved = 100 // at once

var errNotYours = problem(http.StatusConflict, "NOT_YOURS", "Your own folders are only for documents that you own.")

// refusal says why one of several documents was not moved.
type refusal struct {
	ID      uuid.UUID `json:"id"`
	Code    string    `json:"code"`
	Message string    `json:"message"`
}

// moveAll puts documents into a folder, or takes them out of theirs. A folder of another department also
// moves the document to that department. What cannot be moved stays, and the others are moved.
func (s *Service) moveAll(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		DocumentIDs []uuid.UUID         `json:"document_ids"`
		FolderID    optional[uuid.UUID] `json:"folder_id"`
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	if len(in.DocumentIDs) == 0 || len(in.DocumentIDs) > mostMoved || !in.FolderID.set {
		return httpapi.Invalid("Send 1 to 100 document_ids, and folder_id, which can be null.")
	}
	slices.SortFunc(in.DocumentIDs, uuid.UUID.Compare) // so that two requests cannot block each other
	ids := slices.Compact(in.DocumentIDs)
	out := struct {
		Moved   []uuid.UUID `json:"moved"`
		Refused []refusal   `json:"refused"`
	}{[]uuid.UUID{}, []refusal{}}
	err := s.in(r, func(c call) error {
		var folder *folders.Folder
		if in.FolderID.value != nil {
			f, err := folders.Visible(c, c.Tx, c.tenant, c.user, *in.FolderID.value)
			if err != nil {
				return err
			}
			folder = &f
		}
		found, err := All(c, c.Tx, c.tenant, c.user, ids)
		if err != nil {
			return err
		}
		documents := make(map[uuid.UUID]Document, len(found))
		for _, d := range found {
			documents[d.ID] = d
		}
		for _, id := range ids {
			d, ok := documents[id]
			err := error(httpapi.ErrNotFound)
			if ok {
				err = c.moveTo(d, folder)
			}
			var why *httpapi.Problem
			switch {
			case err == nil:
				out.Moved = append(out.Moved, id)
			case errors.As(err, &why):
				out.Refused = append(out.Refused, refusal{id, why.Code, why.Message})
			default:
				return err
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

// moveTo changes nothing if it returns a problem.
func (c call) moveTo(d Document, folder *folders.Folder) error {
	if d.DeletedAt != nil {
		return errInTrash
	}
	place, into := d.departmentID(), (*uuid.UUID)(nil)
	from := place
	if folder != nil {
		if folder.Department == nil && d.Owner.ID != c.user {
			return errNotYours
		}
		place, into = folder.Department, &folder.ID
	}
	if same(from, place) {
		if !d.CanEdit {
			return errForbidden
		}
		if folder == nil && d.Folder == nil { // it is in none, or in one that the user may not know about
			return nil
		}
		// Only where it is sorted. That changes nothing about the document, so its revision stays, and a workflow or a hold does not matter.
		tag, err := c.Exec(c, `UPDATE documents SET folder_id = $3 WHERE tenant_id = $1 AND id = $2 AND department_id IS NOT DISTINCT FROM $4 AND folder_id IS DISTINCT FROM $3`, c.tenant, d.ID, into, from)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return c.audit("document.moved", d.ID, map[string]any{"folder_id": into})
	}
	// Another department means other people who can reach it.
	if !d.CanManage {
		return errForbidden
	}
	if place != nil {
		if err := c.mayCreateIn(place); err != nil {
			return err
		}
	}
	if err := c.notInWorkflow(d.ID, false); err != nil {
		return err
	}
	tag, err := c.Exec(c, `UPDATE documents SET folder_id = $4, department_id = $5, revision = revision + 1, updated_at = now()
		WHERE tenant_id = $1 AND id = $2 AND revision = $3 AND deleted_at IS NULL`, c.tenant, d.ID, d.Revision, into, place)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errChanged
	}
	details := map[string]any{"folder_id": into, "department_id": map[string]any{"from": from, "to": place}}
	given, err := retention.Give(c, c.Tx, c.tenant, d.ID)
	if err != nil {
		return err
	}
	if given != nil {
		details["retention_policy_id"] = given
	}
	return c.audit("document.moved", d.ID, details)
}

func (d Document) departmentID() *uuid.UUID {
	if d.Department == nil {
		return nil
	}
	return &d.Department.ID
}
