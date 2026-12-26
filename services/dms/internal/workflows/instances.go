package workflows

import (
	"errors"
	"net/http"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/documents"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/text"
)

var (
	errRunning   = problem(http.StatusConflict, "IN_WORKFLOW", "A workflow is already running for this document.")
	errEnded     = problem(http.StatusConflict, "WORKFLOW_ENDED", "This workflow has ended.")
	errClosed    = problem(http.StatusConflict, "TASK_CLOSED", "This task is already done or no longer needed.")
	errNotYet    = problem(http.StatusConflict, "NOT_YOUR_TURN", "Others have to decide first.")
	errArchived  = problem(http.StatusConflict, "ARCHIVED", "This document is in the archive. No workflow can start there.")
	errInTrash   = problem(http.StatusConflict, "DOCUMENT_IN_TRASH", "This document is in the trash. Restore it first.")
	errHasTask   = problem(http.StatusConflict, "HAS_TASK", "This person already has a part in this step. Everybody has one voice.")
	errUnable    = httpapi.Invalid("This person cannot do this: they are not active, may not see the document, or are its author.")
	errNoComment = httpapi.Invalid("Say why, in a comment.")
	errNotUsable = httpapi.Invalid("This workflow does not exist, is switched off, or is for another kind of document.")
)

type person struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type document struct {
	ID     uuid.UUID `json:"id"`
	Number string    `json:"number"`
	Title  string    `json:"title"`
}

// Instance is one workflow of one document.
type Instance struct {
	ID              uuid.UUID  `json:"id"`
	Name            string     `json:"name"` // of the workflow
	TemplateID      uuid.UUID  `json:"template_id"`
	Version         int        `json:"version"` // of the workflow
	Document        document   `json:"document"`
	DocumentVersion int        `json:"document_version"`
	State           string     `json:"state"`
	Round           int        `json:"round"`
	StartedBy       person     `json:"started_by"`
	StartedAt       time.Time  `json:"started_at"`
	EndedAt         *time.Time `json:"ended_at"`
	Overdue         bool       `json:"overdue"`
	NeedsHelp       bool       `json:"needs_help"` // it cannot go on until somebody who manages workflows acts
	department      *uuid.UUID
}

const name = `coalesce(nullif(u.display_name, ''), u.email)`

const overdue = `EXISTS (SELECT FROM workflow_steps s WHERE s.tenant_id = i.tenant_id AND s.instance_id = i.id AND s.state = 'active' AND s.type <> 'wait' AND s.due_at <= now())`

// Nobody was found, or all who are left have gone, or somebody is gone whose answer is needed.
const needsHelp = `(i.ended_at IS NULL AND (
	EXISTS (SELECT FROM workflow_steps s WHERE s.tenant_id = i.tenant_id AND s.instance_id = i.id AND s.state = 'active' AND s.type IN ('approval', 'review') AND (s.missing > 0
		OR NOT EXISTS (SELECT FROM workflow_tasks k JOIN users p ON p.tenant_id = k.tenant_id AND p.id = k.user_id WHERE k.tenant_id = s.tenant_id AND k.step_id = s.id AND k.state = 'open' AND p.status <> 'disabled')))
	OR EXISTS (SELECT FROM workflow_tasks k JOIN users p ON p.tenant_id = k.tenant_id AND p.id = k.user_id LEFT JOIN workflow_steps s ON s.tenant_id = k.tenant_id AND s.id = k.step_id
		WHERE k.tenant_id = i.tenant_id AND k.instance_id = i.id AND k.state IN ('waiting', 'open') AND p.status = 'disabled' AND (s.id IS NULL OR s.mode <> 'any' AND s.escalated_at IS NULL))))`

