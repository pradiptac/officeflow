package documents_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/workflows"
)

// workflow publishes one. The steps are JSON in which $name stands for the ID of a person.
func (p person) workflow(steps string, template any, people ...person) string {
	p.t.Helper()
	id := p.want("201", "POST", "/workflow-templates", obj{"name": uuid.NewV4().String()})["id"].(string)
	p.draft(id, steps, template, people...)
	p.want("200", "POST", "/workflow-templates/"+id+"/publish", obj{"revision": 2})
	return id
}

func (p person) draft(id, steps string, template any, people ...person) {
	p.t.Helper()
	revision := p.want("200", "GET", "/workflow-templates/"+id, nil)["revision"]
	p.want("204", "PATCH", "/workflow-templates/"+id, obj{"revision": revision, "draft": obj{"template_id": template, "steps": p.steps(steps, people...)}})
}

func (p person) steps(steps string, people ...person) (out []obj) {
	p.t.Helper()
	for i, one := range people {
		steps = strings.ReplaceAll(steps, fmt.Sprintf(`"$%d"`, i+1), `{"type": "user", "id": "`+one.id.String()+`"}`)
	}
	if err := json.Unmarshal([]byte(steps), &out); err != nil {
		p.t.Fatal(err, steps)
	}
	return out
}

func (p person) start(document, workflow string) string {
	p.t.Helper()
	id, _ := p.want("201", "POST", "/documents/"+document+"/workflows", obj{"workflow_id": workflow})["id"].(string)
	return id
}

func (p person) tasks() (out []obj) {
	p.t.Helper()
	for _, t := range p.want("200", "GET", "/workflow-tasks", nil)["tasks"].([]any) {
		out = append(out, t.(obj))
	}
	return out
}

// answer uses the only open task.
func (p person) answer(expected, how string) string {
	p.t.Helper()
	tasks := p.tasks()
	if len(tasks) != 1 {
		p.t.Fatalf("%d open tasks, want 1", len(tasks))
	}
	id := tasks[0]["id"].(string)
	p.want(expected, "POST", "/workflow-tasks/"+id+"/"+how, obj{"comment": "because of " + how})
	return id
}

func (t *tenant) state(instance string) string {
	t.t.Helper()
	i := t.admin.want("200", "GET", "/workflow-instances/"+instance, nil)
	return fmt.Sprint(i["state"], " ", i["round"])
}

// history returns the kinds of the events with their steps.
func (t *tenant) history(instance string) string {
	t.t.Helper()
	var out []string
	for _, e := range t.admin.want("200", "GET", "/workflow-instances/"+instance, nil)["events"].([]any) {
		out = append(out, strings.TrimSuffix(fmt.Sprint(e.(obj)["kind"], ":", e.(obj)["step"]), ":"))
	}
	return strings.Join(out, " ")
}

// work does what a worker does that has just started.
func (s *system) work() {
	s.t.Helper()
	db := s.db.As(s.t, "dms_worker", 2)
	defer db.Close()
	if _, err := workflows.NewWorker(db, slog.New(slog.DiscardHandler)).Look(s.t.Context()); err != nil {
		s.t.Error(err)
	}
}

// later moves all timers into the past.
func (s *system) later() {
	s.db.Exec(s.t, `UPDATE workflow_timers SET fires_at = now() - interval '1 second'`)
	s.db.Exec(s.t, `UPDATE workflow_steps SET due_at = now() - interval '1 second' WHERE due_at IS NOT NULL`)
}

func (t *tenant) people(names ...string) (out []person) {
	for _, n := range names {
		out = append(out, t.person(n))
	}
	return out
}

func TestWorkflowTemplates(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	editor, member := a.person("editor"), a.person("member")
	a.grant(a.role("workflows.manage"), editor, nil, "allow")
	const list = "/workflow-templates"
	member.want("403", "POST", list, obj{"name": "x"})
	member.want("403", "GET", list+"?all=true", nil)
	id := editor.want("201", "POST", list, obj{"name": " Invoice "})["id"].(string)
	path := list + "/" + id
	editor.want("409 NAME_TAKEN", "POST", list, obj{"name": "INVOICE"})
	editor.want("400", "POST", list, obj{"name": ""})
	member.want("404", "GET", path, nil)
	member.want("403", "PATCH", path, obj{"revision": 1})
	member.want("403", "POST", path+"/publish", obj{"revision": 1})
	member.want("403", "DELETE", path, nil)
	if n := len(member.want("200", "GET", list, nil)["workflows"].([]any)); n != 0 {
		t.Error("a member sees a draft")
	}
	editor.want("400", "POST", path+"/publish", obj{"revision": 1}) // no steps

	step := func(more string) obj {
		return obj{"revision": 1, "draft": obj{"steps": editor.steps(`[{"key": "a", "name": "A", "type": "review", "mode": "any", "people": [`+more+`]}]`, member)}}
	}
	for _, wrong := range []string{
		``, `{"type": "user"}`, `{"type": "user", "id": "` + uuid.NewV4().String() + `"}`, `{"type": "group", "id": "` + member.id.String() + `"}`,
		`{"type": "manager", "id": "` + member.id.String() + `"}`, `{"type": "field", "field": "x"}`, `{"type": "owner"}`,
	} {
		editor.want("400", "PATCH", path, step(wrong))
	}
	editor.want("400", "PATCH", path, obj{"revision": 1, "draft": obj{"template_id": uuid.NewV4()}})
	editor.want("204", "PATCH", path, step(`"$1"`))
	editor.want("409 CHANGED_MEANWHILE", "PATCH", path, step(`"$1"`))
	editor.want("409 CHANGED_MEANWHILE", "POST", path+"/publish", obj{"revision": 1})
	s.db.Exec(t, `UPDATE users SET status = 'disabled' WHERE id = $1`, member.id.String())
	editor.want("400", "POST", path+"/publish", obj{"revision": 2}) // somebody has left meanwhile
	s.db.Exec(t, `UPDATE users SET status = 'active' WHERE id = $1`, member.id.String())
	editor.want("200", "POST", path+"/publish", obj{"revision": 2})
	editor.want("409 NOTHING_TO_PUBLISH", "POST", path+"/publish", obj{"revision": 3})
	editor.want("409 WORKFLOW_PUBLISHED", "DELETE", path, nil)
	editor.draft(id, `[]`, nil)
	got := member.want("200", "GET", path, nil)
	if got["version"] != 1.0 || got["draft"] != nil || got["versions"] != nil || got["names"] != nil || len(got["definition"].(obj)["steps"].([]any)) != 1 {
		t.Errorf("a member sees: %v", got)
	}
	if got := editor.want("200", "GET", path, nil); got["draft"] == nil || len(got["versions"].([]any)) != 1 || got["names"].(obj)[member.id.String()] != "member" {
		t.Errorf("an editor sees: %v", got)
	}
	member.want("200", "GET", path+"/versions/1", nil)
	member.want("404", "GET", path+"/versions/2", nil)
	unused := editor.want("201", "POST", list, obj{"name": "x"})["id"].(string)
	editor.want("204", "DELETE", list+"/"+unused, nil)
	document, _ := editor.document2()
	editor.want("204", "PATCH", path, obj{"revision": 4, "active": false})
	editor.want("400", "POST", "/documents/"+document+"/workflows", obj{"workflow_id": id})
}

