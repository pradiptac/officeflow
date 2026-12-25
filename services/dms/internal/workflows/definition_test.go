package workflows

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
)

func parse(t *testing.T, steps string) Definition {
	t.Helper()
	var d Definition
	if err := json.Unmarshal([]byte(`{"steps": [`+steps+`]}`), &d); err != nil {
		t.Fatal(steps, err)
	}
	return d
}

var testFields = map[string]field{
	"amount": {"Amount", "decimal", nil}, "kind": {"Kind", "multi_select", []string{"A", "B"}}, "paid": {"Paid", "checkbox", []string{"true", "false"}},
	"until": {"Until", "date", nil}, "buyer": {"Buyer", "user", nil}, "text": {"Text", "text", nil},
}

func TestDefinitions(t *testing.T) {
	const id = `"01a2ad43-13cf-7089-b5c1-7582d151f259"`
	const who = `"mode": "any", "people": [{"type": "user", "id": ` + id + `}]`
	const first = `{"key": "first", "name": "F", "type": "review", ` + who + `}, `
	ways := func(kind, more string) string {
		return `{"key": "w", "name": "W", "type": "` + kind + `", "branches": [` + more + `]}`
	}
	when := func(condition string) string {
		return ways("choice", `{"name": "x", "if": [{`+condition+`}], "steps": []}, {"name": "y", "steps": []}`)
	}
	deep := `{"key": "k", "name": "K", "type": "wait", "days": 1}`
	for i := range 4 {
		deep = fmt.Sprintf(`{"key": "k%d", "name": "K", "type": "parallel", "branches": [{"name": "x", "steps": [%s]}, {"name": "y", "steps": []}]}`, i, deep)
	}
	var many []string
	for i := range 51 {
		many = append(many, fmt.Sprintf(`{"key": "k%d", "name": "K", "type": "wait", "days": 1}`, i))
	}
	for steps, want := range map[string]string{
		``: "",
		first + `{"key": "a", "name": "A", "type": "approval", ` + who + `, "send_back": "first", "due_days": 3, "escalate_to": [{"type": "manager", "up": 1}]}`:                                  "",
		`{"key": "a", "name": "A", "type": "review", "mode": "quorum", "quorum": 2, "people": [{"type": "field", "field": "buyer"}]}`:                                                             "",
		`{"key": "a", "name": "A", "type": "wait", "until": "until"}`:                                                                                                                             "",
		`{"key": "a", "name": "A", "type": "wait", "until": "amount"}`:                                                                                                                            "A: the template has no field \"amount\" with a date",
		`{"key": "a", "name": "A", "type": "wait"}`:                                                                                                                                               "A: say how long",
		`{"key": "a", "name": "A", "type": "wait", "days": 1, "until": "until"}`:                                                                                                                  "A: say how long",
		`{"key": "a", "name": "A", "type": "wait", "days": 366}`:                                                                                                                                  "A: say how long",
		`{"key": "a", "name": " ", "type": "wait", "days": 1}`:                                                                                                                                    "Every step needs a name",
		`{"key": "A", "name": "A", "type": "wait", "days": 1}`:                                                                                                                                    "A: the key must",
		`{"key": "author", "name": "A", "type": "wait", "days": 1}`:                                                                                                                               "Two steps have the key",
		first + first + `{"key": "a", "name": "A", "type": "wait", "days": 1}`:                                                                                                                    "Two steps have the key",
		`{"key": "a", "name": "A", "type": "mail"}`:                                                                                                                                               "A: this type",
		`{"key": "a", "name": "A", "type": "review", "mode": "any"}`:                                                                                                                              "A: say who does this",
		`{"key": "a", "name": "A", "type": "review", "mode": "some", "people": [{"type": "manager"}]}`:                                                                                            "A: mode must be",
		`{"key": "a", "name": "A", "type": "review", "mode": "quorum", "people": [{"type": "manager"}]}`:                                                                                          "A: say how many",
		`{"key": "a", "name": "A", "type": "review", "mode": "any", "quorum": 1, "people": [{"type": "manager"}]}`:                                                                                "A: quorum cannot be used",
		`{"key": "a", "name": "A", "type": "review", "mode": "any", "people": [{"type": "manager", "up": 11}]}`:                                                                                   "A: one of the entries",
		`{"key": "a", "name": "A", "type": "review", "mode": "any", "people": [{"type": "owner"}]}`:                                                                                               "A: the owner can only",
		`{"key": "a", "name": "A", "type": "review", "mode": "any", "allow_author": true, "people": [{"type": "owner"}]}`:                                                                         "",
		`{"key": "a", "name": "A", "type": "review", "mode": "any", "people": [{"type": "field", "field": "text"}]}`:                                                                              "A: the template has no field \"text\" with a person",
		`{"key": "a", "name": "A", "type": "review", ` + who + `, "can_reject": true}`:                                                                                                            "A: can_reject cannot be used",
		`{"key": "a", "name": "A", "type": "review", ` + who + `, "escalate_to": [{"type": "manager"}]}`:                                                                                          "A: escalate_to cannot be used",
		`{"key": "a", "name": "A", "type": "approval", ` + who + `}`:                                                                                                                              "A: somebody who does not approve",
		`{"key": "a", "name": "A", "type": "approval", ` + who + `, "send_back": "a"}`:                                                                                                            "A: it can only be sent back",
		`{"key": "a", "name": "A", "type": "approval", ` + who + `, "send_back": "first"}, ` + strings.TrimSuffix(first, ", "):                                                                    "A: it can only be sent back",
		ways("parallel", `{"name": "x", "steps": [`+strings.TrimSuffix(first, ", ")+`]}, {"name": "y", "steps": [{"key": "a", "name": "A", "type": "approval", `+who+`, "send_back": "first"}]}`): "A: it can only be sent back",
		ways("parallel", `{"name": "x", "steps": []}`):                                                                                                                                            "W: there must be 2 to 10 ways",
		ways("parallel", `{"name": "x", "if": [{"about": "department", "is": "filled"}], "steps": []}, {"name": "y", "steps": []}`):                                                               "W: parallel ways have no conditions",
		ways("choice", `{"name": "x", "steps": []}, {"name": "y", "steps": []}`):                                                                                                                  "W: every way needs a condition",
		ways("choice", `{"name": "x", "if": [{"about": "department", "is": "filled"}], "steps": []}, {"name": "y", "if": [{"about": "department", "is": "empty"}], "steps": []}`):                 "W: every way needs a condition, except the last",
		ways("choice", `{"name": "", "steps": []}, {"name": "y", "steps": []}`):                                                                                                                   "W: every way needs a name",
		deep: "", ways("parallel", `{"name": "x", "steps": [`+deep+`]}, {"name": "y", "steps": []}`): "Steps can be inside",
		strings.Join(many[:50], ","): "", strings.Join(many, ","): "A workflow can have up to 50",
		when(`"about": "field", "field": "amount", "is": "at_most", "values": ["10.50"]`):       "",
		when(`"about": "field", "field": "amount", "is": "at_most", "values": ["ten"]`):         "W: x: one of the conditions",
		when(`"about": "field", "field": "amount", "is": "one_of", "values": ["10"]`):           "W: x: one of the conditions",
		when(`"about": "field", "field": "until", "is": "less_than", "values": ["2026-12-31"]`): "",
		when(`"about": "field", "field": "until", "is": "less_than", "values": ["31.12.2026"]`): "W: x: one of the conditions",
		when(`"about": "field", "field": "kind", "is": "none_of", "values": ["A", "C"]`):        "W: x: there is no option \"C\"",
		when(`"about": "field", "field": "paid", "is": "one_of", "values": ["true"]`):           "",
		when(`"about": "field", "field": "text", "is": "filled"`):                               "",
		when(`"about": "field", "field": "text", "is": "filled", "values": ["x"]`):              "W: x: one of the conditions",
		when(`"about": "field", "field": "gone", "is": "filled"`):                               "W: x: the template has no field",
		when(`"about": "department", "is": "one_of", "values": [` + id + `]`):                   "",
		when(`"about": "department", "is": "one_of", "values": ["Finance"]`):                    "W: x: one of the conditions",
		when(`"about": "classification", "is": "one_of", "values": ["secret"]`):                 "W: x: there is no option",
		when(`"about": "weather", "is": "filled"`):                                              "W: x: one of the conditions",
	} {
		d := parse(t, steps)
		err := d.clean()
		if err == nil {
			err = d.checkFields(testFields)
		}
		got := ""
		var p *httpapi.Problem
		if errors.As(err, &p) {
			got = p.Message
		}
		if (want == "") != (err == nil) || !strings.HasPrefix(got, want) {
			t.Errorf("%.200s\n got %q\nwant %q", steps, got, want)
		}
	}
}