func (c call) find(where string, args ...any) ([]Instance, error) {
	rows, err := c.Query(c, `
		SELECT i.id, t.name, i.template_id, i.template_version, d.id, d.number, d.title, d.department_id, i.document_version, i.state, i.round,
			i.started_by, `+name+`, i.started_at, i.ended_at, `+overdue+`, `+needsHelp+`
		FROM workflow_instances i
		JOIN workflow_templates t ON t.tenant_id = i.tenant_id AND t.id = i.template_id
		JOIN documents d ON d.tenant_id = i.tenant_id AND d.id = i.document_id
		JOIN users u ON u.tenant_id = i.tenant_id AND u.id = i.started_by
		WHERE i.tenant_id = $1 AND `+where, append([]any{c.tenant}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (i Instance, err error) {
		return i, row.Scan(&i.ID, &i.Name, &i.TemplateID, &i.Version, &i.Document.ID, &i.Document.Number, &i.Document.Title, &i.department, &i.DocumentVersion, &i.State, &i.Round,
			&i.StartedBy.ID, &i.StartedBy.Name, &i.StartedAt, &i.EndedAt, &i.Overdue, &i.NeedsHelp)
	})
}

func (s *Service) ofDocument(w http.ResponseWriter, r *http.Request) error {
	var found []Instance
	if err := s.in(r, func(c call) error {
		id, err := httpapi.PathID(r, "id")
		if err != nil {
			return err
		}
		if _, err := documents.Visible(c, c.Tx, c.tenant, c.user, id); err != nil {
			return err
		}
		found, err = c.find(`i.document_id = $2 ORDER BY i.id DESC LIMIT 200`, id)
		return err
	}); err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"instances": found})
	return nil
}

