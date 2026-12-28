package search

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/folders"
	"github.com/pradiptac/officeflow/services/dms/internal/identity"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/templates"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

const (
	mostConditions = 20
	mostValues     = 50
)

// request is what somebody searches for. Everything is optional.
type request struct {
	Q              string      `json:"q"`
	Owner          string      `json:"owner"` // me or an ID
	Department     *uuid.UUID  `json:"department"`
	Folder         *uuid.UUID  `json:"folder"` // also everything inside it
	Template       *uuid.UUID  `json:"template"`
	Tag            *uuid.UUID  `json:"tag"`
	Classification string      `json:"classification"`
	Kind           string      `json:"kind"`
	Workflow       string      `json:"workflow"`
	CreatedFrom    *time.Time  `json:"created_from"`
	CreatedBefore  *time.Time  `json:"created_before"`
	Sort           string      `json:"sort"`
	Fields         []condition `json:"fields"`
}

// condition compares a field of the template. The limits belong to it.
type condition struct {
	Key    string            `json:"key"`
	From   json.RawMessage   `json:"from"`
	To     json.RawMessage   `json:"to"`
	Values []json.RawMessage `json:"values"` // one of them
}

// search takes the request from the address.
func (s *Service) search(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	in := request{Q: q.Get("q"), Owner: q.Get("owner"), Classification: q.Get("classification"), Kind: q.Get("kind"), Workflow: q.Get("workflow"), Sort: q.Get("sort")}
	for name, into := range map[string]**uuid.UUID{"department": &in.Department, "folder": &in.Folder, "template": &in.Template, "tag": &in.Tag} {
		id, err := httpapi.QueryID(r, name)
		if err != nil {
			return err
		}
		*into = id
	}
	for name, into := range map[string]**time.Time{"created_from": &in.CreatedFrom, "created_before": &in.CreatedBefore} {
		if v := q.Get(name); v != "" {
			at, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return httpapi.Invalid(name + " must be a time like 2026-12-31T00:00:00Z.")
			}
			*into = &at
		}
	}
	return s.answer(w, r, in)
}

// advanced takes the request from the body and can also compare the fields of a template.
func (s *Service) advanced(w http.ResponseWriter, r *http.Request) error {
	var in request
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	return s.answer(w, r, in)
}

func (s *Service) answer(w http.ResponseWriter, r *http.Request, in request) error {
	limit, sealed, err := httpapi.SealedPage(r)
	if err != nil {
		return err
	}
	tenant, user := tenancy.From(r.Context()).ID, identity.From(r.Context()).UserID
	// The cursor is a position in the index. It is encrypted because it also counts documents
	// that this person must not know about.
	purpose, start := "search "+user.String(), 0
	if sealed != "" {
		b, err := s.keys.Open([]byte(sealed), purpose)
		if err == nil {
			start, err = strconv.Atoi(string(b))
		}
		if err != nil {
			return httpapi.Invalid("cursor is not valid.")
		}
	}
	if utf8.RuneCountInString(in.Q) > 500 {
		return httpapi.Invalid("q can have up to 500 characters.")
	}
	terms := parse(in.Q)
	filters, err := in.filters(user)
	if err != nil {
		return err
	}
	if in.Folder != nil {
		var inside []uuid.UUID
		if err := s.db.InTenant(r.Context(), tenant, func(tx pgx.Tx) error { //nolint:contextcheck // it uses the one of the request
			inside, err = folders.Below(r.Context(), tx, tenant, user, *in.Folder)
			return err
		}); err != nil {
			return err
		}
		filters = append(filters, oneOf("folder", inside))
	}
	order, err := in.order(len(terms) > 0)
	if err != nil {
		return err
	}
	if len(in.Fields) > 0 {
		conditions, err := s.conditions(r.Context(), tenant, in.Template, in.Fields)
		if err != nil {
			return err
		}
		filters = append(filters, conditions...)
	}

	results, next := []Result{}, -1
	if strings.TrimSpace(in.Q) == "" || len(terms) > 0 {
		ctx, cancel := context.WithTimeout(r.Context(), longest)
		defer cancel()
		if results, next, err = s.find(ctx, tenant, user, question(terms), filters, order, start, limit); err != nil {
			return err
		}
	}
	var cursor *string
	if next >= 0 && next < deepest {
		cursor = new(base64.RawURLEncoding.EncodeToString(s.keys.Seal(fmt.Appendf(nil, "%05d", next), purpose)))
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"results": results, "next_cursor": cursor})
	return nil
}

func (in request) order(words bool) (string, error) {
	switch in.Sort {
	case "":
		if words {
			return "score desc, id desc", nil
		}
		return "id desc", nil
	case "newest": // the IDs grow with time
		return "id desc", nil
	case "oldest":
		return "id asc", nil
	}
	return "", httpapi.Invalid("sort must be newest or oldest.")
}

