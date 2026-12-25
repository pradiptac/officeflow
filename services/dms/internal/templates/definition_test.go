package templates

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
)

func message(err error) string {
	var p *httpapi.Problem
	if errors.As(err, &p) {
		return p.Message
	}
	return fmt.Sprint(err)
}

func parse(t *testing.T, fields string) Definition {
	t.Helper()
	var d Definition
	if err := json.Unmarshal([]byte(`{"fields": [`+fields+`]}`), &d); err != nil {
		t.Fatal(fields, err)
	}
	return d
}

func TestDefinitions(t *testing.T) {
	const kind = `{"key": "kind", "label": "Kind", "type": "select", "options": ["A", "B"]}, `
	for fields, want := range map[string]string{
		``: "",
		`{"key": "a", "label": "A", "type": "text", "max_length": 10, "pattern": "[A-Z]+", "default": "XY"}`:                                    "",
		`{"key": "a", "label": "A", "type": "number", "min": "-5", "max": "5", "default": 0}`:                                                   "",
		`{"key": "a", "label": "A", "type": "currency", "currency": "EUR", "decimals": 2, "min": "0", "max": "10.5"}`:                           "",
		`{"key": "a", "label": "A", "type": "date", "min": "2026-01-01"}`:                                                                       "",
		kind + `{"key": "a", "label": "A", "type": "user", "show_if": {"field": "kind", "is": ["A"]}}`:                                          "",
		`{"key": "c", "label": "C", "type": "checkbox"}, {"key": "a", "label": "A", "type": "text", "show_if": {"field": "c", "is": ["true"]}}`: "",
		`{"key": "a", "label": " ", "type": "text"}`:                                                                                            "Every field needs a name",
		`{"key": "a", "label": "a\u0000", "type": "text"}`:                                                                                      "Every field needs a name",
		`{"key": "1", "label": "A", "type": "text"}`:                                                                                            "A: the key must",
		`{"key": "a", "label": "A", "type": "file"}`:                                                                                            "A: this type",
		`{"key": "a", "label": "A", "type": "text"}, {"key": "a", "label": "B", "type": "text"}`:                                                "Two fields have the key",
		`{"key": "a", "label": "A", "type": "text"}, {"key": "b", "label": "a", "type": "text"}`:                                                "Two fields have the name",
		`{"key": "a", "label": "A", "type": "select"}`:                                                                                          "A: there must be 1 to 200 options",
		`{"key": "a", "label": "A", "type": "select", "options": ["x", "X"]}`:                                                                   "A: the option \"X\" is there twice",
		`{"key": "a", "label": "A", "type": "select", "options": [""]}`:                                                                         "A: every option",
		`{"key": "a", "label": "A", "type": "text", "options": ["x"]}`:                                                                          "A: options cannot be used",
		`{"key": "a", "label": "A", "type": "number", "max_length": 3}`:                                                                         "A: max_length cannot be used",
		`{"key": "a", "label": "A", "type": "textarea", "pattern": "x"}`:                                                                        "A: pattern cannot be used",
		`{"key": "a", "label": "A", "type": "text", "min": "1"}`:                                                                                "A: min and max cannot be used",
		`{"key": "a", "label": "A", "type": "number", "decimals": 1}`:                                                                           "A: decimals cannot be used",
		`{"key": "a", "label": "A", "type": "decimal", "currency": "EUR"}`:                                                                      "A: currency cannot be used",
		`{"key": "a", "label": "A", "type": "user", "default": "x"}`:                                                                            "A: default cannot be used",
		`{"key": "a", "label": "A", "type": "text", "max_length": 1001}`:                                                                        "A: the longest text",
		`{"key": "a", "label": "A", "type": "text", "pattern": "("}`:                                                                            "A: the pattern",
		`{"key": "a", "label": "A", "type": "text", "pattern": "a)|(b"}`:                                                                        "A: the pattern",
		`{"key": "a", "label": "A", "type": "decimal", "decimals": 7}`:                                                                          "A: there can be up to 6",
		`{"key": "a", "label": "A", "type": "currency"}`:                                                                                        "A: the currency",
		`{"key": "a", "label": "A", "type": "number", "min": "x"}`:                                                                              "A: the smallest or largest",
		`{"key": "a", "label": "A", "type": "number", "min": "null"}`:                                                                           "A: the smallest or largest",
		`{"key": "a", "label": "A", "type": "number", "min": "10", "max": "9"}`:                                                                 "A: the smallest value is larger",
		`{"key": "a", "label": "A", "type": "number", "max": "5", "default": 6}`:                                                                "A: the largest possible value is 5.",
		`{"key": "a", "label": "A", "type": "text", "show_if": {"field": "kind", "is": ["A"]}}`:                                                 "A: it can only depend",
		`{"key": "a", "label": "A", "type": "text", "show_if": {"field": "a", "is": ["A"]}}`:                                                    "A: it can only depend",
		`{"key": "t", "label": "T", "type": "text"}, {"key": "a", "label": "A", "type": "text", "show_if": {"field": "t", "is": ["A"]}}`:        "A: it can only depend",
		kind + `{"key": "a", "label": "A", "type": "text", "show_if": {"field": "kind", "is": ["C"]}}`:                                          "A: Kind has no option",
		kind + `{"key": "a", "label": "A", "type": "text", "show_if": {"field": "kind", "is": []}}`:                                             "A: choose the values of Kind",
		strings.TrimSuffix(strings.Repeat(`{"key": "a", "label": "A", "type": "text"},`, 101), ","):                                             "A template can have up to 100",
		`{"key": "a", "label": "A", "type": "select", "options": [` + strings.TrimSuffix(strings.Repeat(`"x",`, 201), ",") + `]}`:               "A: there must be 1 to 200",
		`{"key": "a", "label": "A", "type": "text", "help": "` + strings.Repeat("x", 301) + `"}`:                                                "A: the help",
		`{"key": "a", "label": "A", "type": "text", "pattern": "` + strings.Repeat("x", 201) + `"}`:                                             "A: the pattern",
	} {
		d := parse(t, fields)
		err := d.clean()
		if want == "" && err != nil || want != "" && !strings.HasPrefix(message(err), want) {
			t.Errorf("%.150s\n%s", fields, message(err))
		}
	}
	d := parse(t, `{"key": "a", "label": "A", "type": "currency", "currency": "EUR", "decimals": 2, "min": "0", "max": "10.5", "default": "3"}`)
	if err := d.clean(); err != nil || d.Fields[0].Min != "0.00" || d.Fields[0].Max != "10.50" || string(d.Fields[0].Default) != `"3.00"` || d.Classification != "internal" {
		t.Errorf("final form: %+v %v", d, err)
	}
	if err := (&Definition{Classification: "secret"}).clean(); err == nil {
		t.Error("an unknown classification was accepted")
	}
}