func TestConditions(t *testing.T) {
	f := &facts{classification: "internal", departments: []string{"team", "company"}, fields: map[string]any{
		"amount": "1000.50", "count": 7.0, "large": 123456789.0, "kind": []any{"A", "B"}, "paid": false, "until": "2026-12-31", "none": nil,
	}}
	for condition, want := range map[string]bool{
		`"about": "classification", "is": "one_of", "values": ["internal"]`:               true,
		`"about": "department", "is": "one_of", "values": ["company"]`:                    true,
		`"about": "department", "is": "none_of", "values": ["other"]`:                     true,
		`"about": "department", "is": "empty"`:                                            false,
		`"about": "field", "field": "amount", "is": "more_than", "values": ["1000.5"]`:    false,
		`"about": "field", "field": "amount", "is": "at_least", "values": ["1000.500"]`:   true,
		`"about": "field", "field": "amount", "is": "less_than", "values": ["9"]`:         false,
		`"about": "field", "field": "count", "is": "at_most", "values": ["7"]`:            true,
		`"about": "field", "field": "count", "is": "less_than", "values": ["7"]`:          false,
		`"about": "field", "field": "large", "is": "at_least", "values": ["123456789"]`:   true,
		`"about": "field", "field": "until", "is": "more_than", "values": ["2026-12-30"]`: true,
		`"about": "field", "field": "until", "is": "less_than", "values": ["2026-12-31"]`: false,
		`"about": "field", "field": "kind", "is": "one_of", "values": ["B", "C"]`:         true,
		`"about": "field", "field": "kind", "is": "none_of", "values": ["B", "C"]`:        false,
		`"about": "field", "field": "paid", "is": "one_of", "values": ["false"]`:          true,
		`"about": "field", "field": "none", "is": "empty"`:                                true,
		`"about": "field", "field": "missing", "is": "filled"`:                            false,
		`"about": "field", "field": "missing", "is": "at_most", "values": ["5"]`:          false,
		`"about": "field", "field": "missing", "is": "none_of", "values": ["5"]`:          true,
	} {
		var c Condition
		if err := json.Unmarshal([]byte("{"+condition+"}"), &c); err != nil {
			t.Fatal(err)
		}
		if got := c.met(f); got != want {
			t.Errorf("%s: %v", condition, got)
		}
	}
}

func TestFrom(t *testing.T) {
	d := parse(t, `{"key": "a", "branches": [{"steps": [{"key": "b"}, {"key": "c", "branches": [{"steps": [{"key": "d"}]}]}]}, {"steps": [{"key": "e"}]}]}, {"key": "f"}`)
	for key, want := range map[string]string{"a": "a b c d e f", "b": "b c d", "d": "d", "e": "e", "f": "f", "x": ""} {
		if got := strings.Join(slices.Clone(from(d.Steps, key)), " "); got != want {
			t.Errorf("%s: %s", key, got)
		}
	}
}
