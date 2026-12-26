package documents

import (
	"net/http"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/notifications"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/text"
)

const (
	longestComment = 4000
	mostTold       = 50 // people who get a message about one comment
)

// Comment is what somebody wrote about a document. Everybody who can see the document can
// read it (ADR-031).
type Comment struct {
	ID        uuid.UUID  `json:"id"`
	Version   int        `json:"version"` // the one that the author was looking at
	Text      string     `json:"text"`    // empty if it was removed
	Author    person     `json:"author"`
	CreatedAt time.Time  `json:"created_at"`
	RemovedAt *time.Time `json:"removed_at"`
	RemovedBy *person    `json:"removed_by"`
	CanRemove bool       `json:"can_remove"`
}

const commentColumns = `c.id, c.version, c.text, c.author_id, coalesce(nullif(a.display_name, ''), a.email), c.created_at, c.removed_at, c.removed_by, coalesce(nullif(r.display_name, ''), r.email, '')`

const commentJoins = `JOIN users a ON a.tenant_id = c.tenant_id AND a.id = c.author_id LEFT JOIN users r ON r.tenant_id = c.tenant_id AND r.id = c.removed_by`

// comments reads those of a document, the newest first.
func (c call) comments(d Document, filter string, args ...any) ([]Comment, error) {
	rows, err := c.Query(c, `SELECT `+commentColumns+` FROM document_comments c `+commentJoins+`
		WHERE c.tenant_id = $1 AND c.document_id = $2 AND `+filter, append([]any{c.tenant, d.ID}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (out Comment, err error) {
		var by *uuid.UUID
		var name string
		err = row.Scan(&out.ID, &out.Version, &out.Text, &out.Author.ID, &out.Author.Name, &out.CreatedAt, &out.RemovedAt, &by, &name)
		if by != nil {
			out.RemovedBy = &person{*by, name}
		}
		out.CanRemove = out.RemovedAt == nil && d.DeletedAt == nil && d.ArchivedAt == nil && !d.LegalHold && (out.Author.ID == c.user || d.CanManage)
		return out, err
	})
}

func (s *Service) listComments(w http.ResponseWriter, r *http.Request) error {
	limit, after, err := httpapi.Page(r)
	if err != nil {
		return err
	}
	var last *uuid.UUID
	if after != "" {
		id, err := uuid.Parse(after)
		if err != nil {
			return httpapi.Invalid("cursor is not valid.")
		}
		last = &id
	}
	var found []Comment
	if err := s.in(r, func(c call) error {
		d, err := c.document(r)
		if err != nil {
			return err
		}
		found, err = c.comments(d, `($3::uuid IS NULL OR c.id < $3) ORDER BY c.id DESC LIMIT $4`, last, limit+1)
		return err
	}); err != nil {
		return err
	}
	found, next := httpapi.Cut(found, limit, func(c Comment) string { return c.ID.String() })
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"comments": found, "next_cursor": next})
	return nil
}

func (s *Service) addComment(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Text    string `json:"text"`
		Version *int   `json:"version"` // missing: the current one
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	words, ok := text.Lines(in.Text, longestComment)
	if !ok || words == "" {
		return httpapi.Invalid("A comment needs 1 to 4000 visible characters.")
	}
	var out Comment
	if err := s.in(r, func(c call) error { //nolint:contextcheck // call carries the context
		d, err := c.usable(r)
		if err != nil {
			return err
		}
		if !d.CanComment {
			return errForbidden
		}
		// One after the other, so that nobody gets two messages, or none.
		if err := c.unprotected(d.ID, false); err != nil {
			return err
		}
		id, version := uuid.NewV7(), d.Version.Number
		if in.Version != nil {
			version = *in.Version
		}
		if _, err := c.Exec(c, `INSERT INTO document_comments (id, tenant_id, document_id, version, text, author_id) VALUES ($1, $2, $3, $4, $5, $6)`,
			id, c.tenant, d.ID, version, words, c.user); err != nil {
			if postgres.Violates(err, "document_comments_version") {
				return httpapi.Invalid("The document has no such version.")
			}
			return err
		}
		if err := c.tellAbout(d, id); err != nil {
			return err
		}
		if err := c.audit("document.commented", d.ID, map[string]any{"comment_id": id, "version": version}); err != nil {
			return err
		}
		written, err := c.comments(d, `c.id = $3`, id)
		if err == nil {
			out = written[0]
		}
		return err
	}); err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusCreated, out)
	return nil
}

// lock lets nobody else change a document until the transaction ends.
func (c call) lock(document uuid.UUID) error {
	_, err := c.Exec(c, `SELECT FROM documents WHERE tenant_id = $1 AND id = $2 FOR NO KEY UPDATE`, c.tenant, document)
	return err
}

// tellAbout writes a message to the owner and to those who have written about the document
// before, if they can still see it.
func (c call) tellAbout(d Document, comment uuid.UUID) error {
	rows, err := c.Query(c, `
		SELECT u.id FROM users u LEFT JOIN (
			SELECT author_id, max(id::text) AS newest FROM document_comments WHERE tenant_id = $1 AND document_id = $2 GROUP BY author_id
		) w ON w.author_id = u.id
		WHERE u.tenant_id = $1 AND (w.author_id IS NOT NULL OR u.id = $3) AND u.id <> $4 AND u.status <> 'disabled'
		ORDER BY u.id = $3 DESC, w.newest DESC LIMIT $5`, c.tenant, d.ID, d.Owner.ID, c.user, mostTold)
	if err != nil {
		return err
	}
	people, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	var told []uuid.UUID
	for _, user := range people {
		scope, err := access.Documents(c, c.Tx, c.tenant, user, access.ViewDocuments)
		if err != nil {
			return err
		}
		args := []any{c.tenant, d.ID}
		var may bool
		if err := c.QueryRow(c, `SELECT EXISTS (SELECT FROM documents d WHERE d.tenant_id = $1 AND d.id = $2 AND `+scope.Where(&args)+`)`, args...).Scan(&may); err != nil {
			return err
		}
		if may {
			told = append(told, user)
		}
	}
	return notifications.Tell(c, c.Tx, c.tenant, &c.user, notifications.Comment, notifications.About{Document: d.ID, Comment: &comment}, told...)
}

// removeComment takes the text away for good. Authors do that with their own comments, and
// whoever manages the document with all.
func (s *Service) removeComment(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "comment")
	if err != nil {
		return err
	}
	return noContent(w, s.in(r, func(c call) error {
		d, err := c.usable(r)
		if err != nil {
			return err
		}
		found, err := c.comments(d, `c.id = $3 FOR NO KEY UPDATE OF c`, id)
		if err != nil {
			return err
		}
		switch {
		case len(found) == 0:
			return httpapi.ErrNotFound
		case found[0].RemovedAt != nil: // a second click, or somebody else was faster
			return nil
		case found[0].Author.ID != c.user && !d.CanManage:
			return errForbidden
		}
		if err := c.unprotected(d.ID, true); err != nil {
			return err
		}
		if _, err := c.Exec(c, `UPDATE document_comments SET text = '', removed_at = now(), removed_by = $3 WHERE tenant_id = $1 AND id = $2`, c.tenant, id, c.user); err != nil {
			return err
		}
		return c.audit("document.comment_removed", d.ID, map[string]any{"comment_id": id, "author_id": found[0].Author.ID})
	}))
}