// document2 registers one as the administrator and hands it over.
func (p person) document2() (id, number string) {
	p.t.Helper()
	id, number = p.admin.document("d "+uuid.NewV4().String()[:8], nil, "confidential")
	p.db.Exec(p.t, `UPDATE documents SET owner_id = $2 WHERE id = $1`, id, p.id.String())
	return id, number
}

func TestSuggestedWorkflow(t *testing.T) {
	s := start(t)
	a, b := s.tenant("acme"), s.tenant("globex")
	kind, other := a.admin.template("Contract", "", ``), a.admin.template("Bill", "", ``)
	const steps = `[{"key": "ok", "name": "Approve", "type": "approval", "mode": "any", "people": ["$1"], "can_reject": true}]`
	general, fitting, foreign := a.admin.workflow(steps, nil, a.admin), a.admin.workflow(steps, kind, a.admin), a.admin.workflow(steps, other, a.admin)
	unpublished := a.admin.want("201", "POST", "/workflow-templates", obj{"name": "Later"})["id"]
	suggest := func(want string, workflow any) {
		t.Helper()
		a.admin.want(want, "PATCH", "/document-templates/"+kind, obj{"revision": a.admin.revisionOf(kind), "draft": obj{"workflow": workflow, "fields": []any{}}})
	}
	for _, wrong := range []any{foreign, unpublished, uuid.NewV7(), b.admin.workflow(steps, nil, b.admin)} {
		suggest("400", wrong)
	}
	suggest("204", general)
	suggest("204", nil)
	a.admin.want("204", "PATCH", "/workflow-templates/"+fitting, obj{"revision": 3, "active": false})
	suggest("204", fitting) // it may be switched on again
	a.admin.want("200", "POST", "/document-templates/"+kind+"/publish", obj{"revision": a.admin.revisionOf(kind)})
	for _, one := range a.person("member").want("200", "GET", "/document-templates", nil)["templates"].([]any) {
		if got := one.(obj)["definition"].(obj)["workflow"]; (one.(obj)["id"] == kind) != (got == fitting) {
			t.Errorf("%v", one)
		}
	}
}

func TestApproval(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	author, boss, other := a.person("author"), a.person("boss"), a.person("other")
	first := a.admin.workflow(`[{"key": "ok", "name": "Approve", "type": "approval", "mode": "any", "people": ["$1"], "can_reject": true}]`, nil, boss)
	id, _ := author.document2()
	path := "/documents/" + id
	boss.want("404", "GET", path, nil)
	boss.want("404", "POST", path+"/workflows", obj{"workflow_id": first})
	author.want("204", "POST", path+"/shares", obj{"user_id": other.id})
	other.want("403", "POST", path+"/workflows", obj{"workflow_id": first}) // may only read

	instance := author.start(id, first)
	author.want("409 IN_WORKFLOW", "POST", path+"/workflows", obj{"workflow_id": first})
	for about, count := range map[string]int{id: 1, uuid.NewV7().String(): 0} {
		if got := boss.want("200", "GET", "/workflow-tasks?document="+about, nil)["tasks"].([]any); len(got) != count {
			t.Errorf("%d tasks, want %d", len(got), count)
		}
	}
	boss.want("400", "GET", "/workflow-tasks?document=x", nil)
	// A new version of the definition does not change what runs.
	a.admin.draft(first, `[{"key": "x", "name": "X", "type": "wait", "days": 1}]`, nil)
	a.admin.want("200", "POST", "/workflow-templates/"+first+"/publish", obj{"revision": 4})

	// Whoever has a task may read the document, but not more.
	d := boss.want("200", "GET", path, nil)
	if w := d["workflow"].(obj); w["id"] != instance || w["state"] != "running" || w["document_version"] != 1.0 || d["can_edit"] != false {
		t.Errorf("%v", d)
	}
	if w := boss.send("GET", path+"/content", nil); w.Code != 200 {
		t.Errorf("content: %d", w.Code)
	}
	// Nobody changes what is being decided about.
	for _, change := range []obj{{"title": "x"}, {"description": "x"}, {"classification": "internal"}, {"owner_id": other.id}} {
		change["revision"] = d["revision"]
		author.want("409 IN_WORKFLOW", "PATCH", path, change)
	}
	author.want("409 IN_WORKFLOW", "DELETE", path, nil)
	author.want("409 IN_WORKFLOW", "POST", path+"/versions", obj{"upload_id": author.upload("v2", "stored")})
	tag := a.admin.want("201", "POST", "/tags", obj{"name": "t"})["id"]
	author.want("204", "PATCH", path, obj{"revision": d["revision"], "tags": []any{tag}})

	task := boss.tasks()[0]
	if task["step"] != "Approve" || task["can_reject"] != true || task["can_return"] != false || task["for"] != nil || task["document"].(obj)["id"] != id {
		t.Errorf("%v", task)
	}
	taskPath := "/workflow-tasks/" + task["id"].(string)
	author.want("403", "POST", taskPath+"/approve", obj{})
	a.admin.want("403", "POST", taskPath+"/approve", obj{}) // administrators do not decide for others
	a.person("stranger").want("404", "POST", taskPath+"/approve", obj{})
	boss.want("400", "POST", taskPath+"/return", obj{"comment": "x"}) // not allowed by this step
	boss.want("400", "POST", taskPath+"/complete", obj{})
	boss.want("400", "POST", taskPath+"/reject", obj{"comment": " "})
	boss.want("404", "POST", "/workflow-tasks/"+uuid.NewV4().String()+"/approve", obj{})
	boss.want("204", "POST", taskPath+"/approve", obj{"comment": "fine"})
	boss.want("204", "POST", taskPath+"/approve", obj{"comment": "again"}) // sent twice
	boss.want("404", "POST", taskPath+"/reject", obj{"comment": "x"})      // the access has ended
	if got := a.state(instance); got != "approved 1" {
		t.Error(got)
	}
	boss.want("404", "GET", path, nil)
	boss.want("404", "GET", "/workflow-instances/"+instance, nil)
	if got := a.history(instance); got != "started step_started:ok task_approved:ok step_done:ok finished" {
		t.Error(got)
	}
	got := author.want("200", "GET", "/workflow-instances/"+instance, nil)
	answer := got["steps"].([]any)[0].(obj)["tasks"].([]any)[0].(obj)
	if answer["comment"] != "fine" || answer["user"].(obj)["name"] != "boss" || got["names"].(obj)[boss.id.String()] != "boss" || got["can_cancel"] != false {
		t.Errorf("%v", got)
	}
	if n := s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE resource_type = 'workflow' AND resource_id = $1`, instance); n != 5 {
		t.Errorf("%d audit entries", n)
	}
	if n := s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE details::text LIKE '%fine%'`); n != 0 {
		t.Error("a comment is in the audit log")
	}
	if d := author.want("200", "GET", path, nil); d["workflow"].(obj)["state"] != "approved" {
		t.Errorf("%v", d["workflow"])
	}
	author.want("204", "PATCH", path, obj{"revision": d["revision"].(float64) + 1, "title": "afterwards"})
	author.want("204", "DELETE", path, nil)
	author.want("409 DOCUMENT_IN_TRASH", "POST", path+"/workflows", obj{"workflow_id": first})
}

