package search

import (
	"context"
	"mime"
	"strconv"
	"strings"
	"time"
	"unicode"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/templates"
)

// format is the meaning of the fields below. When it goes up, every entry is written again.
const format = 4

// entry is what the index knows about a document: deployments/solr/documents/conf/schema.xml.
type entry struct {
	ID             uuid.UUID   `json:"id"`
	Tenant         uuid.UUID   `json:"tenant"`
	Stamp          int64       `json:"stamp"`
	Trash          bool        `json:"trash"`
	Owner          *uuid.UUID  `json:"owner,omitempty"`
	Department     *uuid.UUID  `json:"department,omitempty"`
	Folder         *uuid.UUID  `json:"folder,omitempty"`
	Classification string      `json:"classification,omitempty"`
	Template       *uuid.UUID  `json:"template,omitempty"`
	Tags           []uuid.UUID `json:"tags,omitempty"`
	Workflow       string      `json:"workflow,omitempty"`
	Kind           string      `json:"kind,omitempty"`
	Created        *time.Time  `json:"created,omitempty"`
	Number         []string    `json:"number,omitempty"`
	Title          string      `json:"title,omitempty"`
	Labels         []string    `json:"labels,omitempty"`
	Names          []string    `json:"names,omitempty"`
	File           string      `json:"file,omitempty"`
	Details        []string    `json:"details,omitempty"`
	Values         []string    `json:"values,omitempty"`
	Text           string      `json:"text,omitempty"`
	Version        int         `json:"version,omitempty"` // the text is from this one
}

// read makes the entries of documents. The stamp comes from the same moment as the rest.
func read(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, ids []uuid.UUID) ([]entry, error) {
	rows, err := tx.Query(ctx, `
		SELECT d.id, e.wanted, d.deleted_at IS NOT NULL, d.owner_id, d.department_id, d.folder_id, d.classification, d.template_id,
			ARRAY(SELECT x.tag_id FROM document_tags x WHERE x.tenant_id = d.tenant_id AND x.document_id = d.id ORDER BY x.tag_id),
			coalesce((SELECT i.state FROM workflow_instances i WHERE i.tenant_id = d.tenant_id AND i.document_id = d.id ORDER BY i.id DESC LIMIT 1), ''),
			f.media_type, d.created_at, d.number, d.title, d.description, v.name,
			ARRAY(SELECT n.name FROM document_tags x JOIN tag_names n ON n.tenant_id = x.tenant_id AND n.tag_id = x.tag_id WHERE x.tenant_id = d.tenant_id AND x.document_id = d.id ORDER BY n.name),
			ARRAY[coalesce(o.display_name, ''), coalesce(p.name, ''), coalesce(t.name, '')],
			d.fields, w.definition, coalesce(x.text, ''), v.number
		FROM search_entries e
		JOIN documents d ON d.tenant_id = e.tenant_id AND d.id = e.document_id
		JOIN document_versions v ON v.tenant_id = d.tenant_id AND v.document_id = d.id AND v.number = d.current_version
		JOIN files f ON f.tenant_id = v.tenant_id AND f.id = v.file_id
		LEFT JOIN file_texts x ON x.tenant_id = v.tenant_id AND x.file_id = v.file_id
		JOIN users o ON o.tenant_id = d.tenant_id AND o.id = d.owner_id
		LEFT JOIN departments p ON p.tenant_id = d.tenant_id AND p.id = d.department_id
		LEFT JOIN document_templates t ON t.tenant_id = d.tenant_id AND t.id = d.template_id
		LEFT JOIN document_template_versions w ON w.tenant_id = d.tenant_id AND w.template_id = d.template_id AND w.number = d.template_version
		WHERE e.tenant_id = $1 AND e.document_id = ANY ($2)`, tenant, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (entry, error) {
		e := entry{Tenant: tenant}
		var media, number, description string
		var names []string
		var fields map[string]any
		var definition *templates.Definition
		if err := row.Scan(&e.ID, &e.Stamp, &e.Trash, &e.Owner, &e.Department, &e.Folder, &e.Classification, &e.Template, &e.Tags, &e.Workflow,
			&media, &e.Created, &number, &e.Title, &description, &e.File, &e.Labels, &names, &fields, &definition, &e.Text, &e.Version); err != nil {
			return e, err
		}
		*e.Created = e.Created.UTC()
		if e.Trash { // nobody can search in the trash, so the index does not need the words
			return entry{ID: e.ID, Tenant: tenant, Stamp: e.Stamp, Trash: true}, nil
		}
		e.Kind, e.Number = kindOf(media), numbers(number)
		for _, n := range names {
			if n != "" {
				e.Names = append(e.Names, n)
			}
		}
		if description != "" {
			e.Details = append(e.Details, description)
		}
		if definition != nil {
			e.Details = append(e.Details, values(definition.Fields, fields)...)
			e.Values = exact(*e.Template, definition.Fields, fields)
		}
		return e, nil
	})
}

// values returns what people have filled in, as they would search for it. Names of people,
// departments and other documents are not among it: not everybody may see those documents.
func values(fields []templates.Field, filled map[string]any) (out []string) {
	for _, f := range fields {
		switch f.Type {
		case "checkbox", "user", "department", "group", "document":
			continue
		}
		switch v := filled[f.Key].(type) {
		case string:
			if f.Type == "currency" {
				v += " " + f.Currency
			}
			out = append(out, v)
		case float64:
			out = append(out, strconv.FormatFloat(v, 'f', -1, 64))
		case []any:
			for _, option := range v {
				if s, ok := option.(string); ok {
					out = append(out, s)
				}
			}
		}
	}
	return out
}

// numbers lets 125 find ACME/FIN/2026/000125.
func numbers(number string) []string {
	out := []string{number}
	for _, part := range strings.FieldsFunc(number, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if short := strings.TrimLeft(part, "0"); short != part && short != "" {
			out = append(out, short)
		}
	}
	return out
}

// Kinds of files that people can choose from.
var kinds = []string{"pdf", "document", "spreadsheet", "presentation", "image", "text", "email", "other"}

func kindOf(mediaType string) string {
	name, _, err := mime.ParseMediaType(mediaType)
	if err != nil {
		return "other"
	}
	switch {
	case name == "application/pdf":
		return "pdf"
	case strings.HasPrefix(name, "image/"):
		return "image"
	case name == "message/rfc822" || name == "application/vnd.ms-outlook":
		return "email"
	case name == "text/csv" || strings.Contains(name, "spreadsheet") || strings.Contains(name, "ms-excel"):
		return "spreadsheet"
	case strings.Contains(name, "presentation") || strings.Contains(name, "ms-powerpoint"):
		return "presentation"
	case name == "application/msword" || name == "text/rtf" || strings.Contains(name, "wordprocessingml") || strings.Contains(name, "opendocument.text"):
		return "document"
	case strings.HasPrefix(name, "text/"):
		return "text"
	}
	return "other"
}
