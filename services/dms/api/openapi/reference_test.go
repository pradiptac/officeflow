// Package openapi has the descriptions of both APIs. Tests of cmd/api and cmd/platform compare them
// with the code, and the test here compares docs/API.md with them.
package openapi

import (
	"flag"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

var update = flag.Bool("update", false, "write docs/API.md again: make api-docs")

const (
	reference = "../../../../docs/API.md"
	begin     = "<!-- Everything below is written by: make api-docs -->\n"
)

type section struct {
	name  string
	paths []string // the longest beginning wins
}

var ofTenants = []section{
	{"Signing in and state", []string{"/system", "/auth", "/me"}},
	{"Files and storage", []string{"/uploads", "/storage"}},
	{"Documents", []string{"/documents", "/folders", "/document-settings"}},
	{"Archive, retention rules and legal holds", []string{"/documents/{id}/archive", "/documents/{id}/retention-policy", "/documents/{id}/legal-holds", "/departments/{id}/retention-policy", "/retention-policies", "/legal-holds"}},
	{"Destroying documents", []string{"/destruction-requests"}},
	{"Sharing and comments", []string{"/documents/{id}/shares", "/documents/{id}/comments"}},
	{"Links for people outside", []string{"/documents/{id}/external-links", "/external-link"}},
	{"Search", []string{"/search"}},
	{"Templates for documents", []string{"/document-templates"}},
	{"Tags", []string{"/tags"}},
	{"Workflows and tasks", []string{"/workflow", "/documents/{id}/workflows", "/users/{id}/absence"}},
	{"Messages", []string{"/notification"}},
	{"People, departments and groups", []string{"/users", "/departments", "/groups"}},
	{"Roles", []string{"/role"}},
	{"Audit log", []string{"/audit-events"}},
}

var ofPlatform = []section{
	{"Signing in and state", []string{"/system", "/auth", "/platform/me"}},
	{"Organizations", []string{"/platform/tenants"}},
	{"Plans", []string{"/platform/plans"}},
	{"Overview, usage and health", []string{"/platform/overview", "/platform/usage", "/platform/health", "/platform/events"}},
}

func TestReferenceIsUpToDate(t *testing.T) {
	raw, err := os.ReadFile(reference)
	if err != nil {
		t.Fatal(err)
	}
	intro, now, found := strings.Cut(string(raw), begin)
	if !found {
		t.Fatalf("docs/API.md has lost the line %q", begin)
	}
	want := "\n## For the people of an organization and their visitors\n" + write(t, "openapi.yaml", ofTenants) +
		"\n## For operators\n" + write(t, "platform.yaml", ofPlatform)
	if *update {
		if err := os.WriteFile(reference, []byte(intro+begin+want), 0o644); err != nil { //nolint:gosec // a document for everybody
			t.Fatal(err)
		}
	} else if now != want {
		t.Error("docs/API.md does not fit the descriptions of the API any more. Run: make api-docs")
	}
}

func write(t *testing.T, file string, sections []section) string {
	t.Helper()
	raw, err := os.ReadFile(file) //nolint:gosec // one of the two names above
	if err != nil {
		t.Fatal(err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	s := spec{doc.Content[0]}
	names := map[string]string{} // descriptions may name another request by its operationId
	for path, methods := range each(get(s.root, "paths")) {
		for method, op := range each(methods) {
			if method != "parameters" {
				names[text(op, "operationId")] = "`" + strings.ToUpper(method) + " " + short(path) + "`"
			}
		}
	}
	rows := make([]strings.Builder, len(sections))
	for path, methods := range each(get(s.root, "paths")) {
		best, length := -1, 0
		for i, sec := range sections {
			for _, p := range sec.paths {
				if strings.HasPrefix(short(path), p) && len(p) > length {
					best, length = i, len(p)
				}
			}
		}
		if best < 0 {
			t.Fatalf("%s belongs to no section: add it in reference_test.go", path)
		}
		for method, op := range each(methods) {
			if method == "parameters" { // shared by the methods of this path
				continue
			}
			fmt.Fprintf(&rows[best], "| `%s %s` | %s | %s |\n", strings.ToUpper(method), short(path), cell(text(op, "summary")), cell(s.details(op, names)))
		}
	}
	var out strings.Builder
	for i, sec := range sections {
		if rows[i].Len() == 0 {
			t.Fatalf("the section %q is empty", sec.name)
		}
		fmt.Fprintf(&out, "\n### %s\n\n| Request | What it does | Good to know |\n|---|---|---|\n%s", sec.name, rows[i].String())
	}
	return out.String()
}

var camelCase = regexp.MustCompile(`\b[a-z]+[A-Z][A-Za-z]*\b`)

type spec struct{ root *yaml.Node }

func (s spec) details(op *yaml.Node, names map[string]string) string {
	var parts []string
	if security := get(op, "security"); security != nil {
		if len(security.Content) == 0 {
			parts = append(parts, "Without a login.")
		} else {
			parts = append(parts, "For visitors with the cookie of their visit.")
		}
	}
	if d := strings.TrimSpace(text(op, "description")); d != "" {
		if !strings.HasSuffix(d, ".") {
			d += "."
		}
		parts = append(parts, camelCase.ReplaceAllStringFunc(d, func(word string) string {
			if name := names[word]; name != "" {
				return name
			}
			return word
		}))
	}
	var headers, query []string
	if list := get(op, "parameters"); list != nil {
		for _, p := range list.Content {
			p = s.follow(p)
			switch name := "`" + text(p, "name") + "`"; text(p, "in") {
			case "query":
				query = append(query, name)
			case "header":
				headers = append(headers, name)
			}
		}
	}
	if len(headers) > 0 {
		parts = append(parts, "Header: "+strings.Join(headers, ", ")+".")
	}
	if len(query) > 0 {
		parts = append(parts, "In the address: "+strings.Join(query, ", ")+".")
	}
	if body := s.body(op); body != "" {
		parts = append(parts, "Send: "+body+".")
	}
	return strings.Join(parts, " ")
}

// body lists the fields of a request. Those that may be left out stand in brackets.
func (s spec) body(op *yaml.Node) string {
	body := s.follow(get(op, "requestBody"))
	for media, content := range each(get(body, "content")) {
		if media != "application/json" {
			return "the file"
		}
		fields := s.fields(get(content, "schema"))
		if len(fields) == 0 {
			return "see the description"
		}
		return strings.Join(fields, ", ")
	}
	return ""
}

func (s spec) fields(schema *yaml.Node) (fields []string) {
	schema = s.follow(schema)
	var required []string
	if list := get(schema, "required"); list != nil {
		_ = list.Decode(&required)
	}
	for name, field := range each(get(schema, "properties")) {
		switch {
		case text(field, "readOnly") == "true": // only in answers
		case slices.Contains(required, name):
			fields = append(fields, "`"+name+"`")
		default:
			fields = append(fields, "[`"+name+"`]")
		}
	}
	if all := get(schema, "allOf"); all != nil {
		for _, part := range all.Content {
			fields = append(fields, s.fields(part)...)
		}
	}
	return fields
}

func (s spec) follow(n *yaml.Node) *yaml.Node {
	for ref := text(n, "$ref"); ref != ""; ref = text(n, "$ref") {
		n = s.root
		for name := range strings.SplitSeq(strings.TrimPrefix(ref, "#/"), "/") {
			n = get(n, name)
		}
	}
	return n
}

func short(path string) string { return strings.TrimPrefix(path, "/api/v1") }

func cell(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(strings.Join(strings.Fields(s), " "), "/api/v1/", "/"), "|", `\|`)
}

// each goes through a mapping in the order of the file.
func each(n *yaml.Node) func(func(string, *yaml.Node) bool) {
	return func(yield func(string, *yaml.Node) bool) {
		if n == nil {
			return
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			if !yield(n.Content[i].Value, n.Content[i+1]) {
				return
			}
		}
	}
}

func get(n *yaml.Node, key string) *yaml.Node {
	for k, v := range each(n) {
		if k == key {
			return v
		}
	}
	return nil
}

func text(n *yaml.Node, key string) string {
	if v := get(n, key); v != nil {
		return v.Value
	}
	return ""
}
