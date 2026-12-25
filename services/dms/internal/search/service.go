package search

import (
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/documents"
	"github.com/pradiptac/officeflow/services/dms/internal/identity"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

const (
	longest        = 5 * time.Second // that somebody waits
	deepest        = 10000           // after so many results better words help more than another page
	longestSnippet = 1000            // bytes
	// Around the words that were found. People cannot type them.
	hitStart, hitEnd = "\ue000", "\ue001"
)

var errAway = &httpapi.Problem{Status: http.StatusServiceUnavailable, Code: "SEARCH_UNAVAILABLE", Message: "The search does not work at the moment. Your documents are safe; you can still find them under Documents."}

// Service answers searches.
type Service struct {
	db    *postgres.DB
	index *Index
	keys  *secret.Keys
	log   *slog.Logger
}

// New returns the service. The index should only be able to read.
func New(db *postgres.DB, index *Index, keys *secret.Keys, log *slog.Logger) *Service {
	return &Service{db, index, keys, log}
}

// Routes returns the endpoints of this package. All need a session.
func (s *Service) Routes() []httpapi.Route {
	return []httpapi.Route{{Pattern: "GET /api/v1/search", Handler: s.search}}
}

// Result is a document and where the words were found in it.
type Result struct {
	Document documents.Document `json:"document"`
	Snippets []Snippet          `json:"snippets"`
}

// Snippet is a place in the "details", which are the description and the fields, or in the
// "content" of the current version.
type Snippet struct {
	In     string  `json:"in"`
	Pieces []Piece `json:"pieces"`
}

// Piece is a part of a snippet.
type Piece struct {
	Text string `json:"text"`
	Hit  bool   `json:"hit"`
}

func (s *Service) search(w http.ResponseWriter, r *http.Request) error {
	limit, sealed, err := httpapi.Page(r)
	if err != nil {
		return err
	}
	tenant, user := tenancy.From(r.Context()).ID, identity.From(r.Context()).UserID
	// The cursor is a position in the index. It is encrypted because it also counts documents
	// that this person must not know about.
	purpose, start := "search "+user.String(), 0
	if sealed != "" {
		b, err := s.keys.Open([]byte(sealed), purpose)
		if err == nil {
			start, err = strconv.Atoi(string(b))
		}
		if err != nil {
			return httpapi.Invalid("cursor is not valid.")
		}
	}
	q := r.URL.Query().Get("q")
	if utf8.RuneCountInString(q) > 500 {
		return httpapi.Invalid("q can have up to 500 characters.")
	}
	terms := parse(q)
	filters, err := filters(r, user)
	if err != nil {
		return err
	}
	order, err := order(r.URL.Query(), len(terms) > 0)
	if err != nil {
		return err
	}

	results, next := []Result{}, -1
	if strings.TrimSpace(q) == "" || len(terms) > 0 {
		ctx, cancel := context.WithTimeout(r.Context(), longest)
		defer cancel()
		if results, next, err = s.find(ctx, tenant, user, question(terms), filters, order, start, limit); err != nil {
			return err
		}
	}
	var cursor *string
	if next >= 0 && next < deepest {
		cursor = new(base64.RawURLEncoding.EncodeToString(s.keys.Seal(fmt.Appendf(nil, "%05d", next), purpose)))
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"results": results, "next_cursor": cursor})
	return nil
}

