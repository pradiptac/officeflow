package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"
	"uuid"

	"github.com/gabriel-vasile/mimetype"
	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/audit"
	"github.com/pradiptac/officeflow/services/dms/internal/clamav"
	"github.com/pradiptac/officeflow/services/dms/internal/opencloud"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
)

// Scanner looks for malware. Package clamav implements it.
type Scanner interface {
	Scan(ctx context.Context, content io.Reader) (clamav.Verdict, error)
}

// Times of the worker. Tests use shorter ones.
type Times struct {
	Lease     time.Duration // how long a crashed worker blocks an upload
	Attempt   time.Duration // limit for one try to check and store a file
	Readable  time.Duration // how long OpenCloud may take to make a stored file readable
	Idle      time.Duration // between two looks for work
	FirstWait time.Duration // before the second try; it doubles with each further one
	Leftover  time.Duration // age at which a file of a failed try is removed; must be more than Attempt
	ReadBack  time.Duration // for reading stored files again, per tenant and day
}

// DefaultTimes are the ones for production.
var DefaultTimes = Times{Lease: time.Minute, Attempt: 45 * time.Minute, Readable: 2 * time.Minute, Idle: time.Second, FirstWait: 5 * time.Second, Leftover: time.Hour, ReadBack: 10 * time.Minute}

const (
	longestWait = 10 * time.Minute
	giveUp      = 7 * 24 * time.Hour // after this time an upload that cannot be stored has failed
)

// Reasons for a failed upload.
const (
	reasonUnchecked   = "CANNOT_BE_CHECKED"
	reasonLocked      = "HAS_PASSWORD"
	reasonUnavailable = "STORAGE_UNAVAILABLE"
)

// Worker checks and stores uploads of all tenants.
type Worker struct {
	db        *postgres.DB
	staging   Staging
	scanner   Scanner
	platforms *Platforms
	stored    Stored
	times     Times
	log       *slog.Logger
}

// Stored is called in the transaction that registers the file of an upload. It makes a
// document of it. If it fails, nothing is registered and the worker tries again.
type Stored func(ctx context.Context, tx pgx.Tx, tenant, upload, file uuid.UUID) error

// NewWorker needs a database connection with the role dms_worker.
func NewWorker(db *postgres.DB, staging Staging, scanner Scanner, platforms *Platforms, stored Stored, times Times, log *slog.Logger) *Worker {
	return &Worker{db, staging, scanner, platforms, stored, times, log}
}

// Run works on up to parallel uploads at a time until ctx ends. Unfinished ones are
// given back.
func (w *Worker) Run(ctx context.Context, parallel int) {
	var wg sync.WaitGroup
	for range parallel {
		wg.Go(func() {
			for ctx.Err() == nil {
				found, err := w.Next(ctx, max(1, parallel/2))
				if err != nil && ctx.Err() == nil {
					w.log.ErrorContext(ctx, "no work can be fetched", "error", err)
				}
				if !found {
					pause(ctx, w.times.Idle)
				}
			}
		})
	}
	wg.Go(func() { w.cleanRegularly(ctx) })
	wg.Go(func() { w.checkRegularly(ctx) })
	wg.Wait()
}