// start begins a workflow. Whoever may edit the document can do it.
func (s *Service) start(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		WorkflowID uuid.UUID `json:"workflow_id"`
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	var started []Instance
	if err := s.in(r, func(c call) error {
		if _, err := documents.Visible(c, c.Tx, c.tenant, c.user, id); err != nil {
			return err
		}
		if state, err := access.InWorkflow(c, c.Tx, c.tenant, id); err != nil {
			return err
		} else if state != "" {
			return errRunning
		}
		d, err := documents.Visible(c, c.Tx, c.tenant, c.user, id) // now nobody else changes it
		switch {
		case err != nil:
			return err
		case !d.CanEdit:
			return errForbidden
		case d.DeletedAt != nil:
			return errInTrash
		case d.ArchivedAt != nil:
			return errArchived
		}
		t, err := c.template(in.WorkflowID, "")
		if errors.Is(err, httpapi.ErrNotFound) || err == nil && (!t.Active || t.Version == nil || t.Definition.TemplateID != nil && (d.Template == nil || d.Template.ID != *t.Definition.TemplateID)) {
			return errNotUsable
		}
		if err != nil {
			return err
		}
		run := &run{Context: c, Tx: c.Tx, tenant: c.tenant, actor: &c.user, id: uuid.NewV7(), document: id, round: 1, state: "running", startedBy: c.user, workflow: *t.Definition, steps: map[string]*active{}}
		if err := run.settled(); err != nil {
			return err
		}
		if err := run.look(); err != nil {
			return err
		}
		if _, err := c.Exec(c, `INSERT INTO workflow_instances (id, tenant_id, document_id, template_id, template_version, document_version, started_by) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			run.id, c.tenant, id, t.ID, t.Version, run.version, c.user); err != nil {
			return err
		}
		if err := run.event("started", "", map[string]any{"workflow": t.Name, "workflow_version": t.Version, "version": run.version}); err != nil {
			return err
		}
		if err := run.advance(); err != nil {
			return err
		}
		started, err = c.find(`i.id = $2`, run.id)
		return err
	}); err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusCreated, started[0])
	return nil
}

// instances lists what the user looks after with workflows.manage, the newest first.
func (s *Service) instances(w http.ResponseWriter, r *http.Request) error {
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
	condition := `true`
	switch r.URL.Query().Get("show") {
	case "", "running":
		condition = `i.ended_at IS NULL`
	case "needs_help":
		condition = needsHelp
	case "overdue":
		condition = overdue
	case "all":
	default:
		return httpapi.Invalid("show must be running, needs_help, overdue or all.")
	}
	var found []Instance
	if err := s.in(r, func(c call) error {
		everywhere, err := c.mayManage(nil)
		if err != nil {
			return err
		}
		allowed, err := access.Departments(c, c.Tx, c.tenant, c.user, access.ManageWorkflows)
		if err != nil {
			return err
		}
		departments := allowed[access.ManageWorkflows]
		if !everywhere && len(departments) == 0 {
			return errForbidden
		}
		ids := []uuid.UUID{}
		for id := range departments {
			ids = append(ids, id)
		}
		found, err = c.find(`(d.department_id = ANY ($2) OR d.department_id IS NULL AND $3) AND ($4::uuid IS NULL OR i.id < $4) AND `+condition+` ORDER BY i.id DESC LIMIT $5`, ids, everywhere, last, limit+1)
		return err
	}); err != nil {
		return err
	}
	found, next := httpapi.Cut(found, limit, func(i Instance) string { return i.ID.String() })
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"instances": found, "next_cursor": next})
	return nil
}

// Task is what one person has to do, or has done.
type Task struct {
	ID        uuid.UUID  `json:"id"`
	Kind      string     `json:"kind"`
	User      person     `json:"user"`
	For       *person    `json:"for"` // whom they stand in for
	State     string     `json:"state"`
	Escalated bool       `json:"escalated"`
	Comment   string     `json:"comment"`
	CreatedAt time.Time  `json:"created_at"`
	EndedAt   *time.Time `json:"ended_at"`
}

// StepState is a step that has begun.
type StepState struct {
	ID        uuid.UUID  `json:"id"`
	Round     int        `json:"round"`
	Key       string     `json:"key"`
	Name      string     `json:"name"`
	Type      string     `json:"type"`
	State     string     `json:"state"`
	Way       *int       `json:"way"` // of a choice, from 0
	Missing   int        `json:"missing"`
	DueAt     *time.Time `json:"due_at"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at"`
	Tasks     []Task     `json:"tasks"`
}

// Event is one entry of the history.
type Event struct {
	At      time.Time      `json:"at"`
	Actor   *person        `json:"actor"` // null: the DMS itself
	Kind    string         `json:"kind"`
	Step    string         `json:"step"`
	Details map[string]any `json:"details"`
}

// visible returns an instance to those who see its document or manage workflows there.
func (c call) visible(id uuid.UUID) (i Instance, d *documents.Document, manager bool, err error) {
	found, err := c.find(`i.id = $2`, id)
	if err != nil {
		return i, nil, false, err
	}
	if len(found) == 0 {
		return i, nil, false, httpapi.ErrNotFound
	}
	if manager, err = c.mayManage(found[0].department); err != nil {
		return i, nil, false, err
	}
	switch seen, err := documents.Visible(c, c.Tx, c.tenant, c.user, found[0].Document.ID); {
	case err == nil:
		d = &seen
	case !errors.Is(err, httpapi.ErrNotFound) || !manager:
		return i, nil, false, err
	}
	return found[0], d, manager, nil
}

func (s *Service) instance(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	out := struct {
		Instance
		Workflow   Definition           `json:"workflow"`
		Steps      []StepState          `json:"steps"`
		Correction []Task               `json:"corrections"`
		Events     []Event              `json:"events"`
		Names      map[uuid.UUID]string `json:"names"`    // of the people in the details of the events
		CanOpen    bool                 `json:"can_open"` // the document
		CanCancel  bool                 `json:"can_cancel"`
		CanManage  bool                 `json:"can_manage"`
	}{Correction: []Task{}, Names: map[uuid.UUID]string{}}
	if err := s.in(r, func(c call) error {
		var d *documents.Document
		if out.Instance, d, out.CanManage, err = c.visible(id); err != nil {
			return err
		}
		out.CanOpen = d != nil
		out.CanCancel = out.EndedAt == nil && (out.CanManage || d != nil && d.CanManage)
		if err := c.QueryRow(c, `SELECT definition FROM workflow_template_versions WHERE tenant_id = $1 AND template_id = $2 AND number = $3`, c.tenant, out.TemplateID, out.Version).Scan(&out.Workflow); err != nil {
			return err
		}
		rows, err := c.Query(c, `SELECT id, round, key, name, type, state, branch, missing, due_at, started_at, ended_at FROM workflow_steps WHERE tenant_id = $1 AND instance_id = $2 ORDER BY id`, c.tenant, id)
		if err != nil {
			return err
		}
		if out.Steps, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (s StepState, err error) {
			s.Tasks = []Task{}
			return s, row.Scan(&s.ID, &s.Round, &s.Key, &s.Name, &s.Type, &s.State, &s.Way, &s.Missing, &s.DueAt, &s.StartedAt, &s.EndedAt)
		}); err != nil {
			return err
		}
		if err := c.readTasks(id, func(step *uuid.UUID, t Task) {
			if step == nil {
				out.Correction = append(out.Correction, t)
				return
			}
			i := slices.IndexFunc(out.Steps, func(s StepState) bool { return s.ID == *step })
			out.Steps[i].Tasks = append(out.Steps[i].Tasks, t)
		}); err != nil {
			return err
		}
		out.Events, err = c.events(id, out.Names)
		return err
	}); err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (c call) readTasks(instance uuid.UUID, add func(step *uuid.UUID, t Task)) error {
	rows, err := c.Query(c, `SELECT k.step_id, k.id, k.kind, k.user_id, `+name+`, k.for_user_id, coalesce(nullif(f.display_name, ''), f.email), k.state, k.escalated, k.comment, k.created_at, k.ended_at
		FROM workflow_tasks k JOIN users u ON u.tenant_id = k.tenant_id AND u.id = k.user_id JOIN users f ON f.tenant_id = k.tenant_id AND f.id = k.for_user_id
		WHERE k.tenant_id = $1 AND k.instance_id = $2 ORDER BY k.position, k.id`, c.tenant, instance)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var step *uuid.UUID
		var t Task
		var other person
		if err := rows.Scan(&step, &t.ID, &t.Kind, &t.User.ID, &t.User.Name, &other.ID, &other.Name, &t.State, &t.Escalated, &t.Comment, &t.CreatedAt, &t.EndedAt); err != nil {
			return err
		}
		if other.ID != t.User.ID {
			t.For = &other
		}
		add(step, t)
	}
	return rows.Err()
}

// events returns the history, and in names all people that its details mention.
func (c call) events(instance uuid.UUID, names map[uuid.UUID]string) ([]Event, error) {
	rows, err := c.Query(c, `SELECT e.occurred_at, e.actor_user_id, `+name+`, e.kind, e.step, e.details FROM workflow_events e
		LEFT JOIN users u ON u.tenant_id = e.tenant_id AND u.id = e.actor_user_id WHERE e.tenant_id = $1 AND e.instance_id = $2 ORDER BY e.id`, c.tenant, instance)
	if err != nil {
		return nil, err
	}
	events, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (e Event, err error) {
		var id *uuid.UUID
		var name *string
		err = row.Scan(&e.At, &id, &name, &e.Kind, &e.Step, &e.Details)
		if id != nil {
			e.Actor = &person{*id, *name}
		}
		return e, err
	})
	if err != nil {
		return nil, err
	}
	rows, err = c.Query(c, `SELECT u.id, `+name+` FROM users u WHERE u.tenant_id = $1 AND u.id::text IN (
		SELECT jsonb_path_query(details, 'strict $.** ? (@.type() == "string")') #>> '{}'
		FROM workflow_events WHERE tenant_id = $1 AND instance_id = $2)`, c.tenant, instance)
	if err != nil {
		return nil, err
	}
	var p person
	_, err = pgx.ForEachRow(rows, []any{&p.ID, &p.Name}, func() error { names[p.ID] = p.Name; return nil })
	return events, err
}

func (s *Service) myTasks(w http.ResponseWriter, r *http.Request) error {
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
	var about *uuid.UUID
	if document := r.URL.Query().Get("document"); document != "" {
		id, err := uuid.Parse(document)
		if err != nil {
			return httpapi.Invalid("document must be the ID of a document.")
		}
		about = &id
	}
	// Open ones begin with the oldest, finished ones with the newest.
	condition, order := `k.state = 'open' AND ($3::uuid IS NULL OR k.id > $3)`, `ASC`
	switch r.URL.Query().Get("show") {
	case "", "open":
	case "done":
		condition, order = `k.state NOT IN ('waiting', 'open', 'closed') AND ($3::uuid IS NULL OR k.id < $3)`, `DESC`
	default:
		return httpapi.Invalid("show must be open or done.")
	}
	type item struct {
		Task
		Instance uuid.UUID  `json:"instance_id"`
		Workflow string     `json:"workflow"`
		Step     string     `json:"step"` // empty: correct the document
		DueAt    *time.Time `json:"due_at"`
		Document document   `json:"document"`
		// What the person can answer.
		CanReject bool `json:"can_reject"`
		CanReturn bool `json:"can_return"`
	}
	var found []item
	if err := s.in(r, func(c call) error {
		scope, err := access.Documents(c, c.Tx, c.tenant, c.user, access.ViewDocuments)
		if err != nil {
			return err
		}
		args := []any{c.tenant, c.user, last, limit + 1, about}
		visible := scope.Where(&args)
		rows, err := c.Query(c, `SELECT k.id, k.kind, k.user_id, `+name+`, k.for_user_id, coalesce(nullif(f.display_name, ''), f.email), k.state, k.escalated, k.comment, k.created_at, k.ended_at,
				k.instance_id, t.name, coalesce(s.name, ''), s.key, s.due_at, d.id, d.number, d.title, v.definition
			FROM workflow_tasks k
			JOIN users u ON u.tenant_id = k.tenant_id AND u.id = k.user_id JOIN users f ON f.tenant_id = k.tenant_id AND f.id = k.for_user_id
			JOIN workflow_instances i ON i.tenant_id = k.tenant_id AND i.id = k.instance_id
			JOIN workflow_templates t ON t.tenant_id = i.tenant_id AND t.id = i.template_id
			JOIN workflow_template_versions v ON v.tenant_id = i.tenant_id AND v.template_id = i.template_id AND v.number = i.template_version
			JOIN documents d ON d.tenant_id = i.tenant_id AND d.id = i.document_id
			LEFT JOIN workflow_steps s ON s.tenant_id = k.tenant_id AND s.id = k.step_id
			WHERE k.tenant_id = $1 AND k.user_id = $2 AND ($5::uuid IS NULL OR d.id = $5) AND `+visible+` AND `+condition+` ORDER BY k.id `+order+` LIMIT $4`, args...)
		if err != nil {
			return err
		}
		found, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (t item, err error) {
			var other person
			var key *string
			var workflow Definition
			if err := row.Scan(&t.ID, &t.Kind, &t.User.ID, &t.User.Name, &other.ID, &other.Name, &t.State, &t.Escalated, &t.Comment, &t.CreatedAt, &t.EndedAt,
				&t.Instance, &t.Workflow, &t.Step, &key, &t.DueAt, &t.Document.ID, &t.Document.Number, &t.Document.Title, &workflow); err != nil {
				return t, err
			}
			if other.ID != t.User.ID {
				t.For = &other
			}
			if key != nil && t.State == "open" {
				step := workflow.step(*key)
				t.CanReject, t.CanReturn = step.CanReject, step.SendBack != ""
			}
			return t, nil
		})
		return err
	}); err != nil {
		return err
	}
	found, next := httpapi.Cut(found, limit, func(t item) string { return t.ID.String() })
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"tasks": found, "next_cursor": next})
	return nil
}

