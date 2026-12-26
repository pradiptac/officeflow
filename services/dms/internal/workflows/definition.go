// Package workflows takes documents through reviews and approvals (ADR-024). A definition
// is changed as a draft and published as a version. The engine follows that version step by
// step; its whole state is in PostgreSQL, so nothing is lost when a program ends.
package workflows

import (
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/text"
	"github.com/pradiptac/officeflow/services/dms/internal/templates"
)

// Definition is the content of a workflow. Its steps are done one after the other; choices
// and parallel ways contain steps of their own. So every way has an end, and no definition
// can wait for something that never comes.
type Definition struct {
	Description string     `json:"description"`
	TemplateID  *uuid.UUID `json:"template_id"` // only for documents with this template, whose fields it can use
	Archive     bool       `json:"archive"`     // the document, when the workflow has ended well
	Steps       []Step     `json:"steps"`
}

// Step is one thing that happens.
type Step struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Type string `json:"type"` // approval, review, choice, parallel or wait

	// approval and review
	People      []Rule `json:"people,omitempty"`
	Mode        string `json:"mode,omitempty"` // any, all, in_order or quorum
	Quorum      int    `json:"quorum,omitempty"`
	AllowAuthor bool   `json:"allow_author,omitempty"` // whoever started the workflow and the owner may decide too
	DueDays     int    `json:"due_days,omitempty"`
	EscalateTo  []Rule `json:"escalate_to,omitempty"` // they decide when it is overdue

	// approval: what people can do besides approving
	CanReject bool   `json:"can_reject,omitempty"` // ends the workflow
	SendBack  string `json:"send_back,omitempty"`  // to the "author", or to an earlier step

	// choice and parallel
	Branches []Branch `json:"branches,omitempty"`

	// wait
	Days  int    `json:"days,omitempty"`
	Until string `json:"until,omitempty"` // a field with a date
}

// Rule finds people when a step begins.
type Rule struct {
	Type  string     `json:"type"`            // user, group, manager, owner or field
	ID    *uuid.UUID `json:"id,omitempty"`    // user, group; manager: of this department instead of that of the document
	Up    int        `json:"up,omitempty"`    // manager: so many departments higher
	Field string     `json:"field,omitempty"` // a field with a person
}

// Branch is one way of a choice or of a parallel step. A choice takes the first one whose
// conditions are all met; the last one has none.
type Branch struct {
	Name  string      `json:"name"`
	If    []Condition `json:"if,omitempty"`
	Steps []Step      `json:"steps"`
}

// Condition compares something of the document.
type Condition struct {
	About  string   `json:"about"`           // field, department or classification
	Field  string   `json:"field,omitempty"` // its key
	Is     string   `json:"is"`              // one_of, none_of, at_least, more_than, at_most, less_than, filled or empty
	Values []string `json:"values,omitempty"`
}

const (
	approval = "approval"
	review   = "review"
	choice   = "choice"
	parallel = "parallel"
	wait     = "wait"

	anyOf   = "any"      // the first answer counts
	allOf   = "all"      // everybody must approve
	inOrder = "in_order" // everybody, one after the other
	quorum  = "quorum"   // a number of them must approve

	author = "author"

	maxSteps    = 50
	maxDepth    = 5
	maxBranches = 10
	maxRules    = 20
	longestDays = 365
)

var keyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

func (s *Step) people() bool { return s.Type == approval || s.Type == review }

// clean checks everything that can be checked without the database.
func (d *Definition) clean() error {
	var ok bool
	if d.Description, ok = text.Lines(d.Description, 1000); !ok {
		return httpapi.Invalid("The description can have up to 1000 visible characters.")
	}
	if d.Steps == nil {
		d.Steps = []Step{}
	}
	return cleanSteps(d.Steps, map[string]bool{author: true}, nil, 1)
}

// cleanSteps checks one row of steps. seen has the keys of all steps so far, back those to
// which a document can be sent back from here.
func cleanSteps(steps []Step, seen map[string]bool, back []string, depth int) error {
	if depth > maxDepth {
		return httpapi.Invalid(fmt.Sprintf("Steps can be inside of others up to %d times.", maxDepth-1))
	}
	back = slices.Clone(back)
	for i := range steps {
		s := &steps[i]
		if err := s.clean(back); err != nil {
			return err
		}
		if seen[s.Key] {
			return httpapi.Invalid(fmt.Sprintf("Two steps have the key %q.", s.Key))
		}
		seen[s.Key] = true
		if len(seen) > maxSteps+1 { // with the author
			return httpapi.Invalid(fmt.Sprintf("A workflow can have up to %d steps.", maxSteps))
		}
		for j := range s.Branches {
			b := &s.Branches[j]
			var ok bool
			if b.Name, ok = text.Line(b.Name, 100); !ok || b.Name == "" {
				return s.wrong("every way needs a name with up to 100 visible characters.")
			}
			if b.Steps == nil {
				b.Steps = []Step{}
			}
			if last := j == len(s.Branches)-1; s.Type == choice && last != (len(b.If) == 0) {
				return s.wrong("every way needs a condition, except the last one, which is for all other documents.")
			}
			if s.Type == parallel && len(b.If) > 0 {
				return s.wrong("parallel ways have no conditions.")
			}
			if len(b.If) > 20 {
				return s.wrong("a way can have up to 20 conditions.")
			}
			if err := cleanSteps(b.Steps, seen, back, depth+1); err != nil {
				return err
			}
		}
		if s.people() {
			back = append(back, s.Key)
		}
	}
	return nil
}