func pause(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// job is one claimed upload.
type job struct {
	tenant, upload, lease uuid.UUID
	user                  uuid.UUID
	slug, endpoint, space string
	platform              uuid.UUID
	stagingKey            string
	size                  int64
	sha256                []byte
	attempts              int
}

var (
	errLeaseLost = errors.New("another worker has taken over")
	errDamaged   = errors.New("the content in the staging area does not have the checksum it had on arrival")
)

// Next claims one upload and works on it. It returns false if there is nothing to do.
func (w *Worker) Next(ctx context.Context, perTenant int) (found bool, err error) {
	j := job{lease: uuid.NewV4()}
	j.tenant, j.upload, err = w.db.ClaimUpload(ctx, j.lease, w.times.Lease, perTenant)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	log, began := w.log.With("tenant_id", j.tenant, "upload_id", j.upload), time.Now()
	work, cancel := context.WithTimeout(ctx, w.times.Attempt)
	defer cancel()
	done := w.keepLease(work, cancel, func(ctx context.Context) error { return w.update(ctx, j, `lease_until = now() + $4`, w.times.Lease) })
	err = w.work(work, &j)
	cancel()
	<-done
	measure.Job(ctx, "upload", began, err)
	switch {
	case err == nil:
		log.InfoContext(ctx, "upload finished")
	case errors.Is(err, errLeaseLost):
		log.WarnContext(ctx, "upload was taken over")
	case ctx.Err() != nil: // the program ends; somebody else can continue at once
		end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return true, w.update(end, j, `lease = NULL, lease_until = NULL`)
	default:
		log.WarnContext(ctx, "upload will be tried again", "attempts", j.attempts+1, "error", err)
		wait := min(w.times.FirstWait<<min(j.attempts, 20), longestWait)
		err := w.update(ctx, j, `lease = NULL, lease_until = NULL, attempts = attempts + 1, next_attempt_at = now() + $4,
			state = CASE WHEN received_at < now() - $5::interval THEN 'failed' ELSE state END,
			reason = CASE WHEN received_at < now() - $5::interval THEN $6 ELSE '' END`, wait, giveUp, reasonUnavailable)
		if errors.Is(err, errLeaseLost) {
			log.WarnContext(ctx, "upload was taken over")
			return true, nil
		}
		return true, err
	}
	return true, nil
}

// update changes the upload if this worker still holds it.
func (w *Worker) update(ctx context.Context, j job, set string, args ...any) error {
	return w.db.InTenant(ctx, j.tenant, func(tx pgx.Tx) error { return updateIn(ctx, tx, j, set, args...) })
}

func updateIn(ctx context.Context, tx pgx.Tx, j job, set string, args ...any) error {
	tag, err := tx.Exec(ctx, `UPDATE uploads SET updated_at = now(), `+set+` WHERE tenant_id = $1 AND id = $2 AND lease = $3 AND state = 'checking'`,
		append([]any{j.tenant, j.upload, j.lease}, args...)...)
	if err == nil && tag.RowsAffected() == 0 {
		return errLeaseLost
	}
	return err
}

// keepLease extends the claim while the work goes on, and stops the work if it is lost.
func (w *Worker) keepLease(ctx context.Context, stop func(), extend func(context.Context) error) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		until := time.Now().Add(w.times.Lease)
		for {
			pause(ctx, w.times.Lease/4)
			if ctx.Err() != nil {
				return
			}
			asked := time.Now()
			err := extend(ctx)
			if err == nil {
				until = asked.Add(w.times.Lease)
			} else if errors.Is(err, errLeaseLost) || time.Now().After(until) {
				stop()
				return
			}
		}
	}()
	return done
}