func TestHowSeveralPeopleDecide(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	p := a.people("p1", "p2", "p3")
	ids := map[string]string{}
	const running = "running 1"
	for _, c := range []struct{ mode, answers, state string }{
		{`"any"`, "1a", "approved 1"}, {`"any"`, "2r", "rejected 1"}, {`"any"`, "3b", "returned 1"},
		{`"all"`, "2a 1a", running}, {`"all"`, "2a 1a 3a", "approved 1"}, {`"all"`, "2a 1r", "rejected 1"}, {`"all"`, "1b", "returned 1"},
		{`"in_order"`, "1a 2a", running}, {`"in_order"`, "1a 2a 3a", "approved 1"}, {`"in_order"`, "1a 2r", "rejected 1"},
		{`"quorum", "quorum": 2`, "1a", running}, {`"quorum", "quorum": 2`, "1a 3a", "approved 1"}, {`"quorum", "quorum": 2`, "1r", running},
		{`"quorum", "quorum": 2`, "1r 2a", running}, {`"quorum", "quorum": 2`, "1r 2a 3a", "approved 1"}, {`"quorum", "quorum": 2`, "1r 2a 3r", "rejected 1"},
		{`"quorum", "quorum": 2`, "1r 2b", "returned 1"}, {`"quorum", "quorum": 2`, "1b 2r", "returned 1"}, {`"quorum", "quorum": 3`, "1a 2r", "rejected 1"},
		{`"quorum", "quorum": 1`, "1r 2r 3a", "approved 1"}, {`"quorum", "quorum": 1`, "1r 2r 3r", "rejected 1"},
	} {
		if ids[c.mode] == "" {
			ids[c.mode] = a.admin.workflow(`[{"key": "a", "name": "A", "type": "approval", "mode": `+c.mode+`, "people": ["$1", "$2", "$3"], "can_reject": true, "send_back": "author"}]`, nil, p...)
		}
		id, _ := a.admin.document("x", nil, "internal")
		instance := a.admin.start(id, ids[c.mode])
		for one := range strings.FieldsSeq(c.answers) {
			p[one[0]-'1'].answer("204", map[byte]string{'a': "approve", 'r': "reject", 'b': "return"}[one[1]])
		}
		if got := a.state(instance); got != c.state {
			t.Errorf("%s %s: %s, want %s", c.mode, c.answers, got, c.state)
		}
		if open := s.db.Count(t, `SELECT count(*) FROM workflow_tasks WHERE instance_id = $1 AND state IN ('open', 'waiting') AND kind <> 'correct'`, instance); (open == 0) != (c.state != running) {
			t.Errorf("%s %s: %d tasks are left", c.mode, c.answers, open)
		}
		if c.mode == `"in_order"` && c.state == running && (len(p[2].tasks()) != 1 || len(p[1].tasks()) != 0) {
			t.Error("the third one is next")
		}
		if c.state == running || strings.HasPrefix(c.state, "returned") {
			a.admin.want("204", "POST", "/workflow-instances/"+instance+"/cancel", obj{"reason": "test"})
		}
	}
	// In order: nobody decides early.
	id, _ := a.admin.document("x", nil, "internal")
	instance := a.admin.start(id, ids[`"in_order"`])
	var early string
	if err := s.db.Owner.QueryRow(`SELECT id FROM workflow_tasks WHERE instance_id = $1 AND user_id = $2`, instance, p[1].id.String()).Scan(&early); err != nil {
		t.Fatal(err)
	}
	p[1].want("404", "POST", "/workflow-tasks/"+early+"/approve", obj{}) // does not even see the document yet
	a.admin.want("204", "POST", "/documents/"+id+"/shares", obj{"user_id": p[1].id})
	p[1].want("409 NOT_YOUR_TURN", "POST", "/workflow-tasks/"+early+"/approve", obj{})
}