func (in request) filters(me uuid.UUID) (out []any, err error) {
	switch in.Owner {
	case "":
	case "me":
		out = append(out, equals("owner", me.String()))
	default:
		id, err := uuid.Parse(in.Owner)
		if err != nil {
			return nil, httpapi.Invalid("owner must be me or an ID.")
		}
		out = append(out, equals("owner", id.String()))
	}
	for field, id := range map[string]*uuid.UUID{"department": in.Department, "template": in.Template, "tags": in.Tag} {
		if id != nil {
			out = append(out, equals(field, id.String()))
		}
	}
	for _, choice := range []struct {
		name, value string
		allowed     []string
	}{
		{"classification", in.Classification, []string{"internal", "confidential"}},
		{"kind", in.Kind, kinds},
		{"workflow", in.Workflow, []string{"running", "returned", "approved", "completed", "rejected", "cancelled"}},
	} {
		if choice.value == "" {
			continue
		}
		if !slices.Contains(choice.allowed, choice.value) {
			return nil, httpapi.Invalid(choice.name + " must be one of: " + strings.Join(choice.allowed, ", ") + ".")
		}
		out = append(out, equals(choice.name, choice.value))
	}
	const layout = "2006-01-02T15:04:05Z"
	if in.CreatedFrom != nil {
		out = append(out, "created:["+in.CreatedFrom.UTC().Format(layout)+" TO *]")
	}
	if in.CreatedBefore != nil {
		out = append(out, "created:[* TO "+in.CreatedBefore.UTC().Format(layout)+"}")
	}
	return out, nil
}

// conditions turns comparisons of fields into filters. A field may also come from an older
// version of the template, because documents keep theirs.
func (s *Service) conditions(ctx context.Context, tenant uuid.UUID, template *uuid.UUID, in []condition) (out []any, err error) {
	if template == nil {
		return nil, httpapi.Invalid("Fields can only be compared together with their template.")
	}
	if len(in) > mostConditions {
		return nil, httpapi.Invalid(fmt.Sprintf("Up to %d fields can be compared at once.", mostConditions))
	}
	var versions []templates.Definition
	if err := s.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
		versions, err = templates.Published(ctx, tx, tenant, *template)
		return err
	}); err != nil {
		return nil, err
	}
	for _, c := range in {
		filter, err := c.filter(*template, fields(versions, c.Key))
		if err != nil {
			return nil, err
		}
		out = append(out, filter)
	}
	return out, nil
}

// fields returns one field as it is in each version that has it, the newest first.
func fields(versions []templates.Definition, key string) (out []templates.Field) {
	for _, v := range versions {
		for _, f := range v.Fields {
			if f.Key == key {
				out = append(out, f)
			}
		}
	}
	return out
}

func (c condition) filter(template uuid.UUID, fields []templates.Field) (any, error) {
	if len(fields) == 0 {
		return nil, httpapi.Invalid(fmt.Sprintf("The template has no field %q.", c.Key))
	}
	newest := fields[0] // the type is the same in all versions
	prefix := place(template, c.Key)
	empty := func(raw json.RawMessage) bool { return len(raw) == 0 || string(raw) == "null" }
	switch {
	case !matchable(newest):
		return nil, httpapi.Invalid(newest.Label + ": values of this field can only be found with words.")
	case len(c.Values) > mostValues:
		return nil, httpapi.Invalid(fmt.Sprintf("%s: up to %d values can be chosen.", newest.Label, mostValues))
	case len(c.Values) > 0 && empty(c.From) && empty(c.To):
		some := []any{}
		for _, raw := range c.Values {
			value, err := operand(fields, raw)
			if err != nil {
				return nil, err
			}
			some = append(some, equals("values", prefix+value))
		}
		return object{"bool": object{"should": some}}, nil
	case len(c.Values) > 0 || empty(c.From) && empty(c.To):
		return nil, httpapi.Invalid(newest.Label + ": send either values, or from and to.")
	case !ordered(newest):
		return nil, httpapi.Invalid(newest.Label + ": this field can only be compared with values.")
	}
	from, to := prefix, prefix+"~" // before and after everything else
	if !empty(c.From) {
		value, err := operand(fields, c.From)
		if err != nil {
			return nil, err
		}
		from += value
	}
	if !empty(c.To) {
		value, err := operand(fields, c.To)
		if err != nil {
			return nil, err
		}
		to = prefix + value
	}
	if from > to {
		return nil, httpapi.Invalid(newest.Label + ": the end is before the beginning.")
	}
	return `values:["` + from + `" TO "` + to + `"]`, nil // no other characters than letters, digits and -.:_~
}

// operand checks a value against the versions of a field; it only has to fit one of them.
func operand(fields []templates.Field, raw json.RawMessage) (string, error) {
	var first error
	for _, f := range fields {
		value, err := f.Operand(raw)
		if err == nil {
			if all := stored(f, value); len(all) == 1 {
				return all[0], nil
			}
			err = httpapi.Invalid(f.Label + ": there is an empty value.")
		}
		if first == nil {
			first = err
		}
	}
	return "", first
}
