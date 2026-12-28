package documents

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/audit"
	"github.com/pradiptac/officeflow/services/dms/internal/files"
	"github.com/pradiptac/officeflow/services/dms/internal/folders"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/retention"
	"github.com/pradiptac/officeflow/services/dms/internal/tags"
)

// request says what an upload shall become. The columns of document_requests have the same order.
type request struct {
	Upload         uuid.UUID
	User           uuid.UUID
	Name           string     // of the file
	Document       *uuid.UUID // a new version of this document; nil: a new document
	Comment        string
	Title          string
	Description    string
	Classification string
	Department     *uuid.UUID
	Owner          uuid.UUID
	Template       *uuid.UUID
	Version        *int // of the template
	Fields         map[string]any
	Tags           []uuid.UUID
	Folder         *uuid.UUID
}

const requestColumns = `upload_id, user_id, name, document_id, comment, title, description, classification, department_id, owner_id, template_id, template_version, fields, tags, folder_id`

// Registered tells what became of an upload.
type Registered struct {
	ID      uuid.UUID `json:"id"`
	Number  string    `json:"number"`
	Version int       `json:"version"`
}

func (s *Service) create(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		UploadID       uuid.UUID `json:"upload_id"`
		Title          string
		Description    string
		Classification string
		DepartmentID   *uuid.UUID `json:"department_id"`
		FolderID       *uuid.UUID `json:"folder_id"`
		OwnerID        *uuid.UUID `json:"owner_id"`
		TemplateID     *uuid.UUID `json:"template_id"`
		Fields         map[string]json.RawMessage
		Tags           []uuid.UUID
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	return s.accept(w, r, in.UploadID, func(c call, u files.Upload) (q request, err error) {
		q = request{Owner: c.user, Department: in.DepartmentID, Classification: in.Classification}
		if q.Classification == "" {
			q.Classification = "internal"
		}
		if err := checkClassification(q.Classification); err != nil {
			return q, err
		}
		if in.Title == "" {
			in.Title = titleOf(u.Name)
		}
		if q.Title, err = cleanTitle(in.Title); err != nil {
			return q, err
		}
		if q.Description, err = cleanText(in.Description, 5000, "The description"); err != nil {
			return q, err
		}
		if in.OwnerID != nil {
			q.Owner = *in.OwnerID
			if err := c.checkOwner(q.Owner); err != nil {
				return q, err
			}
		}
		if in.FolderID != nil {
			f, err := folders.Visible(c, c.Tx, c.tenant, c.user, *in.FolderID)
			if errors.Is(err, httpapi.ErrNotFound) {
				return q, httpapi.Invalid("This folder does not exist.")
			}
			if err != nil {
				return q, err
			}
			if q.Department != nil && !same(q.Department, f.Department) {
				return q, httpapi.Invalid("The folder does not belong to this department.")
			}
			if f.Department == nil && q.Owner != c.user {
				return q, errNotYours
			}
			q.Department, q.Folder = f.Department, &f.ID
		}
		if err := c.mayCreateIn(q.Department); err != nil {
			return q, err
		}
		q.Fields = map[string]any{}
		if in.TemplateID != nil {
			kind, values, err := c.fill(*in.TemplateID, in.Fields, nil)
			if err != nil {
				return q, err
			}
			q.Template, q.Version = kind.pin()
			q.Fields = values
		} else if len(in.Fields) > 0 {
			return q, httpapi.Invalid("Without a template there are no fields.")
		}
		q.Tags, _, err = tags.Difference(c, c.Tx, c.tenant, c.user, q.Department, nil, in.Tags)
		return q, err
	})
}

func (s *Service) addVersion(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		UploadID uuid.UUID `json:"upload_id"`
		Comment  string
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	return s.accept(w, r, in.UploadID, func(c call, _ files.Upload) (q request, err error) {
		d, err := c.usable(r)
		if err != nil {
			return q, err
		}
		if !d.CanEdit {
			return q, errForbidden
		}
		if err := c.notInWorkflow(d.ID, false); err != nil {
			return q, err
		}
		if err := c.unprotected(d.ID, false); err != nil {
			return q, err
		}
		q = request{Document: &d.ID, Owner: d.Owner.ID, Fields: map[string]any{}}
		q.Comment, err = cleanText(in.Comment, 1000, "The comment")
		return q, err
	})
}