func TestWhoGetsATask(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	author, boss, chief, clerk, gone, denied := a.person("author"), a.person("boss"), a.person("chief"), a.person("clerk"), a.person("gone"), a.person("denied")
	company := a.department("Company", "", nil)
	sales := a.department("Sales", "", company)
	team := a.department("Team", "", sales)
	a.join(chief, company, true)
	a.join(boss, sales, true)
	a.join(author, team, true)
	view := a.role("documents.view")
	a.grant(view, denied, sales, "deny")
	a.grant(view, boss, a.department("Elsewhere", "", company), "deny") // does not matter here
	a.grant(view, clerk, nil, "allow")
	s.db.Exec(t, `UPDATE users SET status = 'disabled' WHERE id = $1`, gone.id.String())
	group := a.group(clerk, gone, denied, author)
	template := a.admin.template("Order", "", `{"key": "buyer", "label": "Buyer", "type": "user"}`)
	for _, c := range []struct {
		people, want string
		missing      float64
	}{
		{`{"type": "manager"}`, "boss", 0}, // the author manages the team; nobody approves their own work
		{`{"type": "manager", "up": 2}`, "chief", 0},
		{`{"type": "manager", "id": "` + company.String() + `"}`, "chief", 0},
		{`{"type": "manager", "up": 3}`, "", 1},
		{`{"type": "group", "id": "` + group + `"}`, "clerk", 0},
		{`{"type": "field", "field": "buyer"}`, "clerk", 0},
		{`{"type": "group", "id": "` + group + `"}, "$1", "$2"`, "clerk boss", 0}, // one voice for each
		{`"$3", "$1"`, "clerk", 1},
	} {
		w := a.admin.workflow(`[{"key": "a", "name": "A", "type": "review", "mode": "all", "people": [`+c.people+`]}]`, template, clerk, boss, denied)
		id, _ := registered(author.want("201", "POST", "/documents", obj{"upload_id": author.upload("x", "stored"), "department_id": team, "template_id": template, "fields": obj{"buyer": clerk.id}}))
		instance := author.start(id, w)
		got := a.admin.want("200", "GET", "/workflow-instances/"+instance, nil)
		step := got["steps"].([]any)[0].(obj)
		var names []string
		for _, one := range step["tasks"].([]any) {
			names = append(names, one.(obj)["user"].(obj)["name"].(string))
		}
		if strings.Join(names, " ") != c.want || step["missing"] != c.missing || got["needs_help"] != (c.missing > 0) {
			t.Errorf("%s: %v, missing %v, needs help %v", c.people, names, step["missing"], got["needs_help"])
		}
	}

	// Somebody who manages workflows helps out.
	helper := a.person("helper")
	a.grant(a.role("workflows.manage"), helper, sales, "allow")
	author.want("403", "GET", "/workflow-instances", nil)
	stuck := helper.want("200", "GET", "/workflow-instances?show=needs_help&limit=1", nil)
	if len(stuck["instances"].([]any)) != 1 || stuck["next_cursor"] == nil {
		t.Fatalf("%v", stuck)
	}
	rest := helper.want("200", "GET", "/workflow-instances?show=needs_help&cursor="+stuck["next_cursor"].(string), nil)
	if len(rest["instances"].([]any)) != 1 || len(helper.want("200", "GET", "/workflow-instances", nil)["instances"].([]any)) != 8 {
		t.Errorf("%v", rest)
	}
	instance := rest["instances"].([]any)[0].(obj)["id"].(string) // nobody was found
	helper.want("404", "GET", "/documents/"+rest["instances"].([]any)[0].(obj)["document"].(obj)["id"].(string), nil)
	step := helper.want("200", "GET", "/workflow-instances/"+instance, nil)["steps"].([]any)[0].(obj)["id"].(string)
	path := "/workflow-instances/" + instance + "/steps/" + step + "/people"
	author.want("403", "POST", path, obj{"user_id": boss.id})
	for _, unable := range []person{author, gone, denied} {
		helper.want("400", "POST", path, obj{"user_id": unable.id})
	}
	helper.want("204", "POST", path, obj{"user_id": chief.id})
	helper.want("409 HAS_TASK", "POST", path, obj{"user_id": chief.id})
	helper.want("404", "POST", "/workflow-instances/"+instance+"/steps/"+uuid.NewV4().String()+"/people", obj{"user_id": boss.id})
	for _, task := range chief.tasks() {
		if task["instance_id"] == instance {
			chief.want("204", "POST", "/workflow-tasks/"+task["id"].(string)+"/complete", obj{})
		}
	}
	if got := a.state(instance); got != "completed 1" {
		t.Error(got)
	}
	// If everybody has to agree, the others are not enough: one of the two was not found.
	last := helper.want("200", "GET", "/workflow-instances", nil)["instances"].([]any)[0].(obj)["id"].(string)
	for _, task := range clerk.tasks() {
		if task["instance_id"] == last {
			clerk.want("204", "POST", "/workflow-tasks/"+task["id"].(string)+"/complete", obj{})
		}
	}
	if got := a.state(last); got != "running 1" {
		t.Error("a step was finished without everybody:", got)
	}
	// A person leaves while others wait for them.
	s.db.Exec(t, `UPDATE users SET status = 'disabled' WHERE id = $1`, boss.id.String())
	if n := len(helper.want("200", "GET", "/workflow-instances?show=needs_help", nil)["instances"].([]any)); n != 3 {
		t.Errorf("%d need help", n)
	}
}

func TestWays(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	p := a.people("clerk", "boss", "chief")
	finance := a.department("Finance", "", nil)
	below := a.department("Taxes", "", finance)
	template := a.admin.template("Invoice", "", `{"key": "amount", "label": "Amount", "type": "decimal", "decimals": 2}, {"key": "pay", "label": "Pay on", "type": "date"}`)
	approve := func(key, who string) string {
		return `{"key": "` + key + `", "name": "` + key + `", "type": "approval", "mode": "any", "people": ["` + who + `"], "can_reject": true}`
	}
	w := a.admin.workflow(`[
		{"key": "size", "name": "Size", "type": "choice", "branches": [
			{"name": "Large", "if": [{"about": "field", "field": "amount", "is": "at_least", "values": ["1000"]}], "steps": [
				{"key": "both", "name": "Both", "type": "parallel", "branches": [
					{"name": "One", "steps": [`+approve("one", "$2")+`]}, {"name": "Two", "steps": [`+approve("two", "$3")+`]}, {"name": "Nothing", "steps": []}]}]},
			{"name": "Finance", "if": [{"about": "department", "is": "one_of", "values": ["`+finance.String()+`"]}, {"about": "classification", "is": "one_of", "values": ["internal"]}], "steps": [`+approve("small", "$1")+`]},
			{"name": "Others", "steps": []}]},
		{"key": "until", "name": "Until then", "type": "wait", "until": "pay"},
		{"key": "days", "name": "Some days", "type": "wait", "days": 2}]`, template, p...)
	begin := func(amount string, department *uuid.UUID, pay any) string {
		id, _ := registered(a.admin.want("201", "POST", "/documents", obj{"upload_id": a.admin.upload("x", "stored"), "department_id": department, "template_id": template, "fields": obj{"amount": amount, "pay": pay}}))
		return a.admin.start(id, w)
	}
	other, _ := a.admin.document("another template", nil, "internal")
	a.admin.want("400", "POST", "/documents/"+other+"/workflows", obj{"workflow_id": w})

	large := begin("1000.00", finance, "2099-01-02")
	p[1].answer("204", "approve")
	s.work()
	if got := a.history(large); got != "started way_chosen:size step_started:one step_started:two task_approved:one step_done:one" {
		t.Error("only one way is done:", got)
	}
	p[2].answer("204", "approve")
	s.work() // too early
	if got := a.history(large); !strings.HasSuffix(got, "step_done:two waiting:until") {
		t.Error(got)
	}
	if n := s.db.Count(t, `SELECT count(*) FROM workflow_timers WHERE fires_at = '2099-01-02'`); n != 1 {
		t.Error("the wait ends on another day")
	}
	s.later()
	s.work()
	s.work()
	if got := a.state(large); got != "running 1" {
		t.Error("the second wait lasts longer:", got)
	}
	s.later()
	s.work()
	if got := a.state(large); got != "approved 1" {
		t.Error(got)
	}

	small := begin("999.99", below, nil)
	p[0].answer("204", "approve")
	s.work() // an empty date does not hold anything up
	if got := a.history(small); !strings.HasSuffix(got, "waiting:until wait_over:until waiting:days") {
		t.Error(got)
	}
	none := begin("5", nil, "2020-01-01")
	s.work()
	s.later()
	s.work()
	if got := a.state(none); got != "completed 1" { // nobody has approved
		t.Error(got)
	}
	refused := begin("5000", nil, nil)
	p[1].answer("204", "reject")
	if got := a.state(refused); got != "rejected 1" || len(p[2].tasks()) != 0 {
		t.Error("the other way ends too:", got)
	}
}