func TestValues(t *testing.T) {
	id := uuid.NewV7().String()
	for _, test := range []struct{ field, value, want string }{
		{`"type": "text"`, `" a b "`, `"a b"`},
		{`"type": "text"`, `"  "`, ``},
		{`"type": "text"`, `"a\nb"`, `!up to 1000`},
		{`"type": "text"`, `5`, `!must be a text`},
		{`"type": "text", "max_length": 3`, `"äöü"`, `"äöü"`},
		{`"type": "text", "max_length": 3`, `"abcd"`, `!up to 3`},
		{`"type": "text", "pattern": "a|bc"`, `"bc"`, `"bc"`},
		{`"type": "text", "pattern": "a|bc", "help": "Like bc."`, `"abc"`, `!expected form. Like bc.`},
		{`"type": "textarea"`, `"a\r\nb"`, `"a\nb"`},
		{`"type": "number"`, `-12`, `-12`},
		{`"type": "number"`, `1.5`, `!whole number`},
		{`"type": "number"`, `"1"`, `!whole number`},
		{`"type": "number"`, `9007199254740991`, `9007199254740991`},
		{`"type": "number"`, `9007199254740992`, `!whole number`},
		{`"type": "number"`, `-9007199254740992`, `!whole number`},
		{`"type": "number", "min": "2", "max": "10"`, `2`, `2`},
		{`"type": "number", "min": "2", "max": "10"`, `1`, `!smallest possible value is 2`},
		{`"type": "number", "min": "2", "max": "10"`, `11`, `!largest possible value is 10`},
		{`"type": "decimal", "decimals": 2`, `"-0"`, `"0.00"`},
		{`"type": "decimal", "decimals": 2`, `"007.5"`, `"7.50"`},
		{`"type": "decimal", "decimals": 2`, `"1.234"`, `!number like 1234.50`},
		{`"type": "decimal", "decimals": 2`, `"1e5"`, `!number like`},
		{`"type": "decimal", "decimals": 2`, `"1/3"`, `!number like`},
		{`"type": "decimal", "decimals": 2`, `1.5`, `!must be a text`},
		{`"type": "decimal", "decimals": 2, "max": "9"`, `"10"`, `!largest possible value is 9.00`},
		{`"type": "currency", "currency": "EUR", "decimals": 2`, `"999999999999999.99"`, `"999999999999999.99"`},
		{`"type": "currency", "currency": "EUR", "decimals": 2`, `"1000000000000000"`, `!number like`},
		{`"type": "currency", "currency": "JPY"`, `"5.0"`, `!number like 123`},
		{`"type": "date"`, `"2028-02-29"`, `"2028-02-29"`},
		{`"type": "date"`, `"2027-02-29"`, `!a date like`},
		{`"type": "date", "max": "2026-12-31"`, `"2027-01-01"`, `!largest possible value is 2026-12-31`},
		{`"type": "datetime"`, `"2026-12-31T23:30:00+05:30"`, `"2026-12-31T18:00:00Z"`},
		{`"type": "datetime"`, `"2026-12-31"`, `!a time like`},
		{`"type": "select", "options": ["A", "B"]`, `"B"`, `"B"`},
		{`"type": "select", "options": ["A", "B"]`, `"b"`, `!no option "b"`},
		{`"type": "multi_select", "options": ["A", "B", "C"]`, `["C", "A", "C"]`, `["A","C"]`},
		{`"type": "multi_select", "options": ["A", "B", "C"]`, `["D"]`, `!no option "D"`},
		{`"type": "multi_select", "options": ["A", "B", "C"]`, `[]`, ``},
		{`"type": "multi_select", "options": ["A", "B", "C"]`, `"A"`, `!list of options`},
		{`"type": "checkbox"`, `true`, `true`},
		{`"type": "checkbox"`, `null`, `false`},
		{`"type": "checkbox"`, `"yes"`, `!yes or no`},
		{`"type": "user"`, `"` + strings.ToUpper(id) + `"`, `"` + id + `"`},
		{`"type": "document"`, `"x"`, `!not a valid ID`},
	} {
		d := parse(t, `{"key": "a", "label": "Amount", `+test.field+`}`)
		if err := d.clean(); err != nil {
			t.Fatal(test.field, message(err))
		}
		got := ""
		values, _, err := d.Values(map[string]json.RawMessage{"a": json.RawMessage(test.value)}, false)
		if err != nil {
			got = message(err)
			if !strings.HasPrefix(got, "Amount: ") {
				t.Errorf("the message does not name the field: %s", got)
			}
		} else if v, ok := values["a"]; ok {
			raw, _ := json.Marshal(v)
			got = string(raw)
		}
		if part, isError := strings.CutPrefix(test.want, "!"); isError && !strings.Contains(got, part) || !isError && got != test.want {
			t.Errorf("%s: %s gives %s, want %s", test.field, test.value, got, test.want)
		}
		// Empty is fine unless the field is required.
		for _, empty := range []map[string]json.RawMessage{{}, {"a": json.RawMessage("null")}} {
			if _, _, err := d.Values(empty, false); err != nil {
				t.Errorf("%s: empty: %s", test.field, message(err))
			}
			d.Fields[0].Required = true
			if _, _, err := d.Values(empty, false); message(err) != "Amount is required." {
				t.Errorf("%s: required: %s", test.field, message(err))
			}
			d.Fields[0].Required = false
		}
	}
}

