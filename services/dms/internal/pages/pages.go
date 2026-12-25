// Package pages lets people look at a file without getting it (ADR-030). The worker turns every
// page into a picture (package render), and this package sends one page at a time, with the name
// of the person who looks at it drawn across it.
package pages

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/staging"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

// States of the pictures of a file. Nobody outside learns about removing: for them it is waiting.
const (
	Waiting  = "waiting"
	Ready    = "ready"
	Failed   = "failed"
	Removing = "removing"
)

// Why pages cannot be shown.
const (
	ProblemPassword = "HAS_PASSWORD"
	ProblemUnread   = "CANNOT_BE_READ"
	ProblemSize     = "TOO_LARGE"
	ProblemStopped  = "DRAWING_STOPPED" // every time while it drew this file
)

const (
	// Longest is the length of the longer side of a picture.
	Longest = 2000
	// again is when a file may be drawn once more that stopped the drawing before.
	again = "1 hour"
	// noted is for how long looking at more pages of a file is not a new entry in the audit log.
	noted = "1 hour"
)

// Drawable tells whether there can be pictures of this type of file.
func Drawable(mediaType string) bool {
	name, _, _ := strings.Cut(mediaType, ";")
	switch name {
	case "application/pdf", "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	return false
}

// Key says where the picture of a page is in the staging area.
func Key(tenant, file uuid.UUID, page int) string { return Folder(tenant, file) + strconv.Itoa(page) }

// Folder is the start of the keys of all pages of a file.
func Folder(tenant, file uuid.UUID) string {
	return staging.Pages + tenant.String() + "/" + file.String() + "/"
}

// Store holds the pictures.
type Store interface {
	Open(ctx context.Context, key string) (io.ReadCloser, error)
}

// Service answers for the packages that decide who may look.
type Service struct {
	db    *postgres.DB
	store Store
	log   *slog.Logger
	free  chan struct{} // drawing names needs a whole processor for a moment
}

// New returns the service.
func New(db *postgres.DB, store Store, log *slog.Logger) *Service {
	return &Service{db, store, log, make(chan struct{}, max(runtime.GOMAXPROCS(0)-1, 1))}
}

func problem(status int, code, message string) *httpapi.Problem {
	return &httpapi.Problem{Status: status, Code: code, Message: message}
}

var (
	errNoPages  = problem(http.StatusUnsupportedMediaType, "NO_PAGES", "This type of file cannot be shown as pages.")
	errNotYet   = problem(http.StatusConflict, "PAGE_NOT_READY", "This page is not ready yet. Try again in a moment.")
	errNotThere = problem(http.StatusServiceUnavailable, "FILE_UNAVAILABLE", "This page cannot be shown at the moment. Try again later.")
	errBusy     = problem(http.StatusServiceUnavailable, "BUSY", "Too many people are looking at pages at this moment. Try again.")
)

// Pages tells how far the pictures of a file are.
type Pages struct {
	State      string `json:"state"` // waiting, ready or failed
	Pages      *int   `json:"pages"` // in the file; null until that is known
	Ready      int    `json:"ready"` // these can be shown, from the first one on
	Incomplete bool   `json:"incomplete"`
	Problem    string `json:"problem"`
}

// Ask returns how far the pictures are, and has them drawn if they are not there.
func Ask(ctx context.Context, tx pgx.Tx, tenant, file uuid.UUID, mediaType string) (p Pages, err error) {
	if !Drawable(mediaType) {
		return p, errNoPages
	}
	if _, err := tx.Exec(ctx, `INSERT INTO file_pages (tenant_id, file_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, tenant, file); err != nil {
		return p, err
	}
	// Something that failed for a reason outside the file deserves another try, but not at once.
	if _, err := tx.Exec(ctx, `UPDATE file_pages SET state = 'waiting', problem = '', attempts = 0, requested_at = now(), next_try_at = now()
		WHERE tenant_id = $1 AND file_id = $2 AND state = 'failed' AND problem = $3 AND finished_at < now() - interval '`+again+`'`, tenant, file, ProblemStopped); err != nil {
		return p, err
	}
	if err := used(ctx, tx, tenant, file); err != nil {
		return p, err
	}
	err = tx.QueryRow(ctx, `SELECT state, pages, ready, incomplete, problem FROM file_pages WHERE tenant_id = $1 AND file_id = $2`, tenant, file).
		Scan(&p.State, &p.Pages, &p.Ready, &p.Incomplete, &p.Problem)
	if p.State == Removing {
		p = Pages{State: Waiting}
	}
	return p, err
}

// used keeps the pictures for some more days. It does not write for every single page.
func used(ctx context.Context, tx pgx.Tx, tenant, file uuid.UUID) error {
	_, err := tx.Exec(ctx, `UPDATE file_pages SET used_at = now() WHERE tenant_id = $1 AND file_id = $2 AND used_at < now() - interval '1 hour'`, tenant, file)
	return err
}

// Look must come before Send, in the transaction that checks whether the viewer may look. The
// viewer is a user or a visit. It tells whether this belongs into the audit log: somebody who
// reads a hundred pages is one entry in an hour.
func Look(ctx context.Context, tx pgx.Tx, tenant, viewer, file uuid.UUID, mediaType, page string) (number int, first bool, err error) {
	if !Drawable(mediaType) {
		return 0, false, errNoPages
	}
	number, err = strconv.Atoi(page)
	if err != nil || number < 1 {
		return 0, false, httpapi.ErrNotFound
	}
	var state string
	var ready int
	err = tx.QueryRow(ctx, `SELECT state, ready FROM file_pages WHERE tenant_id = $1 AND file_id = $2`, tenant, file).Scan(&state, &ready)
	switch {
	case errors.Is(err, pgx.ErrNoRows), err == nil && (state == Removing || state == Waiting && number > ready):
		return 0, false, errNotYet
	case err != nil:
		return 0, false, err
	case number > ready:
		return 0, false, httpapi.ErrNotFound
	}
	if err := used(ctx, tx, tenant, file); err != nil {
		return 0, false, err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO file_page_views AS v (tenant_id, viewer, file_id) VALUES ($1, $2, $3)
		ON CONFLICT (tenant_id, viewer, file_id) DO UPDATE SET noted_at = now() WHERE v.noted_at < now() - interval '`+noted+`'`, tenant, viewer, file)
	return number, tag.RowsAffected() > 0, err
}

// Send answers with the picture of a page. The caller has checked with Look that the viewer may
// see it; who tells who that is.
func (s *Service) Send(w http.ResponseWriter, r *http.Request, file uuid.UUID, page int, who string) error {
	tenant, ctx := tenancy.From(r.Context()), r.Context()
	content, err := s.store.Open(ctx, Key(tenant.ID, file, page))
	if errors.Is(err, staging.ErrNotFound) {
		// The staging area is not in the backups, so everything there can be missing after a disaster.
		s.log.WarnContext(ctx, "a picture of a page is gone", "request_id", httpapi.RequestID(ctx), "file_id", file, "page", page)
		if err := s.db.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error { return redraw(ctx, tx, tenant.ID, file) }); err != nil {
			return err
		}
		return errNotYet
	}
	if err != nil {
		s.log.ErrorContext(ctx, "a picture of a page cannot be opened", "request_id", httpapi.RequestID(ctx), "file_id", file, "error", err)
		return errNotThere
	}
	defer func() { _ = content.Close() }()
	picture, err := io.ReadAll(content)
	if err != nil {
		s.log.ErrorContext(ctx, "a picture of a page cannot be read", "request_id", httpapi.RequestID(ctx), "file_id", file, "error", err)
		return errNotThere
	}
	wait := time.NewTimer(10 * time.Second)
	defer wait.Stop()
	select {
	case s.free <- struct{}{}:
		defer func() { <-s.free }()
	case <-wait.C:
		return errBusy
	case <-ctx.Done():
		return ctx.Err()
	}
	marked, err := Mark(picture, who, time.Now())
	if err != nil {
		return fmt.Errorf("page %d of file %s: %w", page, file, err)
	}
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("Content-Length", strconv.Itoa(len(marked)))
	h.Set("Content-Disposition", "inline")
	h.Set("Cache-Control", "no-store") // the right to look can end, and the name in the picture is that of one person
	_, _ = io.Copy(w, bytes.NewReader(marked))
	return nil
}

// redraw has all pages drawn again, unless somebody is at it.
func redraw(ctx context.Context, tx pgx.Tx, tenant, file uuid.UUID) error {
	_, err := tx.Exec(ctx, `UPDATE file_pages SET state = 'waiting', ready = 0, problem = '', attempts = 0, requested_at = now(), next_try_at = now()
		WHERE tenant_id = $1 AND file_id = $2 AND state IN ('ready', 'failed')`, tenant, file)
	return err
}