func TestSendingBack(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	author := a.person("author")
	p := a.people("clerk", "boss", "chief")
	w := a.admin.workflow(`[
		{"key": "check", "name": "Check", "type": "review", "mode": "any", "people": ["$1"]},
		{"key": "both", "name": "Both", "type": "parallel", "branches": [
			{"name": "One", "steps": [{"key": "one", "name": "One", "type": "approval", "mode": "any", "people": ["$2"], "send_back": "author"}]},
			{"name": "Two", "steps": [{"key": "two", "name": "Two", "type": "approval", "mode": "any", "people": ["$3"], "send_back": "check"}]}]}]`, nil, p...)
	id, _ := author.document2()
	instance := author.start(id, w)
	p[0].answer("204", "complete")
	p[1].answer("204", "approve")
	p[2].answer("204", "return") // to the clerk
	if got := a.state(instance); got != "running 1" || len(p[1].tasks())+len(p[2].tasks()) != 0 {
		t.Error("only the clerk goes on:", got)
	}
	p[0].answer("204", "complete")
	p[2].answer("204", "approve")
	p[1].answer("204", "return") // to the author; the approval of the third one is over too
	if got := a.state(instance); got != "returned 1" || len(p[2].tasks()) != 0 {
		t.Error(got)
	}
	path := "/documents/" + id
	author.want("409 IN_WORKFLOW", "DELETE", path, nil)
	author.want("204", "PATCH", path, obj{"revision": author.want("200", "GET", path, nil)["revision"], "title": "better"})
	author.want("201", "POST", path+"/versions", obj{"upload_id": author.upload("v2", "stored")})
	pending := author.upload("v3", "waiting")
	author.want("202", "POST", path+"/versions", obj{"upload_id": pending})
	author.answer("409 VERSION_PENDING", "complete")
	if err := author.stored(pending, "v3"); err != nil {
		t.Fatal(err)
	}
	task := author.answer("204", "complete")
	author.want("204", "POST", "/workflow-tasks/"+task+"/complete", obj{}) // sent twice
	p[0].answer("204", "complete")
	p[1].answer("204", "approve")
	p[2].answer("204", "approve")
	got := a.admin.want("200", "GET", "/workflow-instances/"+instance, nil)
	if got["state"] != "approved" || got["round"] != 2.0 || got["document_version"] != 3.0 || len(got["corrections"].([]any)) != 1 {
		t.Errorf("%v", got)
	}
	if n := s.db.Count(t, `SELECT count(*) FROM workflow_steps WHERE instance_id = $1 AND state = 'done'`, instance); n != 4 {
		t.Errorf("%d steps are done at the end", n)
	}
}

func TestTimers(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	p := a.people("slow", "ready", "boss", "chief")
	w := a.admin.workflow(`[{"key": "a", "name": "A", "type": "approval", "mode": "all", "people": ["$1", "$2"], "can_reject": true, "due_days": 3, "escalate_to": ["$2", "$3", "$4"]},
		{"key": "b", "name": "B", "type": "review", "mode": "any", "people": ["$1"], "due_days": 1}]`, nil, p...)
	id, _ := a.admin.document("x", nil, "internal")
	instance := a.admin.start(id, w)
	p[1].answer("204", "approve")
	late := p[0].tasks()[0]["id"].(string)
	s.work()
	if got := a.history(instance); strings.Contains(got, "escalated") {
		t.Error("too early")
	}
	s.later()
	if got := a.admin.want("200", "GET", "/workflow-instances?show=overdue", nil)["instances"].([]any); len(got) != 1 {
		t.Errorf("%d are overdue", len(got))
	}
	// Several workers at once, some of which have just been started again.
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(s.work)
	}
	wg.Wait()
	if got := a.history(instance); got != "started step_started:a task_approved:a escalated:a" {
		t.Error("it happens once:", got)
	}
	p[0].want("404", "POST", "/workflow-tasks/"+late+"/approve", obj{})
	if len(p[1].tasks()) != 0 || len(p[3].tasks()) != 1 {
		t.Error("whoever has answered does not get it again")
	}
	p[2].answer("204", "approve") // one of them decides
	if got := a.history(instance); !strings.HasSuffix(got, "task_approved:a step_done:a step_started:b") || len(p[3].tasks()) != 0 {
		t.Error(got)
	}
	s.later()
	s.work()
	s.work()
	if got := a.history(instance); !strings.HasSuffix(got, "step_started:b overdue:b") {
		t.Error(got)
	}
	p[0].answer("204", "complete") // still possible

	// A workflow that cannot go on does not stop the others.
	other, _ := a.admin.document("y", nil, "internal")
	broken, fine := a.admin.start(other, w), ""
	third, _ := a.admin.document("z", nil, "internal")
	s.db.Exec(t, `UPDATE workflow_instances SET template_version = 9 WHERE id = $1`, a.breakable(broken))
	fine = a.admin.start(third, w)
	s.later()
	s.work()
	if got := a.history(fine); !strings.HasSuffix(got, "escalated:a") {
		t.Error(got)
	}
	if n := s.db.Count(t, `SELECT count(*) FROM workflow_timers WHERE instance_id = $1 AND attempts = 1 AND fires_at > now() + interval '30 seconds'`, broken); n != 1 {
		t.Error("the broken one is not tried again")
	}
}