func (w *Worker) work(ctx context.Context, j *job) (err error) {
	// A file that crashes our code must not stop the work on all others again and again.
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("crashed: %v\n%s", p, debug.Stack())
		}
	}()
	err = w.db.InTenant(ctx, j.tenant, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT u.user_id, u.staging_key, u.size, u.sha256, u.attempts, t.slug, p.id, p.endpoint, p.space_id
			FROM uploads u JOIN tenants t ON t.id = u.tenant_id JOIN file_platforms p ON p.tenant_id = u.tenant_id
			WHERE u.tenant_id = $1 AND u.id = $2`, j.tenant, j.upload).
			Scan(&j.user, &j.stagingKey, &j.size, &j.sha256, &j.attempts, &j.slug, &j.platform, &j.endpoint, &j.space)
	})
	if err != nil {
		return err
	}
	verdict, mediaType, err := w.check(ctx, *j)
	switch {
	case err != nil:
		return err
	case verdict.Malware != "":
		return w.refuse(ctx, *j, infected, verdict.Malware, "upload.infected")
	case verdict.Unchecked != "":
		return w.refuse(ctx, *j, failed, reasonUnchecked, "upload.unchecked")
	case verdict.Locked:
		return w.refuse(ctx, *j, failed, reasonLocked, "upload.unchecked")
	}
	file, err := w.store(ctx, *j)
	if err != nil {
		return err
	}
	if err := w.register(ctx, *j, file, mediaType); err != nil {
		return err
	}
	w.clearStaging(ctx, j.tenant, j.upload, j.stagingKey)
	return nil
}

// check scans the content and, on the way, finds its type and compares the checksum.
func (w *Worker) check(ctx context.Context, j job) (clamav.Verdict, string, error) {
	content, err := w.staging.Open(ctx, j.stagingKey)
	if err != nil {
		return clamav.Verdict{}, "", err
	}
	defer func() { _ = content.Close() }()
	hash, start := sha256.New(), &beginning{}
	read := io.TeeReader(content, io.MultiWriter(hash, start))
	verdict, err := w.scanner.Scan(ctx, read)
	if err != nil || verdict != (clamav.Verdict{}) {
		return verdict, "", err
	}
	// Only a verdict about the complete content counts.
	if _, err := io.Copy(io.Discard, read); err != nil {
		return clamav.Verdict{}, "", err
	}
	if !bytes.Equal(hash.Sum(nil), j.sha256) {
		return clamav.Verdict{}, "", errDamaged
	}
	return verdict, mimetype.Detect(start.data).String(), nil
}

// beginning keeps the first bytes, which show the type of a file.
type beginning struct{ data []byte }

func (b *beginning) Write(p []byte) (int, error) {
	if missing := 3072 - len(b.data); missing > 0 {
		b.data = append(b.data, p[:min(len(p), missing)]...)
	}
	return len(p), nil
}

func (w *Worker) refuse(ctx context.Context, j job, state, reason, action string) error {
	err := w.db.InTenant(ctx, j.tenant, func(tx pgx.Tx) error {
		if err := updateIn(ctx, tx, j, `state = $4, reason = $5, lease = NULL, lease_until = NULL`, state, reason); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Event{Tenant: j.tenant, Actor: audit.System, Action: action, ResourceType: "upload", ResourceID: j.upload.String(),
			Details: map[string]any{"user_id": j.user, "reason": reason}})
	})
	if err == nil && state != infected {
		w.clearStaging(ctx, j.tenant, j.upload, j.stagingKey)
	}
	return err
}

// stored file in OpenCloud, read back and compared.
type storedFile struct {
	attempt uuid.UUID
	id      string
}

func (w *Worker) store(ctx context.Context, j job) (storedFile, error) {
	file, folder := storedFile{attempt: uuid.NewV4()}, time.Now().UTC().Format(time.DateOnly)
	err := w.db.InTenant(ctx, j.tenant, func(tx pgx.Tx) error {
		// If the worker dies after the next step, this row leads to the file it left behind.
		_, err := tx.Exec(ctx, `INSERT INTO storage_attempts (id, tenant_id, upload_id, folder) VALUES ($1, $2, $3, $4)`, file.attempt, j.tenant, j.upload, folder)
		return err
	})
	if err != nil {
		return file, err
	}
	content, err := w.staging.Open(ctx, j.stagingKey)
	if err != nil {
		return file, err
	}
	defer func() { _ = content.Close() }()
	client := w.platforms.client(j.slug, j.endpoint)
	if file.id, err = client.Put(ctx, j.space, folder, file.attempt.String(), content, j.size); err != nil {
		return file, err
	}
	// Until the checksum matches, the only good copy is the one in the staging area (ADR-007).
	end := time.Now().Add(w.times.Readable)
	for wait := 50 * time.Millisecond; ; wait = min(2*wait, 2*time.Second) {
		err = readBack(ctx, client, file.id, j)
		if err == nil || !errors.Is(err, opencloud.ErrNotReady) || time.Now().After(end) {
			return file, err
		}
		pause(ctx, wait)
	}
}

func readBack(ctx context.Context, client *opencloud.Client, id string, j job) error {
	content, err := client.Open(ctx, id, 0)
	if err != nil {
		return err
	}
	defer func() { _ = content.Close() }()
	hash := sha256.New()
	if n, err := io.Copy(hash, content); err != nil {
		return err
	} else if n != j.size || !bytes.Equal(hash.Sum(nil), j.sha256) {
		return fmt.Errorf("opencloud returned %d of %d bytes or a different content", n, j.size)
	}
	return nil
}

// register makes the file known, all at once.
func (w *Worker) register(ctx context.Context, j job, file storedFile, mediaType string) error {
	id := uuid.NewV7()
	return w.db.InTenant(ctx, j.tenant, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO files (id, tenant_id, platform_id, external_id, size, sha256, media_type) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			id, j.tenant, j.platform, file.id, j.size, j.sha256, mediaType); err != nil {
			return err
		}
		if err := updateIn(ctx, tx, j, `state = 'stored', file_id = $4, lease = NULL, lease_until = NULL`, id); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE storage_attempts SET outcome = 'used' WHERE tenant_id = $1 AND id = $2 AND outcome = 'open'`, j.tenant, file.attempt)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errors.New("this try took so long that its file was given up")
		}
		if err := w.stored(ctx, tx, j.tenant, j.upload, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Event{Tenant: j.tenant, Actor: audit.System, Action: "file.stored", ResourceType: "file", ResourceID: id.String(),
			Details: map[string]any{"user_id": j.user, "upload_id": j.upload}})
	})
}

// clearStaging removes the copy of a finished upload. If it fails, clean does it later.
func (w *Worker) clearStaging(ctx context.Context, tenant, upload uuid.UUID, key string) {
	err := w.staging.Remove(ctx, key)
	if err == nil {
		err = w.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE uploads SET staging_key = NULL WHERE tenant_id = $1 AND id = $2 AND state <> 'checking'`, tenant, upload)
			return err
		})
	}
	if err != nil {
		w.log.WarnContext(ctx, "a finished upload stays in staging for now", "tenant_id", tenant, "upload_id", upload, "error", err)
	}
}
