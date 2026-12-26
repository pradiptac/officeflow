// Package tags keeps the words that a tenant uses to describe its documents (ADR-022).
// Only people with tags.manage make new ones, so the list stays useful.
package tags

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/audit"
	"github.com/pradiptac/officeflow/services/dms/internal/identity"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/text"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

// Service answers requests about tags.
type Service struct{ db *postgres.DB }

// New returns the service.
func New(db *postgres.DB) *Service { return &Service{db} }

// Routes returns the endpoints of this package. All need a session. Everybody can read the tags.
func (s *Service) Routes() []httpapi.Route {
	return []httpapi.Route{
		{Pattern: "GET /api/v1/tags", Handler: s.list},
		{Pattern: "POST /api/v1/tags", Handler: s.create},
		{Pattern: "GET /api/v1/tags/suggestions", Handler: s.suggest},
		{Pattern: "GET /api/v1/tags/{id}", Handler: s.get},
		{Pattern: "PATCH /api/v1/tags/{id}", Handler: s.change},
		{Pattern: "DELETE /api/v1/tags/{id}", Handler: s.delete},
		{Pattern: "POST /api/v1/tags/{id}/merge", Handler: s.merge},
	}
}

const (
	maxSynonyms = 20
	maxPerDoc   = 50
)

var (
	errForbidden = &httpapi.Problem{Status: http.StatusForbidden, Code: "FORBIDDEN", Message: "You do not have permission to do this."}
	errNameTaken = &httpapi.Problem{Status: http.StatusConflict, Code: "NAME_TAKEN", Message: "This word is already a tag or a synonym of one."}
	errSynonyms  = httpapi.Invalid("A tag can have up to 20 synonyms.")
	errInUse     = &httpapi.Problem{Status: http.StatusConflict, Code: "TAG_IN_USE", Message: "Documents have this tag. Switch it off, or merge it into another one."}
)

// Tag is one word with its synonyms.
type Tag struct {
	ID         uuid.UUID   `json:"id"`
	Name       string      `json:"name"`
	Synonyms   []string    `json:"synonyms"`
	Department *department `json:"department"` // null: for all documents
	Restricted bool        `json:"restricted"`
	Active     bool        `json:"active"`
	CanManage  bool        `json:"can_manage"`
	Documents  *int        `json:"documents"` // how many have it; only for people who manage it
}

type department struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type call struct {
	context.Context
	pgx.Tx
	tenant, user uuid.UUID
}

func (s *Service) in(r *http.Request, f func(call) error) error {
	ctx := r.Context()
	tenant, user := tenancy.From(ctx).ID, identity.From(ctx).UserID
	return s.db.InTenant(ctx, tenant, func(tx pgx.Tx) error { return f(call{ctx, tx, tenant, user}) })
}

func (c call) audit(action string, id uuid.UUID, details map[string]any) error {
	return audit.Write(c, c.Tx, audit.Event{Tenant: c.tenant, Actor: audit.User(c.user), Action: action, ResourceType: "tag", ResourceID: id.String(), Details: details})
}

// mayManage checks the permission for the department of a tag, or for the whole tenant.
func (c call) mayManage(department *uuid.UUID) error {
	ok, err := access.Can(c, c.Tx, c.tenant, c.user, access.ManageTags, department)
	if err == nil && !ok {
		return errForbidden
	}
	return err
}

// places says where the user may manage tags: for the whole tenant, and in which departments.
type places struct {
	Everywhere  bool        `json:"everywhere"`
	Departments []uuid.UUID `json:"departments"`
}

func (c call) places() (p places, err error) {
	if p.Everywhere, err = access.Can(c, c.Tx, c.tenant, c.user, access.ManageTags, nil); err != nil {
		return p, err
	}
	mine, err := access.Departments(c, c.Tx, c.tenant, c.user, access.ManageTags)
	p.Departments = []uuid.UUID{}
	for id, may := range mine[access.ManageTags] {
		if may {
			p.Departments = append(p.Departments, id)
		}
	}
	return p, err
}