// breakable gives the workflow of an instance a version that no program can read.
func (t *tenant) breakable(instance string) string {
	t.db.Exec(t.t, `INSERT INTO workflow_template_versions SELECT tenant_id, template_id, 9, '[]', published_by FROM workflow_template_versions
		WHERE template_id = (SELECT template_id FROM workflow_instances WHERE id = $1)`, instance)
	return instance
}

func TestDeputies(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	p := a.people("away", "deputy", "second", "starter")
	path := func(p person) string { return "/users/" + p.id.String() + "/absence" }
	today := time.Now().UTC().Format(time.DateOnly)
	absence := func(deputy person, first, last string) obj {
		return obj{"deputy_id": deputy.id, "first_day": first, "last_day": last}
	}
	p[0].want("403", "PUT", path(p[1]), absence(p[0], today, today))
	p[0].want("403", "GET", path(p[1]), nil)
	p[0].want("400", "PUT", path(p[0]), absence(p[0], today, today))
	p[0].want("400", "PUT", path(p[0]), absence(p[1], today, "2020-01-01"))
	p[0].want("204", "PUT", path(p[0]), absence(p[2], "2020-01-01", "2020-01-02"))
	p[0].want("204", "PUT", path(p[0]), absence(p[1], today, today))
	if got := p[0].want("200", "GET", path(p[0]), nil)["absence"].(obj); got["deputy"].(obj)["name"] != "deputy" || got["last_day"] != today {
		t.Errorf("%v", got)
	}
	if got := a.admin.want("200", "GET", path(p[1]), nil); got["user"].(obj)["name"] != "deputy" || got["absence"] != nil {
		t.Errorf("%v", got)
	}
	a.admin.want("404", "GET", path(s.tenant("globex").admin), nil)
	w := a.admin.workflow(`[{"key": "a", "name": "A", "type": "approval", "mode": "all", "people": ["$1", "$3"], "can_reject": true}]`, nil, p...)
	begin := func() string {
		id, _ := p[3].document2()
		return p[3].start(id, w)
	}
	// Before the first day and after the last one tasks do not go to the deputy.
	for _, day := range []string{"2020-01-01", "2099-01-01"} {
		p[0].want("204", "PUT", path(p[0]), absence(p[1], day, day))
		begin()
		p[0].answer("204", "reject")
	}
	p[0].want("204", "PUT", path(p[0]), absence(p[1], today, today))
	instance := begin()
	if task := p[1].tasks()[0]; task["for"].(obj)["name"] != "away" || len(p[0].tasks()) != 0 {
		t.Errorf("%v", task)
	}
	p[1].answer("204", "approve")
	p[2].answer("204", "approve")
	if got := a.state(instance); got != "approved 1" {
		t.Error(got)
	}
	// The deputy is away too, and their deputy has a voice already: it stays with the first one.
	a.admin.want("204", "PUT", path(p[1]), absence(p[2], today, today))
	begin()
	if len(p[0].tasks()) != 1 || len(p[2].tasks()) != 1 {
		t.Error("one person has two voices")
	}
	p[0].answer("204", "reject")
	// Two people who stand in for each other, and somebody else who is away.
	a.admin.want("204", "PUT", path(a.admin), absence(p[3], today, today))
	a.admin.want("204", "PUT", path(p[1]), absence(p[0], today, today))
	begin()
	p[0].answer("204", "reject")
	// Whoever started it cannot approve as a deputy either.
	a.admin.want("204", "DELETE", path(p[1]), nil)
	p[0].want("204", "PUT", path(p[0]), absence(p[3], today, today))
	begin()
	p[0].answer("204", "reject")
	p[0].want("204", "DELETE", path(p[0]), nil)
	p[0].want("204", "DELETE", path(p[0]), nil)
}

func TestReassignAndCancel(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	author := a.person("author")
	p := a.people("one", "two", "three", "manager")
	a.grant(a.role("workflows.manage"), p[3], nil, "allow")
	w := a.admin.workflow(`[{"key": "a", "name": "A", "type": "approval", "mode": "all", "people": ["$1", "$2"], "send_back": "author"}]`, nil, p...)
	id, _ := author.document2()
	instance := author.start(id, w)
	path := "/workflow-tasks/" + p[0].tasks()[0]["id"].(string) + "/reassign"
	author.want("403", "POST", path, obj{"user_id": p[2].id}) // cannot choose who approves
	p[1].want("403", "POST", path, obj{"user_id": p[2].id})
	p[2].want("404", "POST", path, obj{"user_id": p[2].id})
	p[0].want("409 HAS_TASK", "POST", path, obj{"user_id": p[1].id})
	p[0].want("400", "POST", path, obj{"user_id": author.id})
	p[0].want("400", "POST", path, obj{"user_id": uuid.NewV4()})
	if len(p[0].tasks()) != 1 {
		t.Fatal("a failed attempt has changed something")
	}
	p[0].want("204", "POST", path, obj{"user_id": p[2].id, "comment": "you know more"})
	p[0].want("404", "GET", "/documents/"+id, nil)
	if task := p[2].tasks()[0]; task["for"].(obj)["name"] != "one" {
		t.Errorf("%v", task)
	}
	// With workflows.manage also for others, without seeing the document.
	for who, sees := range map[person]bool{p[3]: false, author: true} {
		if got := who.want("200", "GET", "/workflow-instances/"+instance, nil); got["can_open"] != sees || got["can_manage"] == sees || got["can_cancel"] != true {
			t.Errorf("%v", got)
		}
	}
	p[3].want("204", "POST", "/workflow-tasks/"+p[2].tasks()[0]["id"].(string)+"/reassign", obj{"user_id": p[0].id})
	p[0].answer("204", "return")
	correct := "/workflow-tasks/" + author.tasks()[0]["id"].(string) + "/reassign"
	author.want("400", "POST", correct, obj{"user_id": p[1].id}) // may not edit the document
	author.want("204", "POST", "/documents/"+id+"/shares", obj{"user_id": p[1].id, "can_edit": true})
	author.want("204", "POST", "/documents/"+id+"/shares", obj{"user_id": p[2].id})
	author.want("400", "POST", correct, obj{"user_id": p[2].id}) // may only read
	author.want("204", "POST", correct, obj{"user_id": p[1].id})
	p[1].answer("204", "complete")

	cancel := "/workflow-instances/" + instance + "/cancel"
	p[1].want("403", "POST", cancel, obj{"reason": "x"})
	author.want("400", "POST", cancel, obj{"reason": ""})
	author.want("204", "POST", cancel, obj{"reason": "not needed"})
	author.want("204", "POST", cancel, obj{"reason": "sent twice"})
	if got := a.history(instance); !strings.HasSuffix(got, "task_corrected step_started:a cancelled finished") || a.state(instance) != "cancelled 2" {
		t.Error(got)
	}
	instance = author.start(id, w)
	p[3].want("204", "POST", "/workflow-instances/"+instance+"/cancel", obj{"reason": "stop"})
	ended := author.start(id, w)
	p[0].answer("204", "approve")
	p[1].answer("204", "approve")
	author.want("409 WORKFLOW_ENDED", "POST", "/workflow-instances/"+ended+"/cancel", obj{"reason": "too late"})
	if got := author.want("200", "GET", "/documents/"+id+"/workflows", nil)["instances"].([]any); len(got) != 3 || got[0].(obj)["id"] != ended {
		t.Errorf("%v", got)
	}
}

