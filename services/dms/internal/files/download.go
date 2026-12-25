package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"mime"
	"net/http"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/opencloud"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

var errUnavailable = problem(http.StatusServiceUnavailable, "FILE_UNAVAILABLE", "The file cannot be loaded at the moment. Try again later.")

// Send answers with the content of a stored file of the tenant. The caller has checked that
// the person may have it. It is an attachment, unless the caller names the type under which
// the browser may show it inside a page. Only types that cannot run anything belong there.
func (s *Service) Send(w http.ResponseWriter, r *http.Request, id uuid.UUID, name, show string) error {
	tenant, ctx := tenancy.From(r.Context()), r.Context()
	var endpoint string
	f := &content{ctx: ctx, limit: http.NewResponseController(w)}
	err := s.db.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT p.endpoint, f.external_id, f.size, f.sha256
			FROM files f JOIN file_platforms p ON p.tenant_id = f.tenant_id AND p.id = f.platform_id
			WHERE f.tenant_id = $1 AND f.id = $2`, tenant.ID, id).Scan(&endpoint, &f.id, &f.size, &f.sha256)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.ErrNotFound
	}
	if err != nil {
		return err
	}
	f.client = s.platforms.client(tenant.Slug, endpoint)
	defer f.close()
	// Open it before the answer begins. Later a problem could only break the transfer.
	if err := f.open(); err != nil {
		s.log.ErrorContext(ctx, "file cannot be opened", "request_id", httpapi.RequestID(ctx), "file_id", id, "error", err)
		return errUnavailable
	}
	f.failed = func(err error) {
		if ctx.Err() == nil {
			s.log.ErrorContext(ctx, "download broken off", "request_id", httpapi.RequestID(ctx), "file_id", id, "error", err)
		}
	}
	h := w.Header()
	// The browser must save the file and never show it as a page of this website.
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; sandbox")
	h.Set("Cache-Control", "private, no-cache")
	h.Set("ETag", `"`+hex.EncodeToString(f.sha256)+`"`)
	if show != "" {
		h.Set("Content-Type", show)
		h.Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": name}))
		policy := "default-src 'none'; frame-ancestors 'self'"
		if show != "application/pdf" { // browsers do not show a PDF in a sandbox; their viewer has its own
			policy += "; sandbox"
		}
		h.Set("Content-Security-Policy", policy)
		// Always the whole file: its checksum is compared, and one look is one audit entry.
		r = r.Clone(ctx)
		r.Header.Del("Range")
		w = whole{w}
	}
	http.ServeContent(w, r, "", time.Time{}, f)
	return nil
}

// whole tells the browser that it cannot ask for parts.
type whole struct{ http.ResponseWriter }

func (w whole) WriteHeader(status int) {
	w.Header().Set("Accept-Ranges", "none")
	w.ResponseWriter.WriteHeader(status)
}

var errChanged = errors.New("the content does not have the registered checksum")

// content reads a stored file for http.ServeContent, which asks for parts of it. When a
// file is read completely, its end is held back until the checksum is known to be right.
// So a file that was changed in storage never arrives completely.
type content struct {
	ctx    context.Context
	client *opencloud.Client
	limit  *http.ResponseController
	failed func(error)

	id     string
	size   int64
	sha256 []byte

	position int64         // where the next Read starts
	source   io.ReadCloser // or nil
	at       int64         // position of source
	hash     hash.Hash     // of everything so far; nil if reading did not start at the beginning
}

func (c *content) open() (err error) {
	c.close()
	c.at, c.hash = c.position, nil
	if c.position == 0 {
		c.hash = sha256.New()
	}
	c.source, err = c.client.Open(c.ctx, c.id, c.position)
	return err
}

func (c *content) close() {
	if c.source != nil {
		_ = c.source.Close()
		c.source = nil
	}
}

func (c *content) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += c.position
	case io.SeekEnd:
		offset += c.size
	}
	if offset < 0 {
		return 0, errors.New("position before the beginning")
	}
	c.position = offset
	return offset, nil
}

func (c *content) Read(b []byte) (n int, err error) {
	n, err = c.read(b)
	if err != nil && !errors.Is(err, io.EOF) {
		c.failed(err)
	}
	return n, err
}

func (c *content) read(b []byte) (int, error) {
	if c.position >= c.size {
		return 0, io.EOF
	}
	_ = c.limit.SetWriteDeadline(time.Now().Add(silence))
	if c.source == nil || c.at != c.position {
		if err := c.open(); err != nil {
			return 0, err
		}
	}
	n, err := io.ReadFull(c.source, b[:min(int64(len(b)), c.size-c.position)])
	if err != nil {
		return 0, err
	}
	c.position += int64(n)
	c.at = c.position
	if c.hash != nil {
		c.hash.Write(b[:n])
		if c.position == c.size && !bytes.Equal(c.hash.Sum(nil), c.sha256) {
			return 0, errChanged
		}
	}
	return n, nil
}
