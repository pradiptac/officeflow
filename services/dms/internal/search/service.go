package search

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/documents"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
)

const (
	longest        = 5 * time.Second // that somebody waits
	deepest        = 10000           // after so many results better words help more than another page
	longestSnippet = 1000            // bytes
	mostSnippets   = 2               // from one place
	mostHits       = 3               // in one snippet
	around         = 70              // characters before and after a hit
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
	return []httpapi.Route{
		{Pattern: "GET /api/v1/search", Handler: s.search},
		{Pattern: "POST /api/v1/search/advanced", Handler: s.advanced},
	}
}

// Result is a document and where the words were found in it.
type Result struct {
	Document documents.Document `json:"document"`
	Snippets []Snippet          `json:"snippets"`
}

// Snippet is a place in the "details", which are the description and the fields, in the
// "content" of the current version, in the name of its "file", or in the name of one of its
// "tags" or in another word for it.
type Snippet struct {
	In     string  `json:"in"`
	Pieces []Piece `json:"pieces"`
}

// Piece is a part of a snippet.
type Piece struct {
	Text string `json:"text"`
	Hit  bool   `json:"hit"`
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
			"params": object{"hl": "true", "hl.method": "unified", "hl.fl": "details,text,labels,file", "hl.snippets": "4", "hl.fragsize": "150", "hl.maxAnalyzedChars": "1100000",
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
			found := a.Highlighting[id.String()]
			snippets := append([]Snippet{}, places("details", found.Details)...)
			snippets = append(snippets, places("tags", found.Labels)...)
			snippets = append(snippets, places("file", found.File)...)
			if versions[i] == d.Version.Number { // a new version does not show the old text
				snippets = append(snippets, places("content", found.Text)...)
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

// places returns the first snippets that people can read.
func places(in string, texts []string) (out []Snippet) {
	for _, text := range texts {
		found := pieces(text)
		if in != "content" { // there the index cuts it, because it can be a million characters
			found = shorten(found)
		}
		size := 0
		for _, p := range found {
			size += len(p.Text)
		}
		// The index also sends empty ones from between two values, and an endless word as a whole.
		if size > 0 && size <= longestSnippet && len(out) < mostSnippets {
			out = append(out, Snippet{in, found})
		}
	}
	return out
}

// shorten leaves some words around the first hits. A field or a description can be long and
// have no sentences.
func shorten(in []Piece) (out []Piece) {
	hits := 0
	for i, p := range in {
		r := []rune(p.Text)
		first, last := i == 0, i == len(in)-1 || hits == mostHits
		room := around
		if !first && !last {
			room = 2 * around
		}
		switch {
		case p.Hit:
			hits++
		case len(r) > room:
			before, after := string(r[:around]), string(r[len(r)-around:])
			if n := strings.LastIndexByte(before, ' '); n > 0 {
				before = before[:n]
			}
			if n := strings.IndexByte(after, ' '); n >= 0 && n < len(after)-1 {
				after = after[n+1:]
			}
			switch {
			case first:
				p.Text = "… " + after
			case last:
				p.Text = before + " …"
			default:
				p.Text = before + " … " + after
			}
		}
		out = append(out, p)
		if last {
			break
		}
	}
	return out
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