// find asks the index and returns only what the database allows. next is the position of the
// first result that does not fit any more, or -1.
func (s *Service) find(ctx context.Context, tenant, user uuid.UUID, question any, filters []any, order string, start, limit int) (results []Result, next int, err error) {
	results = []Result{}
	var rules access.Rules
	if err := s.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
		scope, err := access.Documents(ctx, tx, tenant, user, access.ViewDocuments)
		if err == nil {
			rules, err = scope.Rules(ctx, tx, tenant)
		}
		return err
	}); err != nil {
		return nil, 0, err
	}
	if rules.Denied {
		return results, -1, nil
	}
	filters = append([]any{visible(tenant, rules)}, filters...)
	// Usually one round is enough. More are only needed while the index is behind the database.
	for rows := limit + 1; start < deepest; rows = min(2*rows, 1000) {
		var a answer
		if err := s.index.call(ctx, "/select", object{
			"query": question, "filter": filters, "sort": order, "offset": start, "limit": rows, "fields": "id,version",
			"params": object{"hl": "true", "hl.method": "unified", "hl.fl": "details,text", "hl.snippets": "2", "hl.fragsize": "150", "hl.maxAnalyzedChars": "1100000",
				"f.text.hl.bs.type": "WORD", // texts from files often have no sentences
				"hl.tag.pre":        hitStart, "hl.tag.post": hitEnd},
		}, &a); err != nil {
			s.log.WarnContext(ctx, "search failed", "error", err)
			return nil, 0, errAway
		}
		ids, versions := make([]uuid.UUID, len(a.Response.Docs)), make([]int, len(a.Response.Docs))
		for i, d := range a.Response.Docs {
			ids[i], versions[i] = d.ID, d.Version
		}
		var allowed map[uuid.UUID]documents.Document
		if err := s.db.InTenant(ctx, tenant, func(tx pgx.Tx) (err error) {
			allowed, err = documents.Among(ctx, tx, tenant, user, ids)
			return err
		}); err != nil {
			return nil, 0, err
		}
		for i, id := range ids {
			d, ok := allowed[id]
			if !ok {
				continue
			}
			if len(results) == limit {
				return results, start + i, nil
			}
			snippets, found := []Snippet{}, a.Highlighting[id.String()]
			for _, text := range found.Details {
				snippets = append(snippets, Snippet{"details", pieces(text)})
			}
			if versions[i] == d.Version.Number { // a new version does not show the old text
				for _, text := range found.Text {
					if len(text) > longestSnippet { // one endless word
						continue
					}
					snippets = append(snippets, Snippet{"content", pieces(text)})
				}
			}
			results = append(results, Result{d, snippets})
		}
		if len(ids) < rows {
			break
		}
		start += rows
	}
	return results, -1, nil
}

// pieces takes a snippet apart at the marks of the index.
func pieces(snippet string) (out []Piece) {
	for snippet != "" {
		before, rest, _ := strings.Cut(snippet, hitStart)
		if before != "" {
			out = append(out, Piece{before, false})
		}
		hit, after, _ := strings.Cut(rest, hitEnd)
		if hit != "" {
			out = append(out, Piece{hit, true})
		}
		snippet = after
	}
	return out
}

func order(q url.Values, words bool) (string, error) {
	switch q.Get("sort") {
	case "":
		if words {
			return "score desc, id desc", nil
		}
		return "id desc", nil
	case "newest": // the IDs grow with time
		return "id desc", nil
	case "oldest":
		return "id asc", nil
	}
	return "", httpapi.Invalid("sort must be newest or oldest.")
}

func filters(r *http.Request, me uuid.UUID) (out []any, err error) {
	q := r.URL.Query()
	for name, field := range map[string]string{"department": "department", "template": "template", "tag": "tags", "owner": "owner"} {
		if name == "owner" && q.Get(name) == "me" {
			out = append(out, equals(field, me.String()))
			continue
		}
		id, err := httpapi.QueryID(r, name)
		if err != nil {
			return nil, err
		}
		if id != nil {
			out = append(out, equals(field, id.String()))
		}
	}
	for name, allowed := range map[string][]string{
		"classification": {"internal", "confidential"},
		"kind":           kinds,
		"workflow":       {"running", "returned", "approved", "completed", "rejected", "cancelled"},
	} {
		v := q.Get(name)
		if v == "" {
			continue
		}
		if !slices.Contains(allowed, v) {
			return nil, httpapi.Invalid(name + " must be one of: " + strings.Join(allowed, ", ") + ".")
		}
		out = append(out, equals(name, v))
	}
	for name, limits := range map[string][2]string{"created_from": {"[", " TO *]"}, "created_before": {"[* TO ", "}"}} {
		v := q.Get(name)
		if v == "" {
			continue
		}
		at, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return nil, httpapi.Invalid(name + " must be a time like 2026-12-31T00:00:00Z.")
		}
		out = append(out, "created:"+limits[0]+at.UTC().Format("2006-01-02T15:04:05Z")+limits[1])
	}
	return out, nil
}
