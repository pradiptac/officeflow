package workflows

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/audit"
	"github.com/pradiptac/officeflow/services/dms/internal/notifications"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/retention"
)

// facts are what a workflow knows about its document.
type facts struct {
	owner          uuid.UUID
	department     *uuid.UUID
	departments    []string // also those above
	classification string
	fields         map[string]any
}

// active is a step that has begun and was not undone.
type active struct {
	id        uuid.UUID
	state     string // active or done
	mode      string
	quorum    int
	missing   int
	branch    *int
	escalated bool
}

type task struct {
	id             uuid.UUID
	step           *uuid.UUID
	kind           string
	user, meantFor uuid.UUID
	position       int
	escalated      bool
	state          string
	from           *uuid.UUID // who gives it to them; nil: the workflow
}

// run is one instance inside a transaction that has locked it. Whatever is done to it
// happens completely or not at all, and never twice at the same moment.
type run struct {
	context.Context
	pgx.Tx
	tenant    uuid.UUID
	actor     *uuid.UUID // nil: the DMS itself
	id        uuid.UUID
	document  uuid.UUID
	version   int // of the document
	round     int
	state     string
	startedBy uuid.UUID
	workflow  Definition
	facts     facts
	steps     map[string]*active
}

// load locks an instance and reads it.
func load(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, actor *uuid.UUID, id uuid.UUID) (*run, error) {
	r := &run{Context: ctx, Tx: tx, tenant: tenant, actor: actor, id: id, steps: map[string]*active{}}
	err := tx.QueryRow(ctx, `SELECT i.document_id, i.document_version, i.round, i.state, i.started_by, v.definition FROM workflow_instances i
		JOIN workflow_template_versions v ON v.tenant_id = i.tenant_id AND v.template_id = i.template_id AND v.number = i.template_version
		WHERE i.tenant_id = $1 AND i.id = $2 FOR UPDATE OF i`, tenant, id).Scan(&r.document, &r.version, &r.round, &r.state, &r.startedBy, &r.workflow)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpapi.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT key, id, state, mode, quorum, missing, branch, escalated_at IS NOT NULL FROM workflow_steps
		WHERE tenant_id = $1 AND instance_id = $2 AND state IN ('active', 'done')`, tenant, id)
	if err != nil {
		return nil, err
	}
	var key string
	var a active
	if _, err := pgx.ForEachRow(rows, []any{&key, &a.id, &a.state, &a.mode, &a.quorum, &a.missing, &a.branch, &a.escalated}, func() error {
		one := a
		r.steps[key] = &one
		a.branch = nil
		return nil
	}); err != nil {
		return nil, err
	}
	return r, r.look() //nolint:contextcheck // a run is a context
}

// look reads the facts about the document. While the workflow runs, nobody changes them.
func (r *run) look() error {
	return r.QueryRow(r, `
		WITH RECURSIVE place AS (
			SELECT p.id, p.parent_id FROM departments p JOIN documents d ON d.tenant_id = p.tenant_id AND d.department_id = p.id WHERE d.tenant_id = $1 AND d.id = $2
			UNION
			SELECT p.id, p.parent_id FROM departments p JOIN place c ON p.id = c.parent_id WHERE p.tenant_id = $1
		)
		SELECT owner_id, department_id, classification, fields, coalesce((SELECT array_agg(id::text) FROM place), '{}') FROM documents WHERE tenant_id = $1 AND id = $2`,
		r.tenant, r.document).Scan(&r.facts.owner, &r.facts.department, &r.facts.classification, &r.facts.fields, &r.facts.departments)
}

// event adds an entry to the history of the workflow and to the audit log. Comments are
// only in the history.
func (r *run) event(kind, step string, details map[string]any) error {
	if details == nil {
		details = map[string]any{}
	}
	if _, err := r.Exec(r, `INSERT INTO workflow_events (id, tenant_id, instance_id, actor_user_id, kind, step, details) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		uuid.NewV7(), r.tenant, r.id, r.actor, kind, step, details); err != nil {
		return err
	}
	who := audit.System
	if r.actor != nil {
		who = audit.User(*r.actor)
	}
	short := maps.Clone(details)
	delete(short, "comment")
	short["document_id"] = r.document
	if step != "" {
		short["step"] = step
	}
	return audit.Write(r, r.Tx, audit.Event{Tenant: r.tenant, Actor: who, Action: "workflow." + kind, ResourceType: "workflow", ResourceID: r.id.String(), Details: short})
}