// many calls f at the same moment and counts the answers.
func many(n int, f func(i int) int) map[int]int {
	var wg sync.WaitGroup
	codes := make([]int, n)
	begin := make(chan struct{})
	for i := range n {
		wg.Go(func() { <-begin; codes[i] = f(i) })
	}
	close(begin)
	wg.Wait()
	counts := map[int]int{}
	for _, c := range codes {
		counts[c]++
	}
	return counts
}

func TestManyDecideAtOnce(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	const n = 8
	var p []person
	rules := make([]string, n)
	for i := range n {
		p = append(p, a.person(fmt.Sprint("p", i)))
		rules[i] = fmt.Sprintf(`"$%d"`, i+1)
	}
	for _, mode := range []string{`"any"`, `"all"`, `"quorum", "quorum": 3`} {
		w := a.admin.workflow(`[{"key": "a", "name": "A", "type": "approval", "mode": `+mode+`, "people": [`+strings.Join(rules, ",")+`], "can_reject": true},
			{"key": "b", "name": "B", "type": "review", "mode": "any", "people": ["$1"]}]`, nil, p...)
		id, _ := a.admin.document("x", nil, "internal")
		if got := many(4, func(int) int {
			return a.admin.send("POST", "/documents/"+id+"/workflows", obj{"workflow_id": w}).Code
		}); got[201] != 1 || got[409] != 3 {
			t.Errorf("starting: %v", got)
		}
		var tasks []string
		for _, one := range p {
			tasks = append(tasks, one.tasks()[0]["id"].(string))
		}
		got := many(2*n, func(i int) int { // everybody clicks twice
			return p[i%n].send("POST", "/workflow-tasks/"+tasks[i%n]+"/approve", obj{}).Code
		})
		enough := map[string]int{`"any"`: 1, `"all"`: n, `"quorum", "quorum": 3`: 3}[mode]
		if c := s.db.Count(t, `SELECT count(*) FROM workflow_tasks WHERE state = 'approved' AND instance_id = (SELECT max(id::text)::uuid FROM workflow_instances)`); c != enough || got[204] != 2*enough || got[500] != 0 {
			t.Errorf("%s: %d approvals, answers %v", mode, c, got)
		}
		if c := s.db.Count(t, `SELECT count(*) FROM workflow_events WHERE kind = 'step_started' AND step = 'b' AND instance_id = (SELECT max(id::text)::uuid FROM workflow_instances)`); c != 1 {
			t.Errorf("%s: the next step has begun %d times", mode, c)
		}
		p[0].answer("204", "complete")
	}
	// Changing a document and starting a workflow for it: the workflow is about the final state.
	w := a.admin.workflow(`[{"key": "a", "name": "A", "type": "review", "mode": "any", "people": ["$1"]}]`, nil, p...)
	for range 10 {
		id, _ := a.admin.document("x", nil, "internal")
		v2 := a.admin.upload("v2", "stored")
		many(2, func(i int) int {
			if i == 0 {
				return a.admin.send("POST", "/documents/"+id+"/workflows", obj{"workflow_id": w}).Code
			}
			return a.admin.send("POST", "/documents/"+id+"/versions", obj{"upload_id": v2}).Code
		})
		if c := s.db.Count(t, `SELECT count(*) FROM workflow_instances i JOIN documents d ON d.id = i.document_id WHERE d.id = $1 AND d.current_version = i.document_version`, id); c != 1 {
			t.Error("the workflow is about another version")
		}
	}
}