// task locks the instance of a task and reads both. The caller checks what the user may do.
func (c call) task(r *http.Request) (_ *run, _ task, seesDocument, manager bool, _ error) {
	fail := func(err error) (*run, task, bool, bool, error) { return nil, task{}, false, false, err }
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return fail(err)
	}
	var instance uuid.UUID
	err = c.QueryRow(c, `SELECT instance_id FROM workflow_tasks WHERE tenant_id = $1 AND id = $2`, c.tenant, id).Scan(&instance)
	if errors.Is(err, pgx.ErrNoRows) {
		return fail(httpapi.ErrNotFound)
	}
	if err != nil {
		return fail(err)
	}
	run, err := load(c, c.Tx, c.tenant, &c.user, instance)
	if err != nil {
		return fail(err)
	}
	_, d, manager, err := c.visible(instance)
	if err != nil && !errors.Is(err, httpapi.ErrNotFound) {
		return fail(err)
	}
	found, err := run.tasks(`id = $3`, id)
	if err != nil {
		return fail(err)
	}
	return run, found[0], d != nil, manager, nil
}

func cleanComment(s string) (string, error) {
	s, ok := text.Lines(s, 2000)
	if !ok {
		return "", httpapi.Invalid("The comment can have up to 2000 visible characters.")
	}
	return s, nil
}