func TestConditionsAndDefaults(t *testing.T) {
	d := parse(t, `
		{"key": "kind", "label": "Kind", "type": "select", "options": ["Purchase", "Rent"], "default": "Rent"},
		{"key": "extras", "label": "Extras", "type": "multi_select", "options": ["Parking", "Garden"], "show_if": {"field": "kind", "is": ["Rent"]}},
		{"key": "place", "label": "Place", "type": "text", "required": true, "show_if": {"field": "extras", "is": ["Parking"]}},
		{"key": "signed", "label": "Signed", "type": "checkbox"},
		{"key": "why", "label": "Why not", "type": "text", "required": true, "show_if": {"field": "signed", "is": ["false"]}}`)
	if err := d.clean(); err != nil {
		t.Fatal(message(err))
	}
	for _, test := range []struct {
		in       string
		defaults bool
		want     string
	}{
		{`{"signed": true}`, true, `{"kind":"Rent","signed":true}`},
		{`{"signed": true}`, false, `{"signed":true}`},
		{`{"signed": true, "kind": null}`, true, `{"signed":true}`},
		{`{"signed": true, "extras": ["Parking"]}`, true, `Place is required.`},
		{`{"signed": true, "extras": ["Parking"], "place": "P1"}`, true, `{"extras":["Parking"],"kind":"Rent","place":"P1","signed":true}`},
		{`{"signed": true, "kind": "Purchase", "extras": ["Parking"], "place": "P1"}`, true, `{"kind":"Purchase","signed":true}`},
		{`{}`, false, `Why not is required.`},
		{`{"why": "Later", "signed": false}`, false, `{"signed":false,"why":"Later"}`},
		{`{"other": 1}`, false, `The template has no field "other".`},
	} {
		var in map[string]json.RawMessage
		if err := json.Unmarshal([]byte(test.in), &in); err != nil {
			t.Fatal(err)
		}
		values, _, err := d.Values(in, test.defaults)
		raw, _ := json.Marshal(values)
		got := string(raw)
		if err != nil {
			got = message(err)
		}
		if got != test.want {
			t.Errorf("%s gives %s, want %s", test.in, got, test.want)
		}
	}
}

