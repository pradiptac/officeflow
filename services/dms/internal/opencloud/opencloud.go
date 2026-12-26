// Package opencloud is the only place that talks to OpenCloud. A Client reaches the
// instance of one tenant with one service account. It knows nothing about documents or
// permissions: whoever calls it has checked them before. The behaviour it relies on is
// described in docs/UPSTREAM_OPENCLOUD.md and tested by contract_test.go.
package opencloud

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
)

var (
	// ErrNotFound means that the instance knows no such file, or not for this account.
	ErrNotFound = errors.New("file not found")
	// ErrNotReady means that the content has not reached the storage yet. It can stay
	// like this for good, so waiting needs a limit.
	ErrNotReady = errors.New("file content is not ready")
)

// StatusError is an unexpected answer. It never means that a file is gone. Even 401 can
// be temporary, for a while after the instance had a problem.
type StatusError struct {
	Status  int
	Action  string
	Message string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("opencloud answered %d to %s: %s", e.Status, e.Action, e.Message)
}

// HasStatus tells whether OpenCloud answered with this status.
func HasStatus(err error, status int) bool {
	var s *StatusError
	return errors.As(err, &s) && s.Status == status
}

// TokenSource gives access tokens of a service account.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
}

// Client can be used by several goroutines.
type Client struct {
	endpoint string
	tokens   TokenSource
	http     *http.Client
}

// New returns a client for the instance at an address like https://files.example.
func New(endpoint string, tokens TokenSource) *Client {
	return &Client{endpoint, tokens, &http.Client{
		// Files can take long, so only the steps around the transfer have a limit. The
		// caller limits the whole with its context.
		Transport: measure.Transport("opencloud", &http.Transport{
			DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
			TLSHandshakeTimeout:   5 * time.Second,
			ResponseHeaderTimeout: time.Minute,
			IdleConnTimeout:       time.Minute,
			MaxIdleConnsPerHost:   16,
		}),
		// The token must not follow a redirect to another place.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// request sends content of the given size and expects one of the statuses. The caller closes the body.
func (c *Client) request(ctx context.Context, method, path string, header map[string]string, content io.Reader, size int64, expect ...int) (*http.Response, error) {
	if size == 0 {
		content = http.NoBody // otherwise the size counts as unknown
	}
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint+path, content)
	if err != nil {
		return nil, err
	}
	token, err := c.tokens.Token(ctx)
	if err != nil {
		return nil, err
	}
	req.ContentLength = size
	req.Header.Set("Authorization", "Bearer "+token)
	for name, value := range header {
		req.Header.Set(name, value)
	}
	resp, err := c.http.Do(req) //nolint:gosec // the address was set by an operator
	if err != nil {
		return nil, fmt.Errorf("opencloud: %w", err)
	}
	for _, status := range expect {
		if resp.StatusCode == status {
			return resp, nil
		}
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusNotFound:
		return nil, ErrNotFound
	case http.StatusTooEarly:
		return nil, ErrNotReady
	}
	message, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
	return nil, &StatusError{resp.StatusCode, method + " " + path, string(message)}
}

func (c *Client) do(ctx context.Context, method, path string, content io.Reader, size int64, expect ...int) (http.Header, error) {
	resp, err := c.request(ctx, method, path, nil, content, size, expect...)
	if err != nil {
		return nil, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20)) // so that the connection can be used again
	return resp.Header, resp.Body.Close()
}

func dav(id string, parts ...string) string {
	path := "/dav/spaces/" + url.PathEscape(id)
	for _, part := range parts {
		path += "/" + url.PathEscape(part)
	}
	return path
}

// Put stores a new file in a folder of the space and returns its permanent ID. The folder
// is created if needed. The name must never have been used before: OpenCloud would
// overwrite the file without saying so. Success means "received", not "stored" (ADR-007).
func (c *Client) Put(ctx context.Context, space, folder, name string, content io.Reader, size int64) (string, error) {
	if _, err := c.do(ctx, "MKCOL", dav(space, folder), nil, 0, http.StatusCreated, http.StatusMethodNotAllowed); err != nil {
		return "", fmt.Errorf("create folder: %w", err)
	}
	header, err := c.do(ctx, http.MethodPut, dav(space, folder, name), content, size, http.StatusCreated)
	if err != nil {
		return "", err
	}
	id := header.Get("OC-FileId")
	if !strings.HasPrefix(id, space+"!") {
		return "", fmt.Errorf("opencloud stored the file under an unexpected ID %q", id)
	}
	return id, nil
}

// Open returns the content of a file from a position to the end. The caller closes it.
func (c *Client) Open(ctx context.Context, id string, from int64) (io.ReadCloser, error) {
	header, status := map[string]string(nil), http.StatusOK
	if from > 0 {
		header, status = map[string]string{"Range": fmt.Sprintf("bytes=%d-", from)}, http.StatusPartialContent
	}
	resp, err := c.request(ctx, http.MethodGet, dav(id), header, nil, 0, status)
	if err != nil {
		return nil, err
	}
	if got := resp.Header.Get("Content-Range"); from > 0 && !strings.HasPrefix(got, fmt.Sprintf("bytes %d-", from)) {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("opencloud sent another part of the file: %q", got)
	}
	return resp.Body, nil
}

// Trash moves a file to the trash of the space.
func (c *Client) Trash(ctx context.Context, id string) error {
	_, err := c.do(ctx, http.MethodDelete, dav(id), nil, 0, http.StatusNoContent)
	return err
}

// TrashByName does the same for a file or folder whose ID is not known.
func (c *Client) TrashByName(ctx context.Context, space string, path ...string) error {
	if len(path) == 0 {
		return errors.New("this would be the whole space")
	}
	_, err := c.do(ctx, http.MethodDelete, dav(space, path...), nil, 0, http.StatusNoContent)
	return err
}

// Purge destroys a file that is in the trash. The account for the daily work must not do this.
// Only success means that the content is gone. After any other answer it can be there although
// the trash does not list it any more, and asking again does not help then.
func (c *Client) Purge(ctx context.Context, id string) error {
	space, file, ok := strings.Cut(id, "!")
	if !ok {
		return fmt.Errorf("%q is not a file ID", id)
	}
	_, err := c.do(ctx, http.MethodDelete, "/dav/spaces/trash-bin/"+url.PathEscape(space)+"/"+url.PathEscape(file), nil, 0, http.StatusNoContent)
	return err
}

func (c *Client) graph(ctx context.Context, method, path string, in, out any, expect ...int) error {
	var content []byte
	if in != nil {
		var err error
		if content, err = json.Marshal(in); err != nil {
			return err
		}
	}
	resp, err := c.request(ctx, method, "/graph"+path, map[string]string{"Content-Type": "application/json"}, bytes.NewReader(content), int64(len(content)), expect...)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out); err != nil {
		return fmt.Errorf("unreadable answer for %s: %w", path, err)
	}
	return nil
}