// decide saves an answer. An empty one means: done, for a review or a correction. A task
// has one answer only, so sending the same one again changes nothing.
func (s *Service) decide(answer string) httpapi.Handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		var in struct{ Comment string }
		if err := httpapi.ReadJSON(w, r, &in); err != nil {
			return err
		}
		comment, err := cleanComment(in.Comment)
		if err != nil {
			return err
		}
		return noContent(w, s.in(r, func(c call) error {
			run, t, seesDocument, _, err := c.task(r)
			if err != nil {
				return err
			}
			if t.user != c.user {
				if !seesDocument {
					return httpapi.ErrNotFound
				}
				return errForbidden
			}
			answer := answer
			if (answer == "") != (t.kind != "approve") {
				return httpapi.Invalid("This task has other answers.")
			}
			if answer == "" {
				answer = map[string]string{"review": "reviewed", "correct": "corrected"}[t.kind]
			}
			switch t.state {
			case answer: // sent twice; maybe this answer has ended the workflow and the access with it
				return nil
			}
			if !seesDocument { // nobody decides about something they cannot look at
				return httpapi.ErrNotFound
			}
			switch t.state {
			case "open":
			case "waiting":
				return errNotYet
			default:
				return errClosed
			}
			if t.kind == "correct" {
				if _, err := access.InWorkflow(c, c.Tx, c.tenant, run.document); err != nil { // locks the document
					return err
				}
				if err := run.setTask(t.id, answer, comment); err != nil {
					return err
				}
				if err := run.event("task_corrected", "", map[string]any{"comment": comment}); err != nil {
					return err
				}
				return run.again()
			}
			step := run.workflow.step(run.key(*t.step))
			if answer == "rejected" && !step.CanReject || answer == "returned" && step.SendBack == "" {
				return httpapi.Invalid("This step does not allow this answer.")
			}
			if comment == "" && (answer == "rejected" || answer == "returned") {
				return errNoComment
			}
			if err := run.setTask(t.id, answer, comment); err != nil {
				return err
			}
			details := map[string]any{"comment": comment, "version": run.version}
			if t.meantFor != t.user {
				details["for"] = t.meantFor
			}
			if err := run.event("task_"+answer, step.Key, details); err != nil {
				return err
			}
			return run.decided(step)
		}))
	}
}

