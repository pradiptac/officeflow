// Package render draws the pages of files as pictures, for people who may look at a document
// but not get the file (ADR-030). It runs in the worker.
package render

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/files"
	"github.com/pradiptac/officeflow/services/dms/internal/pages"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/staging"
)

const (
	mostAttempts = 3
	mostPages    = 1000      // of one file
	largestFile  = 100 << 20 // bytes; it is in memory while it is drawn
	quality      = 85        // of the pictures; they are compressed once more with the name
	unusedTime   = "7 days"  // until pictures are removed that nobody looks at
	viewsTime    = "1 day"   // longer than pages.Look needs them
	orphanTime   = time.Hour // for pictures that belong to no file
	perRound     = 20        // files of one tenant whose pictures are removed at once
)

// Store holds the pictures.
type Store interface {
	Put(ctx context.Context, key string, content io.Reader, size int64) error
	Remove(ctx context.Context, key string) error
	Each(ctx context.Context, prefix string, visit func(key string, stored time.Time) error) error
}

// Times of the worker. Tests use shorter ones.
type Times struct {
	Lease time.Duration // how long a crashed worker blocks a file; longer than Fetch and Page
	Fetch time.Duration // to get the file, and to open it
	Page  time.Duration // for one page
	Idle  time.Duration // between two looks for work
	Away  time.Duration // the longest pause while something is not reachable
	Again time.Duration // before the second attempt with a file; before the third it is ten times as long
}

// DefaultTimes are the ones for production.
var DefaultTimes = Times{Lease: 3 * time.Minute, Fetch: 2 * time.Minute, Page: 30 * time.Second, Idle: time.Second, Away: time.Minute, Again: 10 * time.Second}

// Worker draws the files of all tenants.
type Worker struct {
	db        *postgres.DB
	platforms *files.Platforms
	store     Store
	times     Times
	log       *slog.Logger
	engine    engine
}

// NewWorker needs a database connection with the role dms_worker. It draws up to parallel files
// at the same time.
func NewWorker(db *postgres.DB, platforms *files.Platforms, store Store, times Times, parallel int, log *slog.Logger) *Worker {
	return &Worker{db: db, platforms: platforms, store: store, times: times, log: log, engine: engine{atOnce: parallel}}
}

// Run works until ctx ends. Unfinished files are given back.
func (w *Worker) Run(ctx context.Context) {
	var all sync.WaitGroup
	defer w.engine.close()
	defer all.Wait()
	all.Go(func() { w.cleanRegularly(ctx) })
	for range w.engine.atOnce {
		all.Go(func() {
			var last uuid.UUID
			wait := w.times.Idle
			for ctx.Err() == nil {
				tenant, err := w.Next(ctx, last)
				switch {
				case ctx.Err() != nil:
					return
				case err != nil:
					wait = min(2*wait, max(w.times.Away, w.times.Idle))
					w.log.WarnContext(ctx, "drawing pages waits", "error", err, "next_try_seconds", int(wait.Seconds()))
				case tenant == uuid.UUID{}:
					wait = w.times.Idle
				default:
					wait, last = w.times.Idle, tenant
					continue
				}
				pause(ctx, wait)
			}
		})
	}
}

func pause(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

type job struct {
	tenant, file, lease uuid.UUID
	attempt, ready      int
	slug, endpoint      string
	external            string
	size                int64
	sha256              []byte
	mediaType           string
}

var errLeaseLost = errors.New("another worker has taken over")

// unusable is what is wrong with a file. Trying again does not help.
type unusable string

func (u unusable) Error() string { return "the file cannot be drawn: " + string(u) }

// awayError means that the pictures cannot be stored now; sourceError that the file did not
// arrive as it was stored.
type (
	awayError   struct{ error }
	sourceError struct{ error }
)

func (e awayError) Unwrap() error   { return e.error }
func (e sourceError) Unwrap() error { return e.error }

// Next draws one file, if possible of another tenant than the last one, and returns its tenant,
// or none if there is nothing to do. An error means that no file can be drawn now.
func (w *Worker) Next(ctx context.Context, last uuid.UUID) (tenant uuid.UUID, err error) {
	if _, err := w.engine.start(); err != nil { // not on the time of a file
		return uuid.UUID{}, err
	}
	j := job{lease: uuid.NewV4()}
	j.tenant, j.file, err = w.db.ClaimFilePages(ctx, last, j.lease, w.times.Lease)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.UUID{}, nil
	}
	if err != nil {
		return uuid.UUID{}, err
	}
	log, began := w.log.With("tenant_id", j.tenant, "file_id", j.file), time.Now()
	err = w.draw(ctx, &j)
	var problem unusable
	var away awayError
	var source sourceError
	if errors.As(err, &problem) { // found out without a mistake
		measure.Job(ctx, "pages", began, nil)
	} else {
		measure.Job(ctx, "pages", began, err)
	}
	switch {
	case err == nil:
		log.InfoContext(ctx, "pages drawn", "pages", j.ready, "milliseconds", time.Since(began).Milliseconds())
		return j.tenant, nil
	case errors.Is(err, errLeaseLost):
		log.WarnContext(ctx, "pages were taken over")
		return j.tenant, nil
	case ctx.Err() != nil: // the program ends; somebody else can continue at once
		return j.tenant, w.giveBack(ctx, j, 0)
	case errors.As(err, &problem):
		log.InfoContext(ctx, "file has no pages to draw", "problem", string(problem))
		return j.tenant, w.giveUp(ctx, j, string(problem))
	case errors.As(err, &away):
		return j.tenant, errors.Join(err, w.giveBack(ctx, j, w.times.Again))
	case errors.As(err, &source): // the other files need not wait for this one
		log.WarnContext(ctx, "file cannot be fetched", "error", err)
		return j.tenant, w.giveBack(ctx, j, 3*w.times.Again)
	case j.attempt < mostAttempts:
		log.WarnContext(ctx, "pages will be drawn again", "attempt", j.attempt, "ready", j.ready, "error", err)
		wait := w.times.Again
		if j.attempt > 1 {
			wait *= 10
		}
		return j.tenant, ignoreLost(w.update(ctx, j, `lease = NULL, lease_until = NULL, next_try_at = now() + $4`, wait))
	}
	log.WarnContext(ctx, "pages cannot be drawn", "attempt", j.attempt, "ready", j.ready, "error", err)
	return j.tenant, w.giveUp(ctx, j, pages.ProblemStopped)
}

