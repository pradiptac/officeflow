// Package templates lets a tenant say which fields its kinds of documents have (ADR-021).
// A template is changed as a draft and published as a version that never changes again.
package templates

import (
	"encoding/json"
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
)

// Definition is the content of a template.
type Definition struct {
	Description    string      `json:"description"`
	Classification string      `json:"classification"` // suggested for new documents
	Tags           []uuid.UUID `json:"tags"`           // suggested for new documents
	Workflow       *uuid.UUID  `json:"workflow"`       // suggested when somebody starts one
	Retention      *uuid.UUID  `json:"retention"`      // the rule that new documents get
	Fields         []Field     `json:"fields"`
}

// Field is one thing to fill in.
type Field struct {
	Key       string          `json:"key"` // the same in all versions, also when the label changes
	Label     string          `json:"label"`
	Type      string          `json:"type"`
	Help      string          `json:"help,omitempty"`
	Required  bool            `json:"required,omitempty"`
	Options   []string        `json:"options,omitempty"`    // select, multi_select
	MaxLength int             `json:"max_length,omitempty"` // text, textarea
	Pattern   string          `json:"pattern,omitempty"`    // text
	Min       string          `json:"min,omitempty"`        // number, decimal, currency, date
	Max       string          `json:"max,omitempty"`
	Decimals  int             `json:"decimals,omitempty"` // decimal, currency
	Currency  string          `json:"currency,omitempty"` // currency
	Default   json.RawMessage `json:"default,omitempty"`
	ShowIf    *Condition      `json:"show_if,omitempty"`
}

// Condition shows a field only if an earlier field has one of these values.
type Condition struct {
	Field string   `json:"field"` // a select, multi_select or checkbox
	Is    []string `json:"is"`    // for a checkbox "true" or "false"
}

const (
	maxFields    = 100
	maxOptions   = 200
	longestLine  = 1000
	longestText  = 5000
	mostDecimals = 6
	largest      = 1<<53 - 1 // browsers count exactly up to here
	dateLayout   = "2006-01-02"
)

// references are the types whose value is the ID of something else.
var references = []string{"user", "department", "group", "document"}

var types = append([]string{"text", "textarea", "number", "decimal", "currency", "date", "datetime", "select", "multi_select", "checkbox"}, references...)

var (
	keyPattern      = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)
	decimalPattern  = regexp.MustCompile(`^-?[0-9]{1,15}(\.[0-9]{1,6})?$`)
)

// clean checks a definition and brings it into its final form.
func (d *Definition) clean() error {
	var ok bool
	if d.Description, ok = text.Lines(d.Description, 1000); !ok {
		return httpapi.Invalid("The description can have up to 1000 visible characters.")
	}
	if d.Classification == "" {
		d.Classification = "internal"
	}
	if d.Classification != "internal" && d.Classification != "confidential" {
		return httpapi.Invalid("classification must be internal or confidential.")
	}
	d.Tags = unique(d.Tags)
	if len(d.Tags) > 20 {
		return httpapi.Invalid("A template can suggest up to 20 tags.")
	}
	if len(d.Fields) > maxFields {
		return httpapi.Invalid("A template can have up to 100 fields.")
	}
	if d.Fields == nil {
		d.Fields = []Field{}
	}
	earlier := map[string]Field{}
	labels := map[string]bool{}
	for i := range d.Fields {
		f := &d.Fields[i]
		if err := f.clean(earlier); err != nil {
			return err
		}
		if _, twice := earlier[f.Key]; twice {
			return httpapi.Invalid(fmt.Sprintf("Two fields have the key %q.", f.Key))
		}
		name := strings.ToLower(f.Label)
		if labels[name] {
			return httpapi.Invalid(fmt.Sprintf("Two fields have the name %q.", f.Label))
		}
		earlier[f.Key], labels[name] = *f, true
	}
	return nil
}