func (r *run) key(step uuid.UUID) string {
	for key, a := range r.steps {
		if a.id == step {
			return key
		}
	}
	return ""
}

// reassign gives an open task to somebody else. Its owner can do it, and those who manage
// workflows. Whom it was meant for stays visible.
func (s *Service) reassign(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		UserID  uuid.UUID `json:"user_id"`
		Comment string
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	comment, err := cleanComment(in.Comment)
	if err != nil {
		return err
	}
	return noContent(w, s.in(r, func(c call) error {
		run, t, seesDocument, manager, err := c.task(r)
		if err != nil {
			return err
		}
		if !seesDocument && !manager {
			return httpapi.ErrNotFound
		}
		if t.user != c.user && !manager {
			return errForbidden
		}
		if t.state != "open" && t.state != "waiting" {
			return errClosed
		}
		if t.user == in.UserID {
			return nil
		}
		if err := run.setTask(t.id, "closed", ""); err != nil {
			return err
		}
		key := ""
		if t.kind == "correct" {
			d, err := documents.Visible(c, c.Tx, c.tenant, in.UserID, run.document)
			if err != nil && !errors.Is(err, httpapi.ErrNotFound) {
				return err
			}
			if err != nil || !d.CanEdit {
				return httpapi.Invalid("This person may not edit the document.")
			}
		} else {
			key = run.key(*t.step)
		}
		if err := c.join(run, key, in.UserID); err != nil {
			return err
		}
		next := t
		next.user, next.from = in.UserID, &c.user
		if err := run.give(next); err != nil {
			return err
		}
		return run.event("reassigned", key, map[string]any{"from": t.user, "user": in.UserID, "for": t.meantFor, "comment": comment})
	}))
}

