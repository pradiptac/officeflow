package documents

import (
	"encoding/json"
	"reflect"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/templates"
)

// template is what a document was made with. The version stays until somebody chooses the
// template again.
type template struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Version int       `json:"version"`
	Latest  int       `json:"latest"`
	// Only for a single document.
	Fields []templates.Field `json:"fields,omitempty"`
}

func (t *template) pin() (*uuid.UUID, *int) {
	if t == nil {
		return nil, nil
	}
	return &t.ID, &t.Version
}

func ids(list []named) []uuid.UUID {
	out := make([]uuid.UUID, len(list))
	for i, n := range list {
		out[i] = n.ID
	}
	return out
}

// explain adds what is needed to show the fields of a document.
func (c call) explain(d *Document) error {
	if d.Template == nil {
		return nil
	}
	definition, err := templates.Load(c, c.Tx, c.tenant, d.Template.ID, d.Template.Version)
	if err != nil {
		return err
	}
	d.Template.Fields = definition.Fields
	d.References = map[uuid.UUID]string{}
	wanted := map[string][]uuid.UUID{}
	for _, f := range definition.Fields {
		switch f.Type {
		case "user", "department", "group", "document":
			if s, ok := d.Fields[f.Key].(string); ok {
				if id, err := uuid.Parse(s); err == nil {
					wanted[f.Type] = append(wanted[f.Type], id)
				}
			}
		}
	}
	if related := wanted["document"]; len(related) > 0 {
		found, err := c.find(`d.id = ANY ($2)`, related) // only those that the user may see
		if err != nil {
			return err
		}
		for _, r := range found {
			d.References[r.ID] = r.Title
		}
	}
	rows, err := c.Query(c, `
		SELECT id, coalesce(nullif(display_name, ''), email) FROM users WHERE tenant_id = $1 AND id = ANY ($2)
		UNION ALL SELECT id, name FROM departments WHERE tenant_id = $1 AND id = ANY ($3)
		UNION ALL SELECT id, name FROM groups WHERE tenant_id = $1 AND id = ANY ($4)`, c.tenant, wanted["user"], wanted["department"], wanted["group"])
	if err != nil {
		return err
	}
	names, err := pgx.CollectRows(rows, pgx.RowToStructByPos[named])
	for _, n := range names {
		d.References[n.ID] = n.Name
	}
	return err
}

// fill checks the fields of a document against the current version of a template.
func (c call) fill(id uuid.UUID, in map[string]json.RawMessage, before map[string]any) (*template, map[string]any, error) {
	definition, number, err := templates.Current(c, c.Tx, c.tenant, id)
	if err != nil {
		return nil, nil, err
	}
	values, err := c.values(definition, in, true, before)
	return &template{ID: id, Version: number, Latest: number}, values, err
}

// values checks what was filled in. What fields point to must exist, unless it was there
// before: a person who has left does not get in the way of other changes.
func (c call) values(definition templates.Definition, in map[string]json.RawMessage, defaults bool, before map[string]any) (map[string]any, error) {
	values, references, err := definition.Values(in, defaults)
	if err != nil {
		return nil, err
	}
	for _, r := range references {
		if before[r.Key] == r.ID.String() {
			continue
		}
		if err := c.checkReference(r); err != nil {
			return nil, err
		}
	}
	// As the database will give it back, to compare it with the old values.
	raw, err := json.Marshal(values)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	return out, json.Unmarshal(raw, &out)
}

func (c call) checkReference(r templates.Reference) error {
	var ok bool
	var err error
	switch r.Kind {
	case "document":
		var found []Document
		found, err = c.find(`d.id = $2 AND d.deleted_at IS NULL`, r.ID)
		ok = len(found) == 1
	case "user":
		err = c.QueryRow(c, `SELECT EXISTS (SELECT FROM users WHERE tenant_id = $1 AND id = $2 AND status <> 'disabled')`, c.tenant, r.ID).Scan(&ok)
	case "department":
		err = c.QueryRow(c, `SELECT EXISTS (SELECT FROM departments WHERE tenant_id = $1 AND id = $2)`, c.tenant, r.ID).Scan(&ok)
	case "group":
		err = c.QueryRow(c, `SELECT EXISTS (SELECT FROM groups WHERE tenant_id = $1 AND id = $2)`, c.tenant, r.ID).Scan(&ok)
	}
	if err == nil && !ok {
		return httpapi.Invalid(r.Label + ": this does not exist.")
	}
	return err
}

// changeFields replaces the fields of a document. Without a template in the request they
// are checked against the version that the document has.
func (c call) changeFields(d *Document, to optional[uuid.UUID], in map[string]json.RawMessage, changes map[string]any) error {
	kind, values := d.Template, map[string]any{}
	var err error
	switch {
	case to.set && to.value == nil:
		if len(in) > 0 {
			return httpapi.Invalid("Without a template there are no fields.")
		}
		kind = nil
	case to.set:
		kind, values, err = c.fill(*to.value, in, d.Fields)
	case kind == nil:
		return httpapi.Invalid("This document has no template.")
	default:
		var definition templates.Definition
		if definition, err = templates.Load(c, c.Tx, c.tenant, kind.ID, kind.Version); err == nil {
			values, err = c.values(definition, in, false, d.Fields)
		}
	}
	if err != nil {
		return err
	}
	if was, now := pinned(d.Template), pinned(kind); !reflect.DeepEqual(was, now) {
		changes["template"] = map[string]any{"from": was, "to": now}
	}
	details := map[string]any{}
	for key, after := range values {
		if before := d.Fields[key]; !reflect.DeepEqual(before, after) {
			details[key] = map[string]any{"from": brief(before), "to": brief(after)}
		}
	}
	for key, before := range d.Fields {
		if _, still := values[key]; !still {
			details[key] = map[string]any{"from": brief(before), "to": nil}
		}
	}
	if len(details) > 0 {
		changes["fields"] = details
	}
	d.Template, d.Fields = kind, values
	return nil
}

func pinned(t *template) map[string]any {
	if t == nil {
		return nil
	}
	return map[string]any{"id": t.ID, "version": t.Version}
}

// brief keeps long texts out of the audit log.
func brief(v any) any {
	if s, ok := v.(string); ok && len([]rune(s)) > 200 {
		return string([]rune(s)[:200]) + "…"
	}
	return v
}