// advance begins everything that can begin now, and ends the workflow after its last step.
// It only looks at what is stored, so it can be called again at any time.
func (r *run) advance() error {
	done, err := r.row(r.workflow.Steps)
	if err != nil || !done {
		return err
	}
	state := "completed"
	for key, a := range r.steps {
		if a.state == "done" && r.workflow.step(key).Type == approval {
			state = "approved"
		}
	}
	return r.finish(state)
}

// row works through steps that follow each other and tells whether all are done.
func (r *run) row(steps []Step) (bool, error) {
	for i := range steps {
		if done, err := r.step(&steps[i]); err != nil || !done {
			return false, err
		}
	}
	return true, nil
}

func (r *run) step(s *Step) (bool, error) {
	a := r.steps[s.Key]
	if a == nil {
		var err error
		if a, err = r.begin(s); err != nil {
			return false, err
		}
	}
	if a.state == "done" {
		return true, nil
	}
	done := s.Type == choice || s.Type == parallel
	for i := range s.Branches {
		if s.Type == choice && i != *a.branch {
			continue
		}
		ready, err := r.row(s.Branches[i].Steps)
		if err != nil {
			return false, err
		}
		done = done && ready
	}
	if !done {
		return false, nil
	}
	return true, r.end(s.Key, "done")
}

func (r *run) begin(s *Step) (*active, error) {
	a := &active{id: uuid.NewV7(), state: "active", mode: s.Mode, quorum: s.Quorum}
	var people []assigned
	var due *time.Time
	kind, details := "step_started", map[string]any{}
	switch s.Type {
	case choice:
		for i := range s.Branches {
			if !slices.ContainsFunc(s.Branches[i].If, func(c Condition) bool { return !c.met(&r.facts) }) {
				a.branch = &i
				break
			}
		}
		kind, details["way"] = "way_chosen", s.Branches[*a.branch].Name // the last one has no conditions
	case wait:
		until, err := r.until(s)
		if err != nil {
			return nil, err
		}
		due = &until
		kind, details["until"] = "waiting", until
	case approval, review:
		var err error
		if people, a.missing, err = r.people(s, s.People, s.Mode); err != nil {
			return nil, err
		}
		if s.DueDays > 0 {
			due = new(time.Now().AddDate(0, 0, s.DueDays))
			details["due"] = due
		}
		details["people"] = people
		if a.missing > 0 {
			details["missing"] = a.missing
		}
	}
	if _, err := r.Exec(r, `INSERT INTO workflow_steps (id, tenant_id, instance_id, round, key, name, type, mode, quorum, missing, branch, due_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		a.id, r.tenant, r.id, r.round, s.Key, s.Name, s.Type, a.mode, a.quorum, a.missing, a.branch, due); err != nil {
		return nil, err
	}
	r.steps[s.Key] = a
	if s.Type != parallel {
		if err := r.event(kind, s.Key, details); err != nil {
			return nil, err
		}
	}
	if due != nil {
		if _, err := r.Exec(r, `INSERT INTO workflow_timers (tenant_id, step_id, instance_id, fires_at) VALUES ($1, $2, $3, $4)`, r.tenant, a.id, r.id, due); err != nil {
			return nil, err
		}
	}
	if a.missing > 0 {
		if err := r.stuck(a); err != nil {
			return nil, err
		}
	}
	return a, r.assign(s, a, people)
}

// stuck asks those for help who manage the workflows there.
func (r *run) stuck(a *active) error {
	who, err := access.Who(r, r.Tx, r.tenant, access.ManageWorkflows, r.facts.department)
	if err != nil {
		return err
	}
	return r.tell(notifications.Stuck, notifications.About{Step: &a.id}, who...)
}

// tell writes a message in the same transaction as everything else.
func (r *run) tell(kind string, about notifications.About, users ...uuid.UUID) error {
	about.Document, about.Instance = r.document, &r.id
	return notifications.Tell(r, r.Tx, r.tenant, r.actor, kind, about, users...)
}

// until tells when a wait ends: some days from now, or when the day in the field begins. An
// empty field, or a day that has passed, does not hold anything up.
func (r *run) until(s *Step) (time.Time, error) {
	now := time.Now()
	if s.Until == "" {
		return now.AddDate(0, 0, s.Days), nil
	}
	value, _ := r.facts.fields[s.Until].(string)
	if value == "" {
		return now, nil
	}
	var at time.Time
	err := r.QueryRow(r, `SELECT CASE WHEN length($2::text) = 10 THEN $2::text::timestamp AT TIME ZONE coalesce((SELECT time_zone FROM document_settings WHERE tenant_id = $1), 'UTC') ELSE $2::text::timestamptz END`,
		r.tenant, value).Scan(&at)
	return at, err
}

func (r *run) assign(s *Step, a *active, people []assigned) error {
	kind := map[string]string{approval: "approve", review: "review"}[s.Type]
	for i, p := range people {
		state := "open"
		if a.mode == inOrder && !a.escalated && i > 0 {
			state = "waiting"
		}
		if err := r.give(task{step: &a.id, kind: kind, user: p.User, meantFor: p.For, position: i, escalated: a.escalated, state: state}); err != nil {
			return err
		}
	}
	return nil
}

func (r *run) give(t task) error {
	t.id = uuid.NewV7()
	if _, err := r.Exec(r, `INSERT INTO workflow_tasks (id, tenant_id, instance_id, step_id, kind, user_id, for_user_id, position, escalated, state) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		t.id, r.tenant, r.id, t.step, t.kind, t.user, t.meantFor, t.position, t.escalated, t.state); err != nil || t.state != "open" {
		return err
	}
	return r.ask(t)
}

