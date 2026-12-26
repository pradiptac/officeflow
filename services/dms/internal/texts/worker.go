package texts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/files"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
)

const mostAttempts = 3

// Times of the worker. Tests use shorter ones.
type Times struct {
	Lease   time.Duration // how long a crashed worker blocks a file
	Attempt time.Duration // for one file; the reader itself gives up earlier: deployments/reader/config.json
	Idle    time.Duration // between two looks for work
	Away    time.Duration // the longest pause while the reader is away
	Again   time.Duration // before the second attempt with a file; before the third it is ten times as long
}

// DefaultTimes are the ones for production.
var DefaultTimes = Times{Lease: 2 * time.Minute, Attempt: 25 * time.Minute, Idle: time.Second, Away: time.Minute, Again: time.Minute}

// Worker reads the files of all tenants.
type Worker struct {
	db        *postgres.DB
	platforms *files.Platforms
	reader    *Reader
	times     Times
	log       *slog.Logger
}

// NewWorker needs a database connection with the role dms_worker.
func NewWorker(db *postgres.DB, platforms *files.Platforms, reader *Reader, times Times, log *slog.Logger) *Worker {
	return &Worker{db, platforms, reader, times, log}
}

// Run reads up to parallel files at a time until ctx ends. Unfinished ones are given back.
func (w *Worker) Run(ctx context.Context, parallel int) {
	var all sync.WaitGroup
	for range parallel {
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
					w.log.WarnContext(ctx, "reading files waits", "error", err, "next_try_seconds", int(wait.Seconds()))
				case tenant == uuid.UUID{}:
					wait = w.times.Idle
				default:
					wait, last = w.times.Idle, tenant
					continue
				}
				select {
				case <-ctx.Done():
				case <-time.After(wait):
				}
			}
		})
	}
	all.Wait()
}

type job struct {
	tenant, file, lease uuid.UUID
	attempt             int
	slug, endpoint      string
	external            string
	size                int64
	sha256              []byte
	mediaType           string
	languages           []string
}

var (
	errLeaseLost = errors.New("another worker has taken over")
	errLanguages = errors.New("the tenant has chosen other languages meanwhile")
)

// Next reads one file, if possible of another tenant than the last one, and returns its
// tenant, or none if there is nothing to do. An error means that no file can be read now.
func (w *Worker) Next(ctx context.Context, last uuid.UUID) (tenant uuid.UUID, err error) {
	j := job{lease: uuid.NewV4()}
	j.tenant, j.file, err = w.db.ClaimFileText(ctx, last, j.lease, w.times.Lease)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.UUID{}, nil
	}
	if err != nil {
		return uuid.UUID{}, err
	}
	log := w.log.With("tenant_id", j.tenant, "file_id", j.file)
	began := time.Now()
	work, cancel := context.WithTimeout(ctx, w.times.Attempt)
	kept := make(chan struct{})
	go func(j job) { defer close(kept); w.keepLease(work, cancel, j) }(j)
	text, state, err := w.read(work, &j)
	if err == nil {
		err = w.finish(work, j, text, state)
	}
	cancel()
	<-kept
	measure.Job(ctx, "text", began, err)
	var source sourceError
	switch {
	case err == nil:
		log.InfoContext(ctx, "file read", "state", state, "problem", text.Problem, "recognized", text.Recognized, "characters", len(text.Text), "seconds", int(time.Since(began).Seconds()))
		return j.tenant, nil
	case errors.Is(err, errLeaseLost):
		log.WarnContext(ctx, "file was taken over")
		return j.tenant, nil
	case errors.Is(err, errLanguages):
		return j.tenant, w.giveBack(ctx, j, 0)
	case ctx.Err() != nil: // the program ends; somebody else can continue at once
		return j.tenant, w.giveBack(ctx, j, 0)
	case errors.Is(err, ErrAway):
		return j.tenant, errors.Join(err, w.giveBack(ctx, j, 0))
	case errors.As(err, &source): // not the fault of the reader or the file
		log.WarnContext(ctx, "file cannot be fetched", "error", err)
		return j.tenant, w.giveBack(ctx, j, 10*w.times.Again)
	case j.attempt < mostAttempts:
		log.WarnContext(ctx, "file will be read again", "attempt", j.attempt, "error", err)
		wait := w.times.Again
		if j.attempt > 1 {
			wait *= 10
		}
		return j.tenant, ignoreLost(w.update(ctx, j, `lease = NULL, lease_until = NULL, next_try_at = now() + $4`, wait))
	}
	log.WarnContext(ctx, "file cannot be read", "attempt", j.attempt, "error", err)
	return j.tenant, w.giveUp(ctx, j)
}

func (w *Worker) giveUp(ctx context.Context, j job) error {
	return ignoreLost(w.update(ctx, j, `state = 'failed', problem = $4, finished_at = now(), lease = NULL, lease_until = NULL`, ProblemStopped))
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

func (w *Worker) keepLease(ctx context.Context, stop func(), j job) {
	until := time.Now().Add(w.times.Lease)
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(w.times.Lease / 4):
		}
		asked := time.Now()
		err := w.update(ctx, j, `lease_until = now() + $4`, w.times.Lease)
		if err == nil {
			until = asked.Add(w.times.Lease)
		} else if errors.Is(err, errLeaseLost) || time.Now().After(until) {
			stop()
			return
		}
	}
}

// update changes the row if this worker still holds it.
func (w *Worker) update(ctx context.Context, j job, set string, args ...any) error {
	return w.db.InTenant(ctx, j.tenant, func(tx pgx.Tx) error { return updateIn(ctx, tx, j, set, args...) })
}