func (f *Field) clean(earlier map[string]Field) error {
	var ok bool
	if f.Label, ok = text.Line(f.Label, 100); !ok || f.Label == "" {
		return httpapi.Invalid("Every field needs a name with up to 100 visible characters.")
	}
	wrong := func(format string, args ...any) error {
		return httpapi.Invalid(f.Label + ": " + fmt.Sprintf(format, args...))
	}
	if !keyPattern.MatchString(f.Key) {
		return wrong("the key must begin with a letter and have up to 40 characters: a to z, 0 to 9 and _.")
	}
	if !slices.Contains(types, f.Type) {
		return wrong("this type of field does not exist.")
	}
	if f.Help, ok = text.Line(f.Help, 300); !ok {
		return wrong("the help can have up to 300 visible characters.")
	}

	// A setting that has no effect would only confuse.
	is := func(types ...string) bool { return slices.Contains(types, f.Type) }
	for _, s := range []struct {
		name string
		set  bool
		fits bool
	}{
		{"options", len(f.Options) > 0, is("select", "multi_select")},
		{"max_length", f.MaxLength != 0, is("text", "textarea")},
		{"pattern", f.Pattern != "", is("text")},
		{"min and max", f.Min != "" || f.Max != "", is("number", "decimal", "currency", "date")},
		{"decimals", f.Decimals != 0, is("decimal", "currency")},
		{"currency", f.Currency != "", is("currency")},
		{"default", f.hasDefault(), !is(references...)},
	} {
		if s.set && !s.fits {
			return wrong("%s cannot be used with this type of field.", s.name)
		}
	}

	switch f.Type {
	case "select", "multi_select":
		if err := f.cleanOptions(wrong); err != nil {
			return err
		}
	case "text", "textarea":
		longest := longestLine
		if f.Type == "textarea" {
			longest = longestText
		}
		if f.MaxLength < 0 || f.MaxLength > longest {
			return wrong("the longest text must have 1 to %d characters.", longest)
		}
		if _, err := f.regexp(); err != nil || len(f.Pattern) > 200 {
			return wrong("the pattern is not a valid regular expression with up to 200 characters.")
		}
	case "decimal", "currency":
		if f.Decimals < 0 || f.Decimals > mostDecimals {
			return wrong("there can be up to %d decimal places.", mostDecimals)
		}
		if f.Type == "currency" && !currencyPattern.MatchString(f.Currency) {
			return wrong("the currency must be a code like EUR.")
		}
	}
	if err := f.cleanLimits(wrong); err != nil {
		return err
	}
	if c := f.ShowIf; c != nil {
		if err := c.check(earlier, wrong); err != nil {
			return err
		}
	}
	if f.hasDefault() {
		value, err := f.value(f.Default)
		if err != nil {
			return err
		}
		if f.Default, err = json.Marshal(value); err != nil {
			return err
		}
	} else {
		f.Default = nil
	}
	return nil
}

func (f *Field) hasDefault() bool { return len(f.Default) > 0 && string(f.Default) != "null" }

func (f *Field) cleanOptions(wrong func(string, ...any) error) error {
	if len(f.Options) == 0 || len(f.Options) > maxOptions {
		return wrong("there must be 1 to %d options.", maxOptions)
	}
	seen := map[string]bool{}
	for i, o := range f.Options {
		o, ok := text.Line(o, 100)
		if !ok || o == "" {
			return wrong("every option must have 1 to 100 visible characters.")
		}
		if seen[strings.ToLower(o)] {
			return wrong("the option %q is there twice.", o)
		}
		seen[strings.ToLower(o)] = true
		f.Options[i] = o
	}
	return nil
}

func (f *Field) cleanLimits(wrong func(string, ...any) error) error {
	bare := *f // without the limits, to check them like values
	bare.Min, bare.Max = "", ""
	for _, limit := range []*string{&f.Min, &f.Max} {
		if *limit == "" {
			continue
		}
		raw := json.RawMessage(*limit)
		if f.Type != "number" {
			raw, _ = json.Marshal(*limit) //nolint:errchkjson // a string
		}
		value, err := bare.value(raw)
		if err != nil || value == nil {
			return wrong("the smallest or largest value is not valid.")
		}
		*limit = fmt.Sprint(value)
	}
	if f.Min != "" && f.Max != "" && f.compare(f.Min, f.Max) > 0 {
		return wrong("the smallest value is larger than the largest one.")
	}
	return nil
}