// join checks that a person can get a part in a step.
func (c call) join(run *run, key string, user uuid.UUID) error {
	allowAuthor := true
	if key != "" {
		allowAuthor = run.workflow.step(key).AllowAuthor
		if has, err := run.tasks(`step_id = $3 AND user_id = $4 AND state <> 'closed'`, run.steps[key].id, user); err != nil {
			return err
		} else if len(has) > 0 {
			return errHasTask
		}
	}
	able, err := run.able([]uuid.UUID{user}, allowAuthor)
	if err == nil && len(able) == 0 {
		err = errUnable
	}
	return err
}

// addPerson gives a part in a running step to one more person, mostly because nobody was
// found for it.
func (s *Service) addPerson(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	stepID, err := httpapi.PathID(r, "step")
	if err != nil {
		return err
	}
	var in struct {
		UserID uuid.UUID `json:"user_id"`
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	return noContent(w, s.in(r, func(c call) error {
		run, err := load(c, c.Tx, c.tenant, &c.user, id)
		if err != nil {
			return err
		}
		if _, _, manager, err := c.visible(id); err != nil {
			return err
		} else if !manager {
			return errForbidden
		}
		key := run.key(stepID)
		if key == "" {
			return httpapi.ErrNotFound
		}
		step, a := run.workflow.step(key), run.steps[key]
		if !step.people() || a.state != "active" {
			return httpapi.ErrNotFound
		}
		if err := c.join(run, key, in.UserID); err != nil {
			return err
		}
		others, err := run.tasks(`step_id = $3`, a.id)
		if err != nil {
			return err
		}
		t := task{step: &a.id, kind: map[string]string{approval: "approve", review: "review"}[step.Type], user: in.UserID, meantFor: in.UserID, escalated: a.escalated, state: "open", from: &c.user}
		for _, o := range others {
			t.position = max(t.position, o.position+1)
			if a.mode == inOrder && !a.escalated && (o.state == "open" || o.state == "waiting") {
				t.state = "waiting"
			}
		}
		if err := run.give(t); err != nil {
			return err
		}
		if _, err := c.Exec(c, `UPDATE workflow_steps SET missing = greatest(missing - 1, 0) WHERE tenant_id = $1 AND id = $2`, c.tenant, a.id); err != nil {
			return err
		}
		return run.event("person_added", key, map[string]any{"user": in.UserID})
	}))
}

// cancel ends a workflow without a result. The owner of the document can do it, and
// everybody else who may manage it or its workflows.
func (s *Service) cancel(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct{ Reason string }
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	reason, err := cleanComment(in.Reason)
	if err != nil {
		return err
	}
	if reason == "" {
		return errNoComment
	}
	return noContent(w, s.in(r, func(c call) error {
		run, err := load(c, c.Tx, c.tenant, &c.user, id)
		if err != nil {
			return err
		}
		_, d, manager, err := c.visible(id)
		if err != nil {
			return err
		}
		if !manager && !d.CanManage {
			return errForbidden
		}
		switch run.state {
		case "cancelled": // sent twice
			return nil
		case "running", "returned":
		default:
			return errEnded
		}
		if err := run.event("cancelled", "", map[string]any{"comment": reason}); err != nil {
			return err
		}
		return run.finish("cancelled")
	}))
}

// Absence says who gets new tasks while somebody is away.
type Absence struct {
	Deputy   person `json:"deputy"`
	FirstDay string `json:"first_day"` // like 2026-12-31, in the time zone of the tenant
	LastDay  string `json:"last_day"`
}

// absent runs f if the user may read or change the absence of the person in the address:
// their own, or with workflows.manage that of everybody.
func (s *Service) absent(r *http.Request, f func(c call, id uuid.UUID) error) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.in(r, func(c call) error {
		if id != c.user {
			if ok, err := c.mayManage(nil); err != nil {
				return err
			} else if !ok {
				return errForbidden
			}
		}
		return f(c, id)
	})
}