// accept registers an upload if it is stored already. Otherwise it keeps the request for
// the worker. The same upload never becomes two documents, however often it is sent.
func (s *Service) accept(w http.ResponseWriter, r *http.Request, upload uuid.UUID, check func(call, files.Upload) (request, error)) error {
	status, out := http.StatusCreated, struct {
		Document *Registered `json:"document"`
	}{}
	err := s.in(r, func(c call) error {
		// Until the end of the transaction the worker cannot store it.
		u, err := files.Lock(c, c.Tx, c.tenant, c.user, upload)
		if err != nil {
			return err
		}
		if u.FileID != nil {
			var again Registered
			err := c.QueryRow(c, `SELECT d.id, d.number, v.number FROM document_versions v JOIN documents d ON d.tenant_id = v.tenant_id AND d.id = v.document_id
				WHERE v.tenant_id = $1 AND v.file_id = $2`, c.tenant, u.FileID).Scan(&again.ID, &again.Number, &again.Version)
			if err == nil {
				status, out.Document = http.StatusOK, &again
				return nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		q, err := check(c, u)
		if err != nil {
			return err
		}
		q.Upload, q.User, q.Name = u.ID, c.user, u.Name
		if u.FileID != nil {
			out.Document, err = register(c, c.Tx, c.tenant, q, *u.FileID)
			return err
		}
		if !u.Pending() {
			return errUploadEnded
		}
		if q.Tags == nil {
			q.Tags = []uuid.UUID{}
		}
		status = http.StatusAccepted
		_, err = c.Exec(c, `INSERT INTO document_requests (tenant_id, `+requestColumns+`) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
			ON CONFLICT (tenant_id, upload_id) DO UPDATE SET document_id = excluded.document_id, comment = excluded.comment, title = excluded.title, description = excluded.description,
				classification = excluded.classification, department_id = excluded.department_id, owner_id = excluded.owner_id,
				template_id = excluded.template_id, template_version = excluded.template_version, fields = excluded.fields, tags = excluded.tags, folder_id = excluded.folder_id`,
			c.tenant, q.Upload, q.User, q.Name, q.Document, q.Comment, q.Title, q.Description, q.Classification, q.Department, q.Owner, q.Template, q.Version, q.Fields, q.Tags, q.Folder)
		return err
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, status, out)
	return nil
}

// Stored makes a document of an upload whose file was just stored, if its owner has asked
// for it. The worker calls it.
func Stored(ctx context.Context, tx pgx.Tx, tenant, upload, file uuid.UUID) error {
	rows, err := tx.Query(ctx, `DELETE FROM document_requests WHERE tenant_id = $1 AND upload_id = $2 RETURNING `+requestColumns, tenant, upload)
	if err != nil {
		return err
	}
	q, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[request])
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // the request comes later
	}
	if err != nil {
		return err
	}
	_, err = register(ctx, tx, tenant, q, file)
	return err
}

// register writes the document, its number, the version and the audit entry together.
func register(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, q request, file uuid.UUID) (*Registered, error) {
	d, action := Registered{Version: 1}, "document.registered"
	if q.Document != nil {
		action = "document.version_added"
		// The row stays locked, so two new versions get two numbers.
		if err := tx.QueryRow(ctx, `UPDATE documents SET current_version = current_version + 1, updated_at = now() WHERE tenant_id = $1 AND id = $2 RETURNING id, number, current_version`,
			tenant, q.Document).Scan(&d.ID, &d.Number, &d.Version); err != nil {
			return nil, err
		}
	} else {
		d.ID = uuid.NewV7()
		var err error
		if d.Number, err = nextNumber(ctx, tx, tenant, q.Department, q.Template); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO documents (id, tenant_id, number, title, description, classification, department_id, owner_id, created_by, template_id, template_version, fields, folder_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
			d.ID, tenant, d.Number, q.Title, q.Description, q.Classification, q.Department, q.Owner, q.User, q.Template, q.Version, q.Fields, q.Folder); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO document_versions (tenant_id, document_id, number, file_id, name, comment, created_by) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		tenant, d.ID, d.Version, file, q.Name, q.Comment, q.User); err != nil {
		return nil, err
	}
	if err := tags.Add(ctx, tx, tenant, d.ID, q.Tags); err != nil {
		return nil, err
	}
	details := map[string]any{"number": d.Number, "version": d.Version, "file_id": file}
	if q.Document == nil {
		given, err := retention.Give(ctx, tx, tenant, d.ID)
		if err != nil {
			return nil, err
		}
		if given != nil {
			details["retention_policy_id"] = given
		}
	}
	return &d, audit.Write(ctx, tx, audit.Event{Tenant: tenant, Actor: audit.User(q.User), Action: action, ResourceType: "document", ResourceID: d.ID.String(), Details: details})
}