// ask tells somebody that they have a task now.
func (r *run) ask(t task) error {
	return r.tell(notifications.Task, notifications.About{Step: t.step, Task: &t.id, From: t.from}, t.user)
}

func (r *run) tasks(where string, args ...any) ([]task, error) {
	rows, err := r.Query(r, `SELECT id, step_id, kind, user_id, for_user_id, position, escalated, state FROM workflow_tasks
		WHERE tenant_id = $1 AND instance_id = $2 AND `+where+` ORDER BY position, id`, append([]any{r.tenant, r.id}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (t task, err error) {
		return t, row.Scan(&t.id, &t.step, &t.kind, &t.user, &t.meantFor, &t.position, &t.escalated, &t.state)
	})
}

func (r *run) setTask(id uuid.UUID, state, comment string) error {
	_, err := r.Exec(r, `UPDATE workflow_tasks SET state = $3::text, comment = $4, ended_at = CASE WHEN $3 = 'open' THEN NULL ELSE now() END WHERE tenant_id = $1 AND id = $2`, r.tenant, id, state, comment)
	return err
}

// end closes a step together with its open tasks and its timer.
func (r *run) end(key, state string) error {
	a := r.steps[key]
	for _, statement := range []string{
		`UPDATE workflow_steps SET state = $3, ended_at = coalesce(ended_at, now()) WHERE tenant_id = $1 AND id = $2`,
		`UPDATE workflow_tasks SET state = 'closed', ended_at = now() WHERE tenant_id = $1 AND step_id = $2 AND state IN ('waiting', 'open') AND $3 <> ''`,
		`DELETE FROM workflow_timers WHERE tenant_id = $1 AND step_id = $2 AND $3 <> ''`,
	} {
		if _, err := r.Exec(r, statement, r.tenant, a.id, state); err != nil {
			return err
		}
	}
	if state == "done" {
		a.state = "done"
	} else {
		delete(r.steps, key)
	}
	return nil
}

// decided looks at a step after an answer.
func (r *run) decided(s *Step) error {
	a := r.steps[s.Key]
	all, err := r.tasks(`step_id = $3 AND state <> 'closed'`, a.id)
	if err != nil {
		return err
	}
	mode := a.mode
	if a.escalated { // now only those count who got the step instead
		mode = anyOf
		all = slices.DeleteFunc(all, func(t task) bool { return !t.escalated })
	}
	agreed, against, open, next := 0, "", 0, (*task)(nil)
	for i, t := range all {
		switch t.state {
		case "approved", "reviewed":
			agreed++
		case "returned": // a correction is less final than the end
			against = "returned"
		case "rejected":
			if against == "" {
				against = "rejected"
			}
		case "waiting":
			if next == nil {
				next = &all[i]
			}
			open++
		default:
			open++
		}
	}
	switch mode {
	case anyOf:
		if against == "" && agreed > 0 {
			return r.done(s)
		}
	case quorum:
		if agreed >= a.quorum {
			return r.done(s)
		}
		if agreed+open >= a.quorum {
			return nil // still possible
		}
	default:
		if against == "" && open == 0 && a.missing == 0 {
			return r.done(s)
		}
		if against == "" && next != nil && !slices.ContainsFunc(all, func(t task) bool { return t.state == "open" }) {
			if err := r.setTask(next.id, "open", ""); err != nil {
				return err
			}
			return r.ask(*next)
		}
	}
	if against != "" {
		return r.refused(s, against)
	}
	return nil
}

func (r *run) done(s *Step) error {
	if err := r.end(s.Key, "done"); err != nil {
		return err
	}
	if err := r.event("step_done", s.Key, nil); err != nil {
		return err
	}
	return r.advance()
}

// refused ends the workflow, or sends the document back to the author or an earlier step.
func (r *run) refused(s *Step, how string) error {
	if err := r.end(s.Key, "refused"); err != nil {
		return err
	}
	switch {
	case how == "rejected":
		return r.finish("rejected")
	case s.SendBack == author:
		return r.returnToAuthor(s.Key)
	}
	for _, key := range from(r.workflow.Steps, s.SendBack) {
		if r.steps[key] != nil {
			if err := r.end(key, "stopped"); err != nil {
				return err
			}
		}
	}
	if err := r.event("sent_back", s.Key, map[string]any{"to": s.SendBack}); err != nil {
		return err
	}
	return r.advance()
}

// returnToAuthor lets the author correct the document. Then everybody decides again,
// because nobody has seen what was changed.
func (r *run) returnToAuthor(key string) error {
	if err := r.stop(); err != nil {
		return err
	}
	if err := r.set("returned"); err != nil {
		return err
	}
	who := r.startedBy
	if able, err := r.able([]uuid.UUID{r.startedBy, r.facts.owner}, true); err != nil {
		return err
	} else if len(able) > 0 {
		who = able[0]
	}
	if err := r.give(task{kind: "correct", user: who, meantFor: who, state: "open"}); err != nil {
		return err
	}
	return r.event("sent_back", key, map[string]any{"to": author, "user": who})
}

// stop ends all steps, also those that are done, and all open tasks.
func (r *run) stop() error {
	for _, key := range slices.Sorted(maps.Keys(r.steps)) {
		if r.steps[key].state == "done" {
			if _, err := r.Exec(r, `UPDATE workflow_steps SET state = 'stopped' WHERE tenant_id = $1 AND id = $2`, r.tenant, r.steps[key].id); err != nil {
				return err
			}
			delete(r.steps, key)
		} else if err := r.end(key, "stopped"); err != nil {
			return err
		}
	}
	_, err := r.Exec(r, `UPDATE workflow_tasks SET state = 'closed', ended_at = now() WHERE tenant_id = $1 AND instance_id = $2 AND state IN ('waiting', 'open')`, r.tenant, r.id)
	return err
}

func (r *run) set(state string) error {
	r.state = state
	_, err := r.Exec(r, `UPDATE workflow_instances SET state = $3::text, round = $4, document_version = $5, ended_at = CASE WHEN $3 IN ('running', 'returned') THEN NULL ELSE now() END
		WHERE tenant_id = $1 AND id = $2`, r.tenant, r.id, state, r.round, r.version)
	return err
}

// finish ends the workflow. What was done stays done.
func (r *run) finish(state string) error {
	for _, key := range slices.Sorted(maps.Keys(r.steps)) {
		if r.steps[key].state == "active" {
			if err := r.end(key, "stopped"); err != nil {
				return err
			}
		}
	}
	if _, err := r.Exec(r, `UPDATE workflow_tasks SET state = 'closed', ended_at = now() WHERE tenant_id = $1 AND instance_id = $2 AND state IN ('waiting', 'open')`, r.tenant, r.id); err != nil {
		return err
	}
	if err := r.set(state); err != nil {
		return err
	}
	if r.workflow.Archive && (state == "approved" || state == "completed") {
		if err := retention.Archive(r, r.Tx, r.tenant, r.document, r.actor, map[string]any{"workflow_id": r.id}); err != nil {
			return err
		}
	}
	if err := r.tell(notifications.Finished, notifications.About{}, r.startedBy, r.facts.owner); err != nil {
		return err
	}
	return r.event("finished", "", map[string]any{"state": state, "version": r.version})
}

var (
	errPending = &httpapi.Problem{Status: http.StatusConflict, Code: "VERSION_PENDING", Message: "A new version of this document is still being checked. Try again in a moment."}
	errNoSteps = httpapi.Invalid("A workflow needs at least one step.")
)

// settled takes the current version of the document as the one to decide about. The caller
// has locked the document.
func (r *run) settled() error {
	var pending bool
	err := r.QueryRow(r, `SELECT d.current_version, EXISTS (SELECT FROM document_requests q JOIN uploads u ON u.tenant_id = q.tenant_id AND u.id = q.upload_id
			WHERE q.tenant_id = $1 AND q.document_id = $2 AND u.state IN ('waiting', 'checking')) FROM documents d WHERE d.tenant_id = $1 AND d.id = $2`,
		r.tenant, r.document).Scan(&r.version, &pending)
	if err == nil && pending {
		err = errPending
	}
	return err
}

// again starts the next round after a correction.
func (r *run) again() error {
	if err := r.settled(); err != nil {
		return err
	}
	if err := r.look(); err != nil {
		return err
	}
	r.round++
	if err := r.set("running"); err != nil {
		return err
	}
	return r.advance()
}

// ring is what the worker does when the timer of a step has ended.
func (r *run) ring(step uuid.UUID) error {
	tag, err := r.Exec(r, `DELETE FROM workflow_timers WHERE tenant_id = $1 AND step_id = $2 AND fires_at <= now()`, r.tenant, step)
	if err != nil || tag.RowsAffected() == 0 { // another worker was faster, or the step has ended
		return err
	}
	var s *Step
	for key, a := range r.steps {
		if a.id == step && a.state == "active" {
			s = r.workflow.step(key)
		}
	}
	if s == nil {
		return nil
	}
	if s.Type == wait {
		if err := r.end(s.Key, "done"); err != nil {
			return err
		}
		if err := r.event("wait_over", s.Key, nil); err != nil {
			return err
		}
		return r.advance()
	}
	return r.overdue(s)
}

// overdue gives the step to the people of the escalation, if there are any. One of them
// decides for all who have not done it. The answers so far stay in the history.
func (r *run) overdue(s *Step) error {
	a := r.steps[s.Key]
	if len(s.EscalateTo) == 0 {
		return r.late(s, nil)
	}
	people, _, err := r.people(s, s.EscalateTo, anyOf)
	if err != nil {
		return err
	}
	before, err := r.tasks(`step_id = $3 AND state NOT IN ('waiting', 'open', 'closed')`, a.id)
	if err != nil {
		return err
	}
	people = slices.DeleteFunc(people, func(p assigned) bool { // has answered already
		return slices.ContainsFunc(before, func(t task) bool { return t.user == p.User })
	})
	if len(people) == 0 {
		return r.late(s, map[string]any{"people": people})
	}
	if _, err := r.Exec(r, `UPDATE workflow_tasks SET state = 'closed', ended_at = now() WHERE tenant_id = $1 AND step_id = $2 AND state IN ('waiting', 'open')`, r.tenant, a.id); err != nil {
		return err
	}
	if _, err := r.Exec(r, `UPDATE workflow_steps SET escalated_at = now(), missing = 0 WHERE tenant_id = $1 AND id = $2`, r.tenant, a.id); err != nil {
		return err
	}
	a.escalated, a.missing = true, 0
	if err := r.event("escalated", s.Key, map[string]any{"people": people}); err != nil {
		return err
	}
	return r.assign(s, a, people)
}

// late reminds those who have not answered, and tells the person who has started it.
func (r *run) late(s *Step, details map[string]any) error {
	a := r.steps[s.Key]
	open, err := r.tasks(`step_id = $3 AND state = 'open'`, a.id)
	if err != nil {
		return err
	}
	for _, t := range open {
		if err := r.tell(notifications.Overdue, notifications.About{Step: &a.id, Task: &t.id}, t.user); err != nil {
			return err
		}
	}
	if !slices.ContainsFunc(open, func(t task) bool { return t.user == r.startedBy }) {
		if err := r.tell(notifications.Overdue, notifications.About{Step: &a.id}, r.startedBy); err != nil {
			return err
		}
	}
	return r.event("overdue", s.Key, details)
}