func (w *Worker) giveUp(ctx context.Context, j job, problem string) error {
	return ignoreLost(w.update(ctx, j, `state = 'failed', problem = $4, finished_at = now(), lease = NULL, lease_until = NULL`, problem))
}

// giveBack does not count what was done as an attempt.
func (w *Worker) giveBack(ctx context.Context, j job, wait time.Duration) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return ignoreLost(w.update(ctx, j, `lease = NULL, lease_until = NULL, attempts = greatest(attempts - 1, 0), next_try_at = now() + $4`, wait))
}

func ignoreLost(err error) error {
	if errors.Is(err, errLeaseLost) {
		return nil
	}
	return err
}

// update changes the row if this worker still holds it.
func (w *Worker) update(ctx context.Context, j job, set string, args ...any) error {
	return w.db.InTenant(ctx, j.tenant, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE file_pages SET `+set+` WHERE tenant_id = $1 AND file_id = $2 AND lease = $3`, append([]any{j.tenant, j.file, j.lease}, args...)...)
		if err == nil && tag.RowsAffected() == 0 {
			return errLeaseLost
		}
		return err
	})
}

// document is an opened file.
type document interface {
	count() int
	draw(ctx context.Context, page int) (image.Image, error)
	close()
}

func (w *Worker) open(ctx context.Context, mediaType string, content []byte) (document, error) {
	if name, _, _ := strings.Cut(mediaType, ";"); name == "application/pdf" {
		return w.engine.open(ctx, content)
	}
	return openPicture(content)
}

// draw goes on where an earlier attempt ended. Each page can be seen as soon as it is ready.
func (w *Worker) draw(ctx context.Context, j *job) (err error) {
	defer func() {
		if p := recover(); p != nil { // a decoder that does not survive a file must not stop the worker
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	if err := w.db.InTenant(ctx, j.tenant, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT x.attempts, x.ready, t.slug, p.endpoint, f.external_id, f.size, f.sha256, f.media_type
			FROM file_pages x JOIN files f ON f.tenant_id = x.tenant_id AND f.id = x.file_id
			JOIN file_platforms p ON p.tenant_id = f.tenant_id AND p.id = f.platform_id JOIN tenants t ON t.id = f.tenant_id
			WHERE x.tenant_id = $1 AND x.file_id = $2`, j.tenant, j.file).
			Scan(&j.attempt, &j.ready, &j.slug, &j.endpoint, &j.external, &j.size, &j.sha256, &j.mediaType)
	}); err != nil {
		return err
	}
	switch {
	case j.attempt > mostAttempts: // even the worker did not survive this file
		return errors.New("too many attempts")
	case !pages.Drawable(j.mediaType) || j.size == 0:
		return unusable(pages.ProblemUnread)
	case j.size > largestFile:
		return unusable(pages.ProblemSize)
	}
	opening, cancel := context.WithTimeout(ctx, w.times.Fetch)
	defer cancel()
	content, err := w.fetch(opening, *j)
	if err != nil {
		return sourceError{err}
	}
	d, err := w.open(opening, j.mediaType, content)
	if err != nil {
		return err
	}
	defer d.close()
	count, last := d.count(), min(d.count(), mostPages)
	if err := w.update(ctx, *j, `pages = $4, incomplete = $5, lease_until = now() + $6`, count, last < count, w.times.Lease); err != nil {
		return err
	}
	for j.ready < last {
		if err := w.page(ctx, d, *j, j.ready+1); err != nil {
			return fmt.Errorf("page %d: %w", j.ready+1, err)
		}
		if err := w.update(ctx, *j, `ready = $4, lease_until = now() + $5`, j.ready+1, w.times.Lease); err != nil {
			return err
		}
		j.ready++
	}
	return w.update(ctx, *j, `state = 'ready', finished_at = now(), attempts = 0, lease = NULL, lease_until = NULL`)
}