func (c *Condition) check(earlier map[string]Field, wrong func(string, ...any) error) error {
	other, ok := earlier[c.Field]
	possible := other.Options
	if other.Type == "checkbox" {
		possible = []string{"true", "false"}
	}
	if !ok || len(possible) == 0 {
		return wrong("it can only depend on an earlier field with options or a checkbox.")
	}
	if len(c.Is) == 0 {
		return wrong("choose the values of %s with which it is shown.", other.Label)
	}
	for _, v := range c.Is {
		if !slices.Contains(possible, v) {
			return wrong("%s has no option %q.", other.Label, v)
		}
	}
	return nil
}

// fits checks that a key means the same type in all versions. Otherwise the values of old
// and new documents could not be compared or searched together.
func (d *Definition) fits(older []Definition) error {
	for _, o := range older {
		for _, was := range o.Fields {
			for _, f := range d.Fields {
				if f.Key == was.Key && f.Type != was.Type {
					return httpapi.Invalid(fmt.Sprintf("%s: a published version has the key %q with another type. Add a new field instead.", f.Label, f.Key))
				}
			}
		}
	}
	return nil
}

// Reference is a value that names something else in the tenant. The caller checks that it exists.
type Reference struct {
	Key   string
	Label string
	Kind  string // user, department, group or document
	ID    uuid.UUID
}

// Values checks what was filled in and returns it in its final form. Fields that are not
// shown are left out. With defaults, a field that is missing gets its default; one that is
// null stays empty.
func (d *Definition) Values(in map[string]json.RawMessage, defaults bool) (map[string]any, []Reference, error) {
	for key := range in {
		if !slices.ContainsFunc(d.Fields, func(f Field) bool { return f.Key == key }) {
			return nil, nil, httpapi.Invalid(fmt.Sprintf("The template has no field %q.", key))
		}
	}
	out, found := map[string]any{}, []Reference{}
	for _, f := range d.Fields {
		if f.ShowIf != nil && !f.ShowIf.met(out) {
			continue
		}
		raw, given := in[f.Key]
		if !given && defaults {
			raw = f.Default
		}
		value, err := f.value(raw)
		if err != nil {
			return nil, nil, err
		}
		if value == nil || f.Type == "checkbox" && value == false {
			if f.Required {
				return nil, nil, httpapi.Invalid(f.Label + " is required.")
			}
			if value == nil {
				continue
			}
		}
		if slices.Contains(references, f.Type) {
			id, err := uuid.Parse(fmt.Sprint(value))
			if err != nil {
				return nil, nil, httpapi.Invalid(f.Label + ": this is not a valid ID.")
			}
			value = id.String()
			found = append(found, Reference{f.Key, f.Label, f.Type, id})
		}
		out[f.Key] = value
	}
	return out, found, nil
}

func (c *Condition) met(values map[string]any) bool {
	switch v := values[c.Field].(type) {
	case bool:
		return slices.Contains(c.Is, strconv.FormatBool(v))
	case string:
		return slices.Contains(c.Is, v)
	case []string:
		return slices.ContainsFunc(v, func(v string) bool { return slices.Contains(c.Is, v) })
	}
	return false // empty, or not shown itself
}