func updateIn(ctx context.Context, tx pgx.Tx, j job, set string, args ...any) error {
	tag, err := tx.Exec(ctx, `UPDATE file_texts SET `+set+` WHERE tenant_id = $1 AND file_id = $2 AND lease = $3`, append([]any{j.tenant, j.file, j.lease}, args...)...)
	if err == nil && tag.RowsAffected() == 0 {
		return errLeaseLost
	}
	return err
}

func (w *Worker) read(ctx context.Context, j *job) (t Text, state string, err error) {
	if err := w.db.InTenant(ctx, j.tenant, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			SELECT x.attempts, t.slug, p.endpoint, f.external_id, f.size, f.sha256, f.media_type
			FROM file_texts x JOIN files f ON f.tenant_id = x.tenant_id AND f.id = x.file_id
			JOIN file_platforms p ON p.tenant_id = f.tenant_id AND p.id = f.platform_id JOIN tenants t ON t.id = f.tenant_id
			WHERE x.tenant_id = $1 AND x.file_id = $2`, j.tenant, j.file).
			Scan(&j.attempt, &j.slug, &j.endpoint, &j.external, &j.size, &j.sha256, &j.mediaType); err != nil {
			return err
		}
		j.languages, err = languages(ctx, tx, j.tenant)
		return err
	}); err != nil {
		return t, "", err
	}
	if !hasText(j.mediaType) || j.size == 0 || j.size > largestFile {
		return t, "nothing", nil
	}
	if j.attempt > mostAttempts { // even the worker did not survive this file
		return t, "", errors.New("too many attempts")
	}
	if err := w.reader.Check(ctx); err != nil {
		return t, "", errors.Join(ErrAway, err)
	}
	opened, err := w.platforms.Open(ctx, j.slug, j.endpoint, j.external)
	if err != nil {
		return t, "", sourceError{err}
	}
	defer func() { _ = opened.Close() }()
	content := &source{Reader: opened, hash: sha256.New(), size: j.size}
	t, err = w.reader.Read(ctx, content, j.size, j.languages)
	if failure := content.err; failure != nil {
		return t, "", sourceError{failure}
	}
	if err != nil {
		return t, "", err
	}
	if !bytes.Equal(content.hash.Sum(nil), j.sha256) {
		return Text{}, "", sourceError{errors.New("the content is not the one that was stored")}
	}
	switch {
	case t.Problem != "":
		return t, "failed", nil
	case t.Text == "" && t.Incomplete:
		return t, "", errors.New("the time was not enough")
	case t.Text == "":
		return t, "nothing", nil
	}
	return t, "read", nil
}

func languages(ctx context.Context, tx pgx.Tx, tenant uuid.UUID) (out []string, err error) {
	return out, tx.QueryRow(ctx, `SELECT coalesce((SELECT text_languages FROM document_settings WHERE tenant_id = $1), '{eng}')`, tenant).Scan(&out)
}

// finish saves the text. A change of the languages either sees it, or is seen here.
func (w *Worker) finish(ctx context.Context, j job, t Text, state string) error {
	return w.db.InTenant(ctx, j.tenant, func(tx pgx.Tx) error {
		if t.Recognized {
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended('text_languages ' || $1::uuid, 0))`, j.tenant); err != nil {
				return err
			}
			if now, err := languages(ctx, tx, j.tenant); err != nil {
				return err
			} else if !slices.Equal(now, j.languages) {
				return errLanguages
			}
		}
		return updateIn(ctx, tx, j, `state = $4, text = $5, recognized = $6, incomplete = $7, problem = $8, finished_at = now(), attempts = 0, lease = NULL, lease_until = NULL`,
			state, t.Text, t.Recognized, t.Incomplete, t.Problem)
	})
}

// sourceError means that the file did not arrive as it was stored.
type sourceError struct{ error }

func (e sourceError) Unwrap() error { return e.error }

// source notes what comes from the storage, because the client of the reader hides its errors.
type source struct {
	io.Reader
	hash interface {
		io.Writer
		Sum([]byte) []byte
	}
	size, n int64
	err     error
}

func (s *source) Read(p []byte) (int, error) {
	n, err := s.Reader.Read(p)
	_, _ = s.hash.Write(p[:n])
	s.n += int64(n)
	if err != nil && (!errors.Is(err, io.EOF) || s.n < s.size) {
		s.err = fmt.Errorf("%d of %d bytes: %w", s.n, s.size, err)
	}
	return n, err
}

// hasText tells whether we look for text in this kind of file.
func hasText(mediaType string) bool {
	name, _, err := mime.ParseMediaType(mediaType)
	if err != nil {
		return false
	}
	switch name {
	case "application/pdf", "message/rfc822", "application/msword", "application/rtf", "application/xml", "application/json", "application/epub+zip",
		"application/x-ole-storage", // old Office files and Outlook messages
		"application/zip",           // also Office files that are packed in an unusual way
		"application/vnd.ms-excel", "application/vnd.ms-powerpoint", "application/vnd.ms-outlook", "application/vnd.ms-publisher", "application/vnd.ms-visio.drawing.main+xml",
		"image/png", "image/jpeg", "image/tiff", "image/gif", "image/bmp", "image/jp2", "image/jpx", "image/svg+xml":
		return true
	}
	for _, start := range []string{"text/", "application/vnd.openxmlformats-officedocument.", "application/vnd.oasis.opendocument."} {
		if strings.HasPrefix(name, start) {
			return true
		}
	}
	return false
}