// find returns tags in the order of their names. $1 is the tenant.
func (c call) find(where places, filter string, args ...any) ([]Tag, error) {
	rows, err := c.Query(c, `
		SELECT t.id, n.name, ARRAY(SELECT name FROM tag_names s WHERE s.tenant_id = $1 AND s.tag_id = t.id AND NOT main ORDER BY lower(name)),
			t.department_id, d.name, t.restricted, t.active
		FROM tags t JOIN tag_names n ON n.tenant_id = t.tenant_id AND n.tag_id = t.id AND n.main
		LEFT JOIN departments d ON d.tenant_id = t.tenant_id AND d.id = t.department_id
		WHERE t.tenant_id = $1 AND `+filter, append([]any{c.tenant}, args...)...)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (t Tag, err error) {
		var dep *uuid.UUID
		var name *string
		err = row.Scan(&t.ID, &t.Name, &t.Synonyms, &dep, &name, &t.Restricted, &t.Active)
		t.CanManage = where.Everywhere
		if dep != nil {
			t.Department = &department{*dep, *name}
			t.CanManage = slices.Contains(where.Departments, *dep)
		}
		return t, err
	})
	if err != nil {
		return nil, err
	}
	return found, c.count(found)
}

// count adds how many documents outside of the trash have the tags that the user manages. All together,
// and only from indexes, because there can be very many.
func (c call) count(tags []Tag) error {
	number := map[uuid.UUID]int{}
	ids := []uuid.UUID{}
	for _, t := range tags {
		if t.CanManage {
			ids = append(ids, t.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := c.Query(c, `
		SELECT tag_id, count(*) FROM document_tags WHERE tenant_id = $1 AND tag_id = ANY ($2) GROUP BY tag_id
		UNION ALL
		SELECT x.tag_id, -count(*) FROM documents d JOIN document_tags x ON x.tenant_id = d.tenant_id AND x.document_id = d.id
			WHERE d.tenant_id = $1 AND d.deleted_at IS NOT NULL AND x.tag_id = ANY ($2) GROUP BY x.tag_id`, c.tenant, ids)
	if err != nil {
		return err
	}
	var id uuid.UUID
	var n int
	if _, err := pgx.ForEachRow(rows, []any{&id, &n}, func() error { number[id] += n; return nil }); err != nil {
		return err
	}
	for i, t := range tags {
		if t.CanManage {
			n := number[t.ID]
			tags[i].Documents = &n
		}
	}
	return nil
}

func (s *Service) list(w http.ResponseWriter, r *http.Request) error {
	limit, after, err := httpapi.Page(r)
	if err != nil {
		return err
	}
	var found []Tag
	var where places
	err = s.in(r, func(c call) error {
		if where, err = c.places(); err != nil {
			return err
		}
		found, err = c.find(where, `lower(n.name) > $2
			AND ($3 = '' OR EXISTS (SELECT FROM tag_names s WHERE s.tenant_id = $1 AND s.tag_id = t.id AND strpos(lower(s.name), lower($3)) > 0))
			ORDER BY lower(n.name) LIMIT $4`, after, strings.TrimSpace(r.URL.Query().Get("q")), limit+1)
		return err
	})
	if err != nil {
		return err
	}
	found, next := httpapi.Cut(found, limit, func(t Tag) string { return strings.ToLower(t.Name) })
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"tags": found, "next_cursor": next, "can_create": where})
	return nil
}

func (s *Service) get(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var found []Tag
	err = s.in(r, func(c call) error {
		where, err := c.places()
		if err != nil {
			return err
		}
		found, err = c.find(where, `t.id = $2`, id)
		return err
	})
	if err != nil {
		return err
	}
	if len(found) == 0 { // or merged: then it has no name of its own
		return httpapi.ErrNotFound
	}
	httpapi.WriteJSON(w, http.StatusOK, found[0])
	return nil
}

func cleanWord(word string) (string, error) {
	word, ok := text.Line(word, 100)
	if !ok || word == "" {
		return "", httpapi.Invalid("Tags and synonyms must have 1 to 100 visible characters.")
	}
	return word, nil
}

// saveNames replaces the names of a tag.
func (c call) saveNames(id uuid.UUID, name string, synonyms []string) error {
	name, err := cleanWord(name)
	if err != nil {
		return err
	}
	if _, err := c.Exec(c, `DELETE FROM tag_names WHERE tenant_id = $1 AND tag_id = $2`, c.tenant, id); err != nil {
		return err
	}
	for i, word := range append([]string{name}, synonyms...) {
		if word, err = cleanWord(word); err != nil {
			return err
		}
		if _, err := c.Exec(c, `INSERT INTO tag_names (tenant_id, tag_id, name, main) VALUES ($1, $2, $3, $4)`, c.tenant, id, word, i == 0); err != nil {
			if postgres.Violates(err, "tag_names_name") {
				return errNameTaken
			}
			return err
		}
	}
	return nil
}

func (s *Service) create(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name         string
		Synonyms     []string
		DepartmentID *uuid.UUID `json:"department_id"`
		Restricted   bool
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	if len(in.Synonyms) > maxSynonyms {
		return errSynonyms
	}
	id := uuid.NewV7()
	err := s.in(r, func(c call) error {
		if err := c.mayManage(in.DepartmentID); err != nil {
			return err
		}
		if _, err := c.Exec(c, `INSERT INTO tags (id, tenant_id, department_id, restricted) VALUES ($1, $2, $3, $4)`, id, c.tenant, in.DepartmentID, in.Restricted); err != nil {
			return departmentProblem(err)
		}
		if err := c.saveNames(id, in.Name, in.Synonyms); err != nil {
			return err
		}
		return c.audit("tag.created", id, map[string]any{"name": in.Name, "synonyms": in.Synonyms, "department_id": in.DepartmentID, "restricted": in.Restricted})
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusCreated, map[string]any{"id": id})
	return nil
}

func departmentProblem(err error) error {
	if postgres.Violates(err, "tags_department") {
		return httpapi.Invalid("This department does not exist.")
	}
	return err
}

type row struct {
	name       string
	department *uuid.UUID
	restricted bool
	active     bool
}

// tag locks a tag that the user may manage. Merged ones are gone for everybody.
func (c call) tag(id uuid.UUID) (t row, err error) {
	err = c.QueryRow(c, `SELECT coalesce((SELECT name FROM tag_names n WHERE n.tenant_id = $1 AND n.tag_id = t.id AND n.main), ''), department_id, restricted, active
		FROM tags t WHERE tenant_id = $1 AND id = $2 AND merged_into IS NULL FOR UPDATE`, c.tenant, id).
		Scan(&t.name, &t.department, &t.restricted, &t.active)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, httpapi.ErrNotFound
	}
	if err != nil {
		return t, err
	}
	return t, c.mayManage(t.department)
}

// change replaces what is given. Documents keep the tag, also if it no longer fits them.
func (s *Service) change(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Name       *string
		Synonyms   *[]string
		Restricted *bool
		Active     *bool
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	return noContent(w, s.in(r, func(c call) error {
		t, err := c.tag(id)
		if err != nil {
			return err
		}
		changes := map[string]any{}
		if in.Name != nil || in.Synonyms != nil {
			var name string
			var synonyms []string
			if err := c.QueryRow(c, `SELECT max(name) FILTER (WHERE main), coalesce(array_agg(name) FILTER (WHERE NOT main), '{}') FROM tag_names WHERE tenant_id = $1 AND tag_id = $2`,
				c.tenant, id).Scan(&name, &synonyms); err != nil {
				return err
			}
			if in.Name != nil {
				name = *in.Name
				changes["name"] = name
			}
			if in.Synonyms != nil {
				// After merging there can be more; then the list may only get shorter.
				if len(*in.Synonyms) > max(maxSynonyms, len(synonyms)) {
					return errSynonyms
				}
				synonyms = *in.Synonyms
				changes["synonyms"] = synonyms
			}
			if err := c.saveNames(id, name, synonyms); err != nil {
				return err
			}
		}
		if in.Restricted != nil {
			t.restricted = *in.Restricted
			changes["restricted"] = t.restricted
		}
		if in.Active != nil {
			t.active = *in.Active
			changes["active"] = t.active
		}
		if len(changes) == 0 {
			return nil
		}
		if _, err := c.Exec(c, `UPDATE tags SET restricted = $3, active = $4 WHERE tenant_id = $1 AND id = $2`, c.tenant, id, t.restricted, t.active); err != nil {
			return err
		}
		return c.audit("tag.changed", id, changes)
	}))
}

func (s *Service) delete(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	err = s.in(r, func(c call) error {
		if err := lock(c, c.Tx, "pg_advisory_xact_lock", c.tenant); err != nil {
			return err
		}
		t, err := c.tag(id)
		if err != nil {
			return err
		}
		if _, err := c.Exec(c, `DELETE FROM tags WHERE tenant_id = $1 AND id = $2`, c.tenant, id); err != nil {
			return err
		}
		return c.audit("tag.deleted", id, map[string]any{"name": t.name})
	})
	if postgres.StillReferenced(err) {
		return errInUse
	}
	return noContent(w, err)
}

// merge turns one tag into another: its documents get the other tag, and its names become
// synonyms.
func (s *Service) merge(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct{ Into uuid.UUID }
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	if in.Into == id {
		return httpapi.Invalid("Choose another tag.")
	}
	return noContent(w, s.in(r, func(c call) error {
		if err := lock(c, c.Tx, "pg_advisory_xact_lock", c.tenant); err != nil {
			return err
		}
		found := map[uuid.UUID]row{}
		for _, one := range []uuid.UUID{id, in.Into} {
			t, err := c.tag(one)
			if errors.Is(err, httpapi.ErrNotFound) && one == in.Into {
				return httpapi.Invalid("The other tag does not exist.")
			}
			if err != nil {
				return err
			}
			found[one] = t
		}
		from, to := found[id].department, found[in.Into].department
		if to != nil && (from == nil || *from != *to) {
			return httpapi.Invalid("The other tag must be for all documents, or for the same department.")
		}
		for _, statement := range []string{
			`INSERT INTO document_tags (tenant_id, document_id, tag_id) SELECT tenant_id, document_id, $3 FROM document_tags WHERE tenant_id = $1 AND tag_id = $2 ON CONFLICT DO NOTHING`,
			`DELETE FROM document_tags WHERE tenant_id = $1 AND tag_id = $2 AND $3::uuid IS NOT NULL`,
			`UPDATE tag_names SET tag_id = $3, main = false WHERE tenant_id = $1 AND tag_id = $2`,
			`UPDATE tags SET merged_into = $3 WHERE tenant_id = $1 AND (id = $2 OR merged_into = $2)`,
		} {
			if _, err := c.Exec(c, statement, c.tenant, id, in.Into); err != nil {
				return err
			}
		}
		return c.audit("tag.merged", id, map[string]any{"name": found[id].name, "into": in.Into})
	}))
}

// Suggestion is a tag that fits a document.
type Suggestion struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// suggest finds tags that the user can add to a document of a department: those that begin
// with or contain q, or without q those of the template and those whose words are in text.
func (s *Service) suggest(w http.ResponseWriter, r *http.Request) error {
	department, err := httpapi.QueryID(r, "department")
	if err != nil {
		return err
	}
	template, err := httpapi.QueryID(r, "template")
	if err != nil {
		return err
	}
	q := r.URL.Query()
	var found []Suggestion
	err = s.in(r, func(c call) error {
		restricted, err := c.restrictedTags()
		if err != nil {
			return err
		}
		rows, err := c.Query(c, `
			WITH proposed AS (
				SELECT coalesce(t.merged_into, t.id) AS id FROM document_templates d
				JOIN document_template_versions v ON v.tenant_id = d.tenant_id AND v.template_id = d.id AND v.number = d.current_version
				CROSS JOIN jsonb_array_elements_text(v.definition -> 'tags') p JOIN tags t ON t.tenant_id = d.tenant_id AND t.id = p::uuid
				WHERE d.tenant_id = $1 AND d.id = $4
			), ranked AS (
				SELECT t.id, min(CASE
					WHEN $5 <> '' AND starts_with(lower(n.name), lower($5)) THEN 1
					WHEN $5 <> '' AND strpos(lower(n.name), lower($5)) > 0 THEN 2
					WHEN $5 = '' AND t.id IN (SELECT id FROM proposed) THEN 1
					WHEN $5 = '' AND strpos(' ' || regexp_replace(lower($6), '[^[:alnum:]]+', ' ', 'g') || ' ', ' ' || trim(regexp_replace(lower(n.name), '[^[:alnum:]]+', ' ', 'g')) || ' ') > 0 THEN 2
				END) AS rank
				FROM tags t JOIN tag_names n ON n.tenant_id = t.tenant_id AND n.tag_id = t.id
				WHERE t.tenant_id = $1 AND `+usable+`
				GROUP BY t.id
			)
			SELECT r.id, n.name FROM ranked r JOIN tag_names n ON n.tenant_id = $1 AND n.tag_id = r.id AND n.main WHERE r.rank IS NOT NULL
			ORDER BY r.rank, lower(n.name) LIMIT 10`,
			c.tenant, department, restricted, template, strings.TrimSpace(q.Get("q")), q.Get("text"))
		if err != nil {
			return err
		}
		found, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Suggestion])
		return err
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"tags": found})
	return nil
}