func (s *Service) absence(w http.ResponseWriter, r *http.Request) error {
	var a *Absence
	var who person
	if err := s.absent(r, func(c call, id uuid.UUID) error {
		err := c.QueryRow(c, `SELECT u.id, `+name+` FROM users u WHERE u.tenant_id = $1 AND u.id = $2`, c.tenant, id).Scan(&who.ID, &who.Name)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpapi.ErrNotFound
		}
		if err != nil {
			return err
		}
		var found Absence
		err = c.QueryRow(c, `SELECT a.deputy_id, `+name+`, a.first_day::text, a.last_day::text FROM absences a JOIN users u ON u.tenant_id = a.tenant_id AND u.id = a.deputy_id WHERE a.tenant_id = $1 AND a.user_id = $2`,
			c.tenant, id).Scan(&found.Deputy.ID, &found.Deputy.Name, &found.FirstDay, &found.LastDay)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		a = &found
		return err
	}); err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"user": who, "absence": a})
	return nil
}

func (s *Service) setAbsence(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		DeputyID uuid.UUID `json:"deputy_id"`
		FirstDay string    `json:"first_day"`
		LastDay  string    `json:"last_day"`
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	first, err := time.Parse(time.DateOnly, in.FirstDay)
	last, also := time.Parse(time.DateOnly, in.LastDay)
	if err != nil || also != nil || last.Before(first) {
		return httpapi.Invalid("The days must be dates like 2026-12-31, the last one not before the first one.")
	}
	err = s.absent(r, func(c call, id uuid.UUID) error {
		var ok bool
		if err := c.QueryRow(c, `SELECT count(*) = 2 FROM users WHERE tenant_id = $1 AND id IN ($2, $3) AND status <> 'disabled'`, c.tenant, id, in.DeputyID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return httpapi.Invalid("The deputy must be another active person of your organization.")
		}
		if _, err := c.Exec(c, `INSERT INTO absences (tenant_id, user_id, deputy_id, first_day, last_day) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (tenant_id, user_id) DO UPDATE SET deputy_id = $3, first_day = $4, last_day = $5`, c.tenant, id, in.DeputyID, first, last); err != nil {
			return err
		}
		return c.audit("absence.set", "user", id, map[string]any{"deputy_id": in.DeputyID, "first_day": in.FirstDay, "last_day": in.LastDay})
	})
	return noContent(w, err)
}

func (s *Service) endAbsence(w http.ResponseWriter, r *http.Request) error {
	return noContent(w, s.absent(r, func(c call, id uuid.UUID) error {
		tag, err := c.Exec(c, `DELETE FROM absences WHERE tenant_id = $1 AND user_id = $2`, c.tenant, id)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return c.audit("absence.ended", "user", id, nil)
	}))
}
