// Package search finds documents by words and properties (ADR-026). Solr holds an index that
// can be made again at any time. It proposes documents; PostgreSQL decides who sees them.
package search

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
)

// Index is the connection to Solr. The account decides whether it can write.
type Index struct {
	core     string
	user     string
	password string
	http     *http.Client
}

// Open takes an address with a login, such as http://dms_search:password@solr:8983/solr.
// It does not connect yet.
func Open(address string) (*Index, error) {
	u, err := url.Parse(address)
	if err != nil || u.User == nil {
		return nil, errors.New("the address of the search index needs a user and a password") // the original error can show it
	}
	x := &Index{user: u.User.Username(), http: &http.Client{Timeout: 30 * time.Second, Transport: measure.Transport("solr", http.DefaultTransport)}}
	x.password, _ = u.User.Password()
	u.User = nil
	x.core = strings.TrimRight(u.String(), "/") + "/documents"
	return x, nil
}

// answerError says how Solr has refused something. Its words can contain what was searched
// or written, so they are not kept.
type answerError int

func (e answerError) Error() string { return fmt.Sprintf("the search index answered %d", int(e)) }

func (x *Index) call(ctx context.Context, path string, body, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, x.core+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	r.SetBasicAuth(x.user, x.password)
	resp, err := x.http.Do(r)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return answerError(resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(out); err != nil {
		return fmt.Errorf("the search index sent something else than expected: %w", err)
	}
	return nil
}

// Check tells whether the index can be searched.
func (x *Index) Check(ctx context.Context) error {
	return x.call(ctx, "/select", object{"query": "*:*", "limit": 0}, &answer{})
}

// write adds or replaces entries. One that is older than what is there changes nothing.
func (x *Index) write(ctx context.Context, entries []entry) error {
	return x.call(ctx, "/update", entries, &struct{}{})
}

func (x *Index) remove(ctx context.Context, ids []uuid.UUID) error {
	return x.call(ctx, "/update", object{"delete": ids}, &struct{}{})
}

type object = map[string]any

type answer struct {
	Response struct {
		Docs []struct {
			ID      uuid.UUID `json:"id"`
			Stamp   int64     `json:"stamp"`
			Version int       `json:"version"`
		} `json:"docs"`
	} `json:"response"`
	Highlighting map[string]struct {
		Details []string `json:"details"`
		Labels  []string `json:"labels"`
		File    []string `json:"file"`
		Text    []string `json:"text"`
	} `json:"highlighting"`
}
