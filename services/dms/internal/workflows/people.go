package workflows

import (
	"slices"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
)

const mostPeople = 200 // in one step

// assigned is a person who gets a task, maybe instead of somebody who is away.
type assigned struct {
	User uuid.UUID `json:"user"`
	For  uuid.UUID `json:"for"`
}

// people finds who does a step now. missing counts those that the definition wants but who
// do not exist: the step waits until somebody who manages workflows adds them.
func (r *run) people(s *Step, rules []Rule, mode string) (found []assigned, missing int, err error) {
	var persons []uuid.UUID
	for _, rule := range rules {
		these, err := r.rule(rule, s.AllowAuthor)
		if err != nil {
			return nil, 0, err
		}
		if len(these) == 0 && (mode == allOf || mode == inOrder) {
			missing++
		}
		for _, p := range these {
			if !slices.Contains(persons, p) {
				persons = append(persons, p)
			}
		}
	}
	if len(persons) > mostPeople {
		return nil, 1, nil
	}
	switch mode {
	case anyOf:
		if len(persons) == 0 {
			missing = 1
		}
	case quorum:
		missing = max(0, s.Quorum-len(persons))
	}
	found, err = r.deputies(persons, s.AllowAuthor)
	return found, missing, err
}

// rule returns the people of one rule who can do it, in a stable order.
func (r *run) rule(rule Rule, allowAuthor bool) ([]uuid.UUID, error) {
	switch rule.Type {
	case "user":
		return r.able([]uuid.UUID{*rule.ID}, allowAuthor)
	case "owner":
		return r.able([]uuid.UUID{r.facts.owner}, allowAuthor)
	case "field":
		if v, ok := r.facts.fields[rule.Field].(string); ok {
			if id, err := uuid.Parse(v); err == nil {
				return r.able([]uuid.UUID{id}, allowAuthor)
			}
		}
		return nil, nil
	case "group":
		rows, err := r.Query(r, `SELECT user_id FROM group_members WHERE tenant_id = $1 AND group_id = $2 ORDER BY user_id`, r.tenant, rule.ID)
		if err != nil {
			return nil, err
		}
		members, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return nil, err
		}
		return r.able(members, allowAuthor)
	}

	// Managers: if a department has none who can do it, those of the next one above.
	department := r.facts.department
	if rule.ID != nil {
		department = rule.ID
	}
	rows, err := r.Query(r, `
		WITH RECURSIVE place AS (
			SELECT id, parent_id, 0 AS distance FROM departments WHERE tenant_id = $1 AND id = $2
			UNION ALL
			SELECT d.id, d.parent_id, p.distance + 1 FROM departments d JOIN place p ON d.id = p.parent_id WHERE d.tenant_id = $1
		)
		SELECT array_agg(m.user_id ORDER BY m.user_id) FROM place p JOIN department_members m ON m.tenant_id = $1 AND m.department_id = p.id AND m.manager
		WHERE p.distance >= $3 GROUP BY p.distance ORDER BY p.distance`, r.tenant, department, rule.Up)
	if err != nil {
		return nil, err
	}
	levels, err := pgx.CollectRows(rows, pgx.RowTo[[]uuid.UUID])
	if err != nil {
		return nil, err
	}
	for _, managers := range levels {
		if these, err := r.able(managers, allowAuthor); len(these) > 0 || err != nil {
			return these, err
		}
	}
	return nil, nil
}

// able keeps those who can decide: active, not the author unless allowed, and without a
// role that denies them the document.
func (r *run) able(users []uuid.UUID, allowAuthor bool) ([]uuid.UUID, error) {
	rows, err := r.Query(r, `SELECT id FROM users WHERE tenant_id = $1 AND id = ANY ($2) AND status <> 'disabled'`, r.tenant, users)
	if err != nil {
		return nil, err
	}
	active, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	denied, err := access.Denied(r, r.Tx, r.tenant, users, access.ViewDocuments, r.facts.department)
	if err != nil {
		return nil, err
	}
	var out []uuid.UUID
	for _, u := range users {
		isAuthor := u == r.startedBy || u == r.facts.owner
		if slices.Contains(active, u) && !slices.Contains(denied, u) && (allowAuthor || !isAuthor) {
			out = append(out, u)
		}
	}
	return out, nil
}

// deputies replaces those who are away today. Somebody who already has the step in their own
// name does not get it twice, because one person has one voice. Then it stays with the other.
func (r *run) deputies(persons []uuid.UUID, allowAuthor bool) ([]assigned, error) {
	rows, err := r.Query(r, `SELECT a.user_id, a.deputy_id FROM absences a LEFT JOIN document_settings s ON s.tenant_id = a.tenant_id
		WHERE a.tenant_id = $1 AND (now() AT TIME ZONE coalesce(s.time_zone, 'UTC'))::date BETWEEN a.first_day AND a.last_day`, r.tenant)
	if err != nil {
		return nil, err
	}
	away := map[uuid.UUID]uuid.UUID{}
	var user, deputy uuid.UUID
	if _, err := pgx.ForEachRow(rows, []any{&user, &deputy}, func() error { away[user] = deputy; return nil }); err != nil {
		return nil, err
	}
	taken := slices.Clone(persons)
	out := make([]assigned, len(persons))
	for i, p := range persons {
		out[i] = assigned{p, p}
		instead := p
		for range len(away) { // a deputy can be away too
			if next, ok := away[instead]; ok {
				instead = next
			}
		}
		if _, still := away[instead]; still || slices.Contains(taken, instead) {
			continue
		}
		able, err := r.able([]uuid.UUID{instead}, allowAuthor)
		if err != nil {
			return nil, err
		}
		if len(able) == 1 {
			out[i].User = instead
			taken = append(taken, instead)
		}
	}
	return out, nil
}