// value checks one value. nil means empty.
func (f *Field) value(raw json.RawMessage) (any, error) {
	wrong := func(format string, args ...any) error {
		return httpapi.Invalid(f.Label + ": " + fmt.Sprintf(format, args...))
	}
	empty := len(raw) == 0 || string(raw) == "null"
	switch f.Type {
	case "checkbox":
		var on bool
		if !empty && json.Unmarshal(raw, &on) != nil {
			return nil, wrong("this must be yes or no.")
		}
		return on, nil
	case "number":
		if empty {
			return nil, nil
		}
		var n int64
		if json.Unmarshal(raw, &n) != nil || n > largest || n < -largest {
			return nil, wrong("this must be a whole number.")
		}
		return n, f.within(strconv.FormatInt(n, 10), wrong)
	case "multi_select":
		var chosen []string
		if !empty && json.Unmarshal(raw, &chosen) != nil {
			return nil, wrong("this must be a list of options.")
		}
		for _, c := range chosen {
			if !slices.Contains(f.Options, c) {
				return nil, wrong("there is no option %q.", c)
			}
		}
		sorted := []string{} // in the order of the template
		for _, o := range f.Options {
			if slices.Contains(chosen, o) {
				sorted = append(sorted, o)
			}
		}
		if len(sorted) == 0 {
			return nil, nil
		}
		return sorted, nil
	}

	var s string
	if !empty && json.Unmarshal(raw, &s) != nil {
		return nil, wrong("this must be a text.")
	}
	longest, clean := longestLine, text.Line
	if f.Type == "textarea" {
		longest, clean = longestText, text.Lines
	}
	if f.MaxLength > 0 {
		longest = f.MaxLength
	}
	s, ok := clean(s, longest)
	if !ok {
		return nil, wrong("this can have up to %d visible characters.", longest)
	}
	if s == "" {
		return nil, nil
	}
	switch f.Type {
	case "text":
		if pattern, err := f.regexp(); err != nil || pattern != nil && !pattern.MatchString(s) {
			if f.Help != "" {
				return nil, wrong("this does not have the expected form. %s", f.Help)
			}
			return nil, wrong("this does not have the expected form.")
		}
	case "select":
		if !slices.Contains(f.Options, s) {
			return nil, wrong("there is no option %q.", s)
		}
	case "decimal", "currency":
		_, fraction, _ := strings.Cut(s, ".")
		if !decimalPattern.MatchString(s) || len(fraction) > f.Decimals {
			return nil, wrong("this must be a number like %s.", decimal("1234.5").FloatString(f.Decimals))
		}
		s = decimal(s).FloatString(f.Decimals)
		return s, f.within(s, wrong)
	case "date":
		if _, err := time.Parse(dateLayout, s); err != nil {
			return nil, wrong("this must be a date like 2026-12-31.")
		}
		return s, f.within(s, wrong)
	case "datetime":
		at, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return nil, wrong("this must be a time like 2026-12-31T15:04:05Z.")
		}
		return at.UTC().Format(time.RFC3339), nil
	}
	return s, nil
}

// Operand checks a value that others are compared with. It can be outside of the limits, and
// it can have more decimal places than the field. For a list it is one option.
func (f *Field) Operand(raw json.RawMessage) (any, error) {
	bare := *f
	bare.Min, bare.Max = "", ""
	if f.Type == "decimal" || f.Type == "currency" {
		bare.Decimals = mostDecimals
	}
	if f.Type == "multi_select" { // one of the options
		bare.Type = "select"
	}
	value, err := bare.value(raw)
	if err != nil || !slices.Contains(references, f.Type) || value == nil {
		return value, err
	}
	id, err := uuid.Parse(fmt.Sprint(value))
	if err != nil {
		return nil, httpapi.Invalid(f.Label + ": this is not a valid ID.")
	}
	return id.String(), nil
}

func (f *Field) regexp() (*regexp.Regexp, error) {
	if f.Pattern == "" {
		return nil, nil
	}
	if _, err := regexp.Compile(f.Pattern); err != nil { // "a)|(b" would only fit into the brackets below
		return nil, err
	}
	return regexp.Compile(`^(?:` + f.Pattern + `)$`)
}

func decimal(s string) *big.Rat {
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return new(big.Rat)
	}
	return r
}

func (f *Field) compare(a, b string) int {
	if f.Type == "date" {
		return strings.Compare(a, b) // the year has four digits
	}
	return decimal(a).Cmp(decimal(b))
}

func (f *Field) within(value string, wrong func(string, ...any) error) error {
	if f.Min != "" && f.compare(value, f.Min) < 0 {
		return wrong("the smallest possible value is %s.", f.Min)
	}
	if f.Max != "" && f.compare(value, f.Max) > 0 {
		return wrong("the largest possible value is %s.", f.Max)
	}
	return nil
}

func unique(ids []uuid.UUID) []uuid.UUID {
	out := []uuid.UUID{}
	for _, id := range ids {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}