func (s *Step) wrong(format string, args ...any) error {
	return httpapi.Invalid(s.Name + ": " + fmt.Sprintf(format, args...))
}

func (s *Step) clean(back []string) error {
	var ok bool
	if s.Name, ok = text.Line(s.Name, 100); !ok || s.Name == "" {
		return httpapi.Invalid("Every step needs a name with up to 100 visible characters.")
	}
	if !keyPattern.MatchString(s.Key) {
		return s.wrong("the key must begin with a letter and have up to 40 characters: a to z, 0 to 9 and _.")
	}
	if !slices.Contains([]string{approval, review, choice, parallel, wait}, s.Type) {
		return s.wrong("this type of step does not exist.")
	}
	// A setting that has no effect would only confuse.
	for _, o := range []struct {
		name string
		set  bool
		fits bool
	}{
		{"people", len(s.People) > 0, s.people()},
		{"mode", s.Mode != "", s.people()},
		{"quorum", s.Quorum != 0, s.Mode == quorum},
		{"allow_author", s.AllowAuthor, s.people()},
		{"due_days", s.DueDays != 0, s.people()},
		{"escalate_to", len(s.EscalateTo) > 0, s.people() && s.DueDays != 0},
		{"can_reject", s.CanReject, s.Type == approval},
		{"send_back", s.SendBack != "", s.Type == approval},
		{"branches", len(s.Branches) > 0, s.Type == choice || s.Type == parallel},
		{"days", s.Days != 0, s.Type == wait},
		{"until", s.Until != "", s.Type == wait},
	} {
		if o.set && !o.fits {
			return s.wrong("%s cannot be used here.", o.name)
		}
	}
	switch s.Type {
	case wait:
		if (s.Days == 0) == (s.Until == "") || s.Days < 0 || s.Days > longestDays {
			return s.wrong("say how long to wait: 1 to %d days, or until the date in a field.", longestDays)
		}
	case choice, parallel:
		if len(s.Branches) < 2 || len(s.Branches) > maxBranches {
			return s.wrong("there must be 2 to %d ways.", maxBranches)
		}
	default:
		return s.cleanPeople(back)
	}
	return nil
}

func (s *Step) cleanPeople(back []string) error {
	if len(s.People) == 0 || len(s.People) > maxRules || len(s.EscalateTo) > maxRules {
		return s.wrong("say who does this. There can be up to %d entries.", maxRules)
	}
	if !slices.Contains([]string{anyOf, allOf, inOrder, quorum}, s.Mode) {
		return s.wrong("mode must be any, all, in_order or quorum.")
	}
	if s.Mode == quorum && (s.Quorum < 1 || s.Quorum > 100) {
		return s.wrong("say how many people must agree: 1 to 100.")
	}
	if s.DueDays < 0 || s.DueDays > longestDays {
		return s.wrong("there can be 1 to %d days.", longestDays)
	}
	if s.Type == approval && !s.CanReject && s.SendBack == "" {
		return s.wrong("somebody who does not approve must be able to reject or to send back.")
	}
	if s.SendBack != "" && s.SendBack != author && !slices.Contains(back, s.SendBack) {
		return s.wrong("it can only be sent back to the author or to a review or approval that comes before.")
	}
	for _, r := range slices.Concat(s.People, s.EscalateTo) {
		ok := false
		switch r.Type {
		case "user", "group":
			ok = r.ID != nil && r.Up == 0 && r.Field == ""
		case "manager":
			ok = r.Up >= 0 && r.Up <= 10 && r.Field == ""
		case "field":
			ok = r.ID == nil && r.Up == 0 && r.Field != ""
		case "owner":
			ok = r.ID == nil && r.Up == 0 && r.Field == ""
			if !s.AllowAuthor {
				return s.wrong("the owner can only do this if authors are allowed to.")
			}
		}
		if !ok {
			return s.wrong("one of the entries that say who does this is not valid.")
		}
	}
	return nil
}

