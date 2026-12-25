package search

import (
	"strings"
	"unicode"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
)

const (
	mostWords = 20
	// Where a word counts more. The beginning of a word also counts, but less.
	wholeWords = "number^30 title^10 labels^5 names^5 file^4 details^2 text"
	beginnings = "number^6 title^2 labels names file^0.8 details^0.4 text^0.2"
)

// term is a word or a "phrase in quotes". A minus before it means: without it.
type term struct {
	text    string
	without bool
	phrase  bool
}

// parse never fails: whatever people type is a search for something.
func parse(q string) (terms []term) {
	var t term
	var word strings.Builder
	quoted := false
	end := func() {
		t.text = word.String()
		if strings.ContainsFunc(t.text, readable) && len(terms) < mostWords {
			terms = append(terms, t)
		}
		word.Reset()
		t = term{}
	}
	for _, r := range q {
		switch {
		case strings.ContainsRune(`"“”„`, r):
			minus := t.without && word.Len() == 0
			end()
			quoted = !quoted
			t.phrase, t.without = quoted, quoted && minus
		case unicode.IsSpace(r) && !quoted:
			end()
		case r == '-' && word.Len() == 0 && !quoted:
			t.without = true
		default:
			word.WriteRune(r)
		}
	}
	end()
	return terms
}

func readable(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// query finds the term in any field.
func (t term) query() any {
	in := func(fields, text string) any {
		return object{"edismax": object{"qf": fields, "query": text, "uf": "-*", "tie": "0.1"}}
	}
	whole := in(wholeWords, `"`+strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(t.text)+`"`)
	if t.phrase || t.without || len([]rune(t.text)) < 2 || strings.ContainsFunc(t.text, func(r rune) bool { return !readable(r) && !unicode.IsMark(r) }) {
		return whole
	}
	return object{"bool": object{"should": []any{whole, in(beginnings, t.text+"*")}}}
}

// question asks for documents with all terms.
func question(terms []term) any {
	must, not, all := []any{}, []any{}, []string{}
	for _, t := range terms {
		if t.without {
			not = append(not, t.query())
		} else {
			must = append(must, t.query())
			all = append(all, t.text)
		}
	}
	if len(must) == 0 {
		must = []any{"*:*"}
	}
	parts := object{"must": must, "must_not": not}
	if len(all) > 1 { // best if they stand next to each other
		parts["should"] = []any{term{text: strings.Join(all, " "), phrase: true}.query()}
	}
	return object{"bool": parts}
}

func equals(field, value string) any { return object{"term": object{"f": field, "query": value}} }

func oneOf(field string, ids []uuid.UUID) any {
	values := make([]string, len(ids))
	for i, id := range ids {
		values[i] = id.String()
	}
	return object{"terms": object{"f": field, "query": strings.Join(values, ",")}}
}

// visible is the filter for one person in one tenant: access.Scope.Where for the index.
// It must not be asked for somebody whose access is denied everywhere.
func visible(tenant uuid.UUID, r access.Rules) any {
	must, not := []any{equals("tenant", tenant.String())}, []any{equals("trash", "true")}
	if len(r.NotIn) > 0 {
		not = append(not, oneOf("department", r.NotIn))
	}
	if !r.Allowed {
		some := []any{equals("owner", r.Owner.String())}
		if len(r.In) > 0 {
			some = append(some, oneOf("department", r.In))
		}
		if len(r.Member) > 0 {
			some = append(some, object{"bool": object{"must": []any{equals("classification", "internal"), oneOf("department", r.Member)}}})
		}
		if len(r.Documents) > 0 {
			some = append(some, oneOf("id", r.Documents))
		}
		must = append(must, object{"bool": object{"should": some}})
	}
	return object{"bool": object{"must": must, "must_not": not}}
}