// Me returns the ID of the service account in this instance. The first request with a new
// account creates it there.
func (c *Client) Me(ctx context.Context) (string, error) {
	var me struct{ ID string }
	if err := c.graph(ctx, http.MethodGet, "/v1.0/me", nil, &me, http.StatusOK); err != nil {
		return "", err
	}
	if me.ID == "" {
		return "", errors.New("opencloud does not know the service account")
	}
	return me.ID, nil
}

// EnsureSpace returns the space with this name and creates it if needed.
func (c *Client) EnsureSpace(ctx context.Context, name string) (string, error) {
	type drive struct{ ID, Name, DriveType string }
	var drives struct{ Value []drive }
	if err := c.graph(ctx, http.MethodGet, "/v1.0/me/drives", nil, &drives, http.StatusOK); err != nil {
		return "", err
	}
	id := ""
	for _, d := range drives.Value {
		if d.Name == name && d.DriveType == "project" {
			if id != "" {
				return "", fmt.Errorf("there are several spaces with the name %q", name)
			}
			id = d.ID
		}
	}
	if id != "" {
		return id, nil
	}
	var created drive
	// Without a quota of 0, which means none, OpenCloud stops at 1 GB. The DMS has its own.
	err := c.graph(ctx, http.MethodPost, "/v1.0/drives", map[string]any{"name": name, "driveType": "project", "quota": map[string]any{"total": 0}}, &created, http.StatusCreated)
	if err == nil && created.ID == "" {
		err = errors.New("opencloud created a space without an ID")
	}
	return created.ID, err
}

// Roles in a space. "Can manage" is the only one with which single files can be destroyed.
const (
	editor  = "58c63c02-1d89-4572-916a-870abc5a1b7d" // "Can edit" for spaces: no purging, no members
	manager = "312c0871-5ef7-4b3a-85b6-0e4074c64049" // "Can manage"
)

// AddEditor lets an account read, write and trash files in the space.
func (c *Client) AddEditor(ctx context.Context, space, account string) error {
	return c.invite(ctx, space, account, editor)
}

// AddManager lets an account also destroy files.
func (c *Client) AddManager(ctx context.Context, space, account string) error {
	return c.invite(ctx, space, account, manager)
}

func (c *Client) invite(ctx context.Context, space, account, role string) error {
	return c.graph(ctx, http.MethodPost, "/v1beta1/drives/"+url.PathEscape(space)+"/root/invite", map[string]any{
		"recipients": []any{map[string]any{"objectId": account, "@libre.graph.recipient.type": "user"}},
		"roles":      []string{role},
	}, nil, http.StatusOK, http.StatusConflict) // conflict: has access already
}