func TestReferences(t *testing.T) {
	user, group := uuid.NewV7(), uuid.NewV7()
	d := parse(t, `{"key": "u", "label": "U", "type": "user"}, {"key": "g", "label": "G", "type": "group"}, {"key": "t", "label": "T", "type": "text"}`)
	text := func(v any) json.RawMessage { raw, _ := json.Marshal(v); return raw }
	_, found, err := d.Values(map[string]json.RawMessage{"u": text(user), "g": text(group), "t": text(uuid.NewV7())}, false)
	if want := []Reference{{"u", "U", "user", user}, {"g", "G", "group", group}}; err != nil || !reflect.DeepEqual(found, want) {
		t.Errorf("references: %v %v", found, err)
	}
}

func TestKeysKeepTheirType(t *testing.T) {
	older := []Definition{parse(t, `{"key": "a", "label": "A", "type": "text"}`), parse(t, `{"key": "b", "label": "B", "type": "date"}`)}
	for fields, ok := range map[string]bool{
		`{"key": "a", "label": "New name", "type": "text"}`: true, `{"key": "c", "label": "A", "type": "number"}`: true,
		`{"key": "a", "label": "A", "type": "number"}`: false, `{"key": "b", "label": "B", "type": "text"}`: false,
	} {
		d := parse(t, fields)
		if err := d.fits(older); (err == nil) != ok {
			t.Errorf("%s: %v", fields, message(err))
		}
	}
}