// each calls f for all steps, also those inside of others, in the order of the definition.
func each(steps []Step, f func(*Step) error) error {
	for i := range steps {
		if err := f(&steps[i]); err != nil {
			return err
		}
		for _, b := range steps[i].Branches {
			if err := each(b.Steps, f); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *Definition) step(key string) (found *Step) {
	_ = each(d.Steps, func(s *Step) error {
		if s.Key == key {
			found = s
		}
		return nil
	})
	return found
}

// from returns the keys of a step, of those that follow in its row, and of all inside them.
func from(steps []Step, key string) (keys []string) {
	for i := range steps {
		if steps[i].Key == key {
			_ = each(steps[i:], func(s *Step) error { keys = append(keys, s.Key); return nil })
			return keys
		}
		for _, b := range steps[i].Branches {
			if keys = from(b.Steps, key); keys != nil {
				return keys
			}
		}
	}
	return nil
}

// field is what conditions need to know about a field of the template. Its type is the same
// in all versions (ADR-021); options can differ.
type field struct {
	Label, Type string
	Options     []string
}

func fieldsOf(versions []templates.Definition) map[string]field {
	out := map[string]field{}
	for _, d := range versions {
		for _, f := range d.Fields {
			options := append(out[f.Key].Options, f.Options...)
			if f.Type == "checkbox" {
				options = []string{"true", "false"}
			}
			out[f.Key] = field{f.Label, f.Type, options}
		}
	}
	return out
}

// checkFields checks what the steps say about fields of the template.
func (d *Definition) checkFields(fields map[string]field) error {
	return each(d.Steps, func(s *Step) error {
		if s.Until != "" {
			if f, ok := fields[s.Until]; !ok || f.Type != "date" && f.Type != "datetime" {
				return s.wrong("the template has no field %q with a date.", s.Until)
			}
		}
		for _, r := range slices.Concat(s.People, s.EscalateTo) {
			if r.Type == "field" && fields[r.Field].Type != "user" {
				return s.wrong("the template has no field %q with a person.", r.Field)
			}
		}
		for _, b := range s.Branches {
			for _, c := range b.If {
				if problem := c.check(fields); problem != "" {
					return s.wrong("%s: %s", b.Name, problem)
				}
			}
		}
		return nil
	})
}

const (
	oneOf    = "one_of"
	noneOf   = "none_of"
	atLeast  = "at_least"
	moreThan = "more_than"
	atMost   = "at_most"
	lessThan = "less_than"
	filled   = "filled"
	empty    = "empty"
)

var numberPattern = regexp.MustCompile(`^-?[0-9]{1,15}(\.[0-9]{1,6})?$`)

// check returns what is wrong, or an empty text.
func (c Condition) check(fields map[string]field) string {
	const wrong = "one of the conditions is not valid."
	kind, options := c.About, []string(nil)
	switch c.About {
	case "field":
		f, ok := fields[c.Field]
		if !ok {
			return fmt.Sprintf("the template has no field %q.", c.Field)
		}
		kind, options = f.Type, f.Options
	case "department":
	case "classification":
		options = []string{"internal", "confidential"}
	default:
		return wrong
	}
	if c.About != "field" && c.Field != "" {
		return wrong
	}
	switch c.Is {
	case filled, empty:
		if len(c.Values) == 0 && c.About != "classification" {
			return ""
		}
	case oneOf, noneOf:
		if len(c.Values) == 0 || len(c.Values) > 200 {
			return wrong
		}
		for _, v := range c.Values {
			switch kind {
			case "select", "multi_select", "checkbox", "classification":
				if !slices.Contains(options, v) {
					return fmt.Sprintf("there is no option %q.", v)
				}
			case "user", "department", "group":
				if id, err := uuid.Parse(v); err != nil || id.String() != v {
					return wrong
				}
			default:
				return wrong
			}
		}
		return ""
	case atLeast, moreThan, atMost, lessThan:
		if len(c.Values) != 1 {
			return wrong
		}
		switch kind {
		case "number", "decimal", "currency":
			if numberPattern.MatchString(c.Values[0]) {
				return ""
			}
		case "date":
			if _, err := time.Parse(time.DateOnly, c.Values[0]); err == nil {
				return ""
			}
		}
	}
	return wrong
}

// met compares the condition with a document.
func (c Condition) met(f *facts) bool {
	var have []string
	switch c.About {
	case "classification":
		have = []string{f.classification}
	case "department":
		have = f.departments
	default:
		have = values(f.fields[c.Field])
	}
	switch c.Is {
	case filled:
		return len(have) > 0
	case empty:
		return len(have) == 0
	case oneOf, noneOf:
		found := slices.ContainsFunc(have, func(v string) bool { return slices.Contains(c.Values, v) })
		return found == (c.Is == oneOf)
	}
	if len(have) != 1 {
		return false // nothing to compare with
	}
	diff := compare(have[0], c.Values[0])
	switch c.Is {
	case atLeast:
		return diff >= 0
	case moreThan:
		return diff > 0
	case atMost:
		return diff <= 0
	case lessThan:
		return diff < 0
	}
	return false
}

// values turns the value of a field into texts.
func values(v any) []string {
	switch v := v.(type) {
	case string:
		return []string{v}
	case bool:
		return []string{strconv.FormatBool(v)}
	case float64:
		return []string{strconv.FormatFloat(v, 'f', -1, 64)}
	case []any:
		out := []string{}
		for _, one := range v {
			out = append(out, values(one)...)
		}
		return out
	}
	return nil
}

// compare works for numbers, exactly, and for dates like 2026-12-31.
func compare(a, b string) int {
	x, ok := new(big.Rat).SetString(a)
	y, also := new(big.Rat).SetString(b)
	if ok && also {
		return x.Cmp(y)
	}
	return strings.Compare(a, b)
}