func TestWorkflowsOfOthersAreOutOfReach(t *testing.T) {
	s := start(t)
	a, b := s.tenant("acme"), s.tenant("other")
	mine := a.person("p")
	w := a.admin.workflow(`[{"key": "a", "name": "A", "type": "review", "mode": "any", "people": ["$1"]}]`, nil, mine)
	id, _ := a.admin.document("x", nil, "internal")
	instance := a.admin.start(id, w)
	step := a.admin.want("200", "GET", "/workflow-instances/"+instance, nil)["steps"].([]any)[0].(obj)["id"].(string)
	task := "/workflow-tasks/" + mine.tasks()[0]["id"].(string)
	theirs, _ := b.admin.document("y", nil, "internal")
	own := b.admin.workflow(`[{"key": "a", "name": "A", "type": "review", "mode": "any", "people": ["$1"]}]`, nil, b.person("q"))
	for _, c := range []struct {
		method, path string
		body         obj
	}{
		{"GET", "/workflow-templates/" + w, nil}, {"PATCH", "/workflow-templates/" + w, obj{"revision": 3}}, {"DELETE", "/workflow-templates/" + w, nil},
		{"POST", "/workflow-templates/" + w + "/publish", obj{"revision": 3}}, {"GET", "/workflow-templates/" + w + "/versions/1", nil},
		{"GET", "/documents/" + id + "/workflows", nil}, {"POST", "/documents/" + id + "/workflows", obj{"workflow_id": own}},
		{"GET", "/workflow-instances/" + instance, nil}, {"POST", "/workflow-instances/" + instance + "/cancel", obj{"reason": "x"}},
		{"POST", "/workflow-instances/" + instance + "/steps/" + step + "/people", obj{"user_id": b.admin.id}},
		{"POST", task + "/approve", obj{}}, {"POST", task + "/reject", obj{"comment": "x"}}, {"POST", task + "/return", obj{"comment": "x"}},
		{"POST", task + "/complete", obj{}}, {"POST", task + "/reassign", obj{"user_id": b.admin.id}},
	} {
		b.admin.want("404", c.method, c.path, c.body)
	}
	b.admin.want("400", "POST", "/documents/"+theirs+"/workflows", obj{"workflow_id": w})
	b.admin.want("400", "PUT", "/users/"+mine.id.String()+"/absence", obj{"deputy_id": b.admin.id, "first_day": "2026-01-01", "last_day": "2026-01-01"})
	for path, list := range map[string]string{"/workflow-templates?all=true": "workflows", "/workflow-instances?show=all": "instances", "/workflow-tasks": "tasks"} {
		want := 0
		if list == "workflows" {
			want = 1
		}
		if n := len(b.admin.want("200", "GET", path, nil)[list].([]any)); n != want {
			t.Errorf("%s: %d", path, n)
		}
	}
	// The timers of a suspended tenant wait.
	timed := a.admin.workflow(`[{"key": "a", "name": "A", "type": "wait", "days": 1}]`, nil)
	second, _ := a.admin.document("z", nil, "internal")
	instance = a.admin.start(second, timed)
	s.db.Exec(t, `UPDATE tenants SET status = 'suspended' WHERE id = $1`, a.id.String())
	s.later()
	s.work()
	s.db.Exec(t, `UPDATE tenants SET status = 'active' WHERE id = $1`, a.id.String())
	if got := a.state(instance); got != "running 1" {
		t.Error(got)
	}
}

// Random workflows with random answers: there is always somebody who can do something, or a
// timer, until the workflow ends.
func TestRandomWorkflowsAlwaysEnd(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	rnd := rand.New(rand.NewPCG(3, 4)) //nolint:gosec // repeatable on purpose
	people := a.people("p0", "p1", "p2", "p3", "p4")
	var row func(depth int, prefix string, before []string) []obj
	row = func(depth int, prefix string, before []string) []obj {
		steps := []obj{}
		before = slices.Clone(before)
		for i := range 1 + rnd.IntN(3) {
			key := fmt.Sprint(prefix, i)
			st := obj{"key": key, "name": key}
			switch kind := rnd.IntN(8); {
			case kind == 0:
				st["type"], st["days"] = "wait", 1
			case kind <= 2 && depth > 0:
				st["type"] = []string{"choice", "parallel"}[kind-1]
				ways := []obj{{"name": "x", "steps": row(depth-1, key+"x", before)}, {"name": "y", "steps": row(depth-1, key+"y", before)}}
				if kind == 1 {
					ways[0]["if"] = []obj{{"about": "classification", "is": "one_of", "values": []string{"internal"}}}
				}
				st["branches"] = ways
			default:
				var rules []obj
				for _, j := range rnd.Perm(len(people))[:1+rnd.IntN(4)] {
					rules = append(rules, obj{"type": "user", "id": people[j].id})
				}
				st["type"], st["people"], st["mode"] = "review", rules, []string{"any", "all", "in_order", "quorum"}[rnd.IntN(4)]
				if st["mode"] == "quorum" {
					st["quorum"] = 1 + rnd.IntN(len(rules))
				}
				if rnd.IntN(2) == 0 {
					st["due_days"], st["escalate_to"] = 1, []obj{{"type": "user", "id": people[rnd.IntN(len(people))].id}}
				}
				if rnd.IntN(3) > 0 {
					back := append([]string{"author", ""}, before...)
					st["type"], st["send_back"] = "approval", back[rnd.IntN(len(back))]
					st["can_reject"] = st["send_back"] == "" || rnd.IntN(2) == 0
				}
				before = append(before, key)
			}
			steps = append(steps, st)
		}
		return steps
	}
	ends := map[string]int{}
	for n := range 25 {
		w := a.admin.want("201", "POST", "/workflow-templates", obj{"name": fmt.Sprint(n)})["id"].(string)
		a.admin.want("204", "PATCH", "/workflow-templates/"+w, obj{"revision": 1, "draft": obj{"steps": row(2, "s", nil)}})
		a.admin.want("200", "POST", "/workflow-templates/"+w+"/publish", obj{"revision": 2})
		id, _ := a.admin.document("x", nil, []string{"internal", "confidential"}[n%2])
		instance := a.admin.start(id, w)
		for moves := 0; ; moves++ {
			state, _, _ := strings.Cut(a.state(instance), " ")
			if state != "running" && state != "returned" {
				ends[state]++
				break
			}
			var open []func()
			for _, one := range append(slices.Clone(people), a.admin) {
				for _, task := range one.tasks() {
					how := "approve"
					if task["kind"] != "approve" {
						how = "complete"
					} else if moves < 40 { // later everybody agrees, so that it ends
						if x := rnd.IntN(12); x == 0 && task["can_reject"] == true {
							how = "reject"
						} else if x < 4 && task["can_return"] == true {
							how = "return"
						}
					}
					open = append(open, func() { one.want("204", "POST", "/workflow-tasks/"+task["id"].(string)+"/"+how, obj{"comment": "c"}) })
				}
			}
			timers := s.db.Count(t, `SELECT count(*) FROM workflow_timers WHERE instance_id = $1`, instance)
			if len(open) == 0 && timers == 0 || moves > 300 {
				t.Fatalf("workflow %d cannot go on after %d moves: %s", n, moves, a.history(instance))
			}
			if len(open) == 0 || timers > 0 && rnd.IntN(6) == 0 {
				s.later()
				s.work()
			} else {
				open[rnd.IntN(len(open))]()
			}
		}
		if left := s.db.Count(t, `SELECT (SELECT count(*) FROM workflow_tasks WHERE state IN ('open', 'waiting')) + (SELECT count(*) FROM workflow_timers) + (SELECT count(*) FROM workflow_steps WHERE state = 'active')`); left != 0 {
			t.Fatalf("workflow %d leaves %d things open", n, left)
		}
	}
	if ends["approved"] < 5 || ends["rejected"] < 2 {
		t.Errorf("the example says little: %v", ends)
	}
}