func (w *Worker) fetch(ctx context.Context, j job) ([]byte, error) {
	from, err := w.platforms.Open(ctx, j.slug, j.endpoint, j.external)
	if err != nil {
		return nil, err
	}
	defer func() { _ = from.Close() }()
	content := make([]byte, j.size)
	if _, err := io.ReadFull(from, content); err != nil {
		return nil, err
	}
	if sum := sha256.Sum256(content); !bytes.Equal(sum[:], j.sha256) {
		return nil, errors.New("the content is not the one that was stored")
	}
	return content, nil
}

func (w *Worker) page(ctx context.Context, d document, j job, number int) error {
	ctx, cancel := context.WithTimeout(ctx, w.times.Page)
	defer cancel()
	picture, err := d.draw(ctx, number)
	if err != nil {
		return err
	}
	if b := picture.Bounds(); b.Dx() > pages.Longest || b.Dy() > pages.Longest {
		return fmt.Errorf("the picture has %d by %d points", b.Dx(), b.Dy())
	}
	var file bytes.Buffer
	if err := jpeg.Encode(&file, picture, &jpeg.Options{Quality: quality}); err != nil {
		return err
	}
	if err := w.store.Put(ctx, pages.Key(j.tenant, j.file, number), &file, int64(file.Len())); err != nil {
		return awayError{err}
	}
	return nil
}

func (w *Worker) cleanRegularly(ctx context.Context) {
	var swept time.Time
	for ctx.Err() == nil {
		w.Clean(ctx)
		if time.Since(swept) > 6*time.Hour {
			if err := w.Sweep(ctx); err == nil {
				swept = time.Now()
			} else if ctx.Err() == nil {
				w.log.WarnContext(ctx, "pictures of pages were not swept", "error", err)
			}
		}
		pause(ctx, time.Minute)
	}
}

// Clean removes pictures that nobody has looked at for some days. It can be repeated, and run
// by several workers at once.
func (w *Worker) Clean(ctx context.Context) {
	tenants, err := w.db.TenantsWithFiles(ctx)
	if err != nil {
		w.log.WarnContext(ctx, "no pictures of pages were removed", "error", err)
		return
	}
	for _, tenant := range tenants {
		if err := w.clean(ctx, tenant); err != nil && ctx.Err() == nil {
			w.log.WarnContext(ctx, "pictures of pages were not removed completely", "tenant_id", tenant, "error", err)
		}
	}
}

func (w *Worker) clean(ctx context.Context, tenant uuid.UUID) error {
	var unused []uuid.UUID
	if err := w.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM file_page_views WHERE tenant_id = $1 AND noted_at < now() - interval '`+viewsTime+`'`, tenant); err != nil {
			return err
		}
		// From here on nobody gets these pictures, and no worker draws more of them.
		if _, err := tx.Exec(ctx, `UPDATE file_pages SET state = 'removing', lease = NULL, lease_until = NULL WHERE tenant_id = $1
			AND used_at < now() - interval '`+unusedTime+`' AND state <> 'removing' AND (lease IS NULL OR lease_until <= now())`, tenant); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT file_id FROM file_pages WHERE tenant_id = $1 AND state = 'removing' LIMIT $2`, tenant, perRound)
		if err != nil {
			return err
		}
		unused, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	}); err != nil {
		return err
	}
	for _, file := range unused {
		if err := w.store.Each(ctx, pages.Folder(tenant, file), func(key string, _ time.Time) error { return w.store.Remove(ctx, key) }); err != nil {
			return err
		}
		if err := w.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `DELETE FROM file_pages WHERE tenant_id = $1 AND file_id = $2 AND state = 'removing'`, tenant, file)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

// Sweep removes pictures that belong to no file. That happens when a worker loses its file to
// the cleaning at the moment in which it stores a page, or after a backup was restored.
func (w *Worker) Sweep(ctx context.Context) error {
	var before string
	var known bool
	return w.store.Each(ctx, staging.Pages, func(key string, stored time.Time) error {
		parts := strings.Split(strings.TrimPrefix(key, staging.Pages), "/")
		if time.Since(stored) < orphanTime || len(parts) != 3 {
			return nil
		}
		if folder := parts[0] + "/" + parts[1]; folder != before {
			tenant, err := uuid.Parse(parts[0])
			if err != nil {
				return nil //nolint:nilerr // not one of ours
			}
			file, err := uuid.Parse(parts[1])
			if err != nil {
				return nil //nolint:nilerr // not one of ours
			}
			if err := w.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
				return tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM file_pages WHERE tenant_id = $1 AND file_id = $2)`, tenant, file).Scan(&known)
			}); err != nil {
				return err
			}
			before = folder
		}
		if known {
			return nil
		}
		return w.store.Remove(ctx, key)
	})
}