// usable is the condition for a tag t that may be added to a document of the department $2.
// $3 are the restricted tags that the user may use.
const usable = `t.active AND t.merged_into IS NULL AND (NOT t.restricted OR t.id = ANY ($3)) AND (t.department_id IS NULL OR t.department_id IN (
	WITH RECURSIVE place AS (
		SELECT id, parent_id FROM departments WHERE tenant_id = $1 AND id = $2
		UNION
		SELECT d.id, d.parent_id FROM departments d JOIN place p ON d.id = p.parent_id WHERE d.tenant_id = $1
	) SELECT id FROM place))`

// restrictedTags returns those that the user may add and remove.
func (c call) restrictedTags() ([]uuid.UUID, error) {
	where, err := c.places()
	if err != nil {
		return nil, err
	}
	rows, err := c.Query(c, `SELECT id FROM tags WHERE tenant_id = $1 AND restricted AND ($2 AND department_id IS NULL OR department_id = ANY ($3))`, c.tenant, where.Everywhere, where.Departments)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// Difference says what changes when a document of a department shall have the tags in want
// instead of those in have, and checks that the user may do it.
func Difference(ctx context.Context, tx pgx.Tx, tenant, user uuid.UUID, department *uuid.UUID, have, want []uuid.UUID) (add, remove []uuid.UUID, err error) {
	for _, id := range want {
		if !slices.Contains(have, id) && !slices.Contains(add, id) {
			add = append(add, id)
		}
	}
	for _, id := range have {
		if !slices.Contains(want, id) {
			remove = append(remove, id)
		}
	}
	if len(add) == 0 && len(remove) == 0 {
		return nil, nil, nil
	}
	if len(have)+len(add)-len(remove) > maxPerDoc {
		return nil, nil, httpapi.Invalid("A document can have up to 50 tags.")
	}
	c := call{ctx, tx, tenant, user}
	restricted, err := c.restrictedTags() //nolint:contextcheck // call carries the context
	if err != nil {
		return nil, nil, err
	}
	var fit, locked int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM tags t WHERE t.tenant_id = $1 AND t.id = ANY ($4) AND `+usable, tenant, department, restricted, add).Scan(&fit); err != nil {
		return nil, nil, err
	}
	if fit != len(add) {
		return nil, nil, httpapi.Invalid("One of the tags does not exist, is switched off, belongs to another department, or is only for some people.")
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM tags WHERE tenant_id = $1 AND id = ANY ($2) AND restricted AND id <> ALL ($3)`, tenant, remove, restricted).Scan(&locked); err != nil {
		return nil, nil, err
	}
	if locked > 0 {
		return nil, nil, errForbidden
	}
	return add, remove, nil
}

// lock keeps tags from being merged or deleted while documents get them: the old one would
// come back.
func lock(ctx context.Context, tx pgx.Tx, function string, tenant uuid.UUID) error {
	_, err := tx.Exec(ctx, `SELECT `+function+`(hashtextextended('tags ' || $1::text, 0))`, tenant.String())
	return err
}

// Add puts tags on a document. If one was merged meanwhile, the other one takes its place;
// one that was deleted is left out. The worker calls it too.
func Add(ctx context.Context, tx pgx.Tx, tenant, document uuid.UUID, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	if err := lock(ctx, tx, "pg_advisory_xact_lock_shared", tenant); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO document_tags (tenant_id, document_id, tag_id)
		SELECT DISTINCT $1::uuid, $2::uuid, coalesce(merged_into, id) FROM tags WHERE tenant_id = $1 AND id = ANY ($3) ON CONFLICT DO NOTHING`, tenant, document, ids)
	return err
}

// Remove takes tags off a document.
func Remove(ctx context.Context, tx pgx.Tx, tenant, document uuid.UUID, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `DELETE FROM document_tags WHERE tenant_id = $1 AND document_id = $2 AND tag_id = ANY ($3)`, tenant, document, ids)
	return err
}

func noContent(w http.ResponseWriter, err error) error {
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
	}
	return err
}
