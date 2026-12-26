package search

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
)

const (
	batch        = 200             // entries at once
	portion      = 8 << 20         // bytes of text in one request, about
	lease        = 2 * time.Minute // more than writing them can take
	longestPause = time.Minute     // while the index is away
	checkLease   = 10 * time.Minute
	checkEvery   = time.Hour
	checkPage    = 2000
	settled      = time.Minute // the comparison ignores entries that are younger: they may not be visible yet
)

// Worker keeps the index up to date. It writes what has changed, and compares the whole index
// with the database from time to time, so that an index that was lost or damaged heals itself.
type Worker struct {
	db    *postgres.DB
	index *Index
	log   *slog.Logger
}

// NewWorker needs a database connection with the role dms_worker and an index that it can write.
func NewWorker(db *postgres.DB, index *Index, log *slog.Logger) *Worker {
	return &Worker{db, index, log}
}

// Check tells whether the index can be written.
func (w *Worker) Check(ctx context.Context) error { return w.index.write(ctx, []entry{}) }

// Remove takes documents out of the index at once.
func (w *Worker) Remove(ctx context.Context, documents ...uuid.UUID) error {
	return w.index.remove(ctx, documents)
}

// Run works until ctx ends.
func (w *Worker) Run(ctx context.Context, every time.Duration) {
	var both sync.WaitGroup
	both.Go(func() { w.repeat(ctx, every, w.Look) })
	both.Go(func() { w.repeat(ctx, 10*every, w.Compare) })
	both.Wait()
}

func (w *Worker) repeat(ctx context.Context, every time.Duration, work func(context.Context) error) {
	pause := every
	for ctx.Err() == nil {
		if err := work(ctx); err != nil && ctx.Err() == nil {
			pause = min(2*pause, max(every, longestPause))
			w.log.WarnContext(ctx, "search index waits", "error", err, "next_try_seconds", int(pause.Seconds()))
		} else {
			pause = every
		}
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
	}
}

// Look writes everything that is due.
func (w *Worker) Look(ctx context.Context) error {
	var last uuid.UUID
	for ctx.Err() == nil {
		tenant, ids, err := w.db.ClaimSearchEntries(ctx, last, batch, lease)
		if err != nil || len(ids) == 0 {
			return err
		}
		last = tenant
		began := time.Now()
		err = w.write(ctx, tenant, ids)
		measure.Job(ctx, "search", began, err)
		if err != nil {
			return err
		}
	}
	return nil
}

// write splits the entries, because each can have a long text.
func (w *Worker) write(ctx context.Context, tenant uuid.UUID, ids []uuid.UUID) error {
	var sizes []int
	if err := w.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT d.id, coalesce(octet_length(x.text), 0) FROM documents d
			JOIN document_versions v ON v.tenant_id = d.tenant_id AND v.document_id = d.id AND v.number = d.current_version
			LEFT JOIN file_texts x ON x.tenant_id = v.tenant_id AND x.file_id = v.file_id
			WHERE d.tenant_id = $1 AND d.id = ANY ($2)`, tenant, ids)
		if err != nil {
			return err
		}
		ids = ids[:0]
		var id uuid.UUID
		var size int
		_, err = pgx.ForEachRow(rows, []any{&id, &size}, func() error { ids, sizes = append(ids, id), append(sizes, size); return nil })
		return err
	}); err != nil {
		return err
	}
	for from, to := 0, 0; from < len(ids); from = to {
		for size := 0; to < len(ids) && (to == from || size+sizes[to] <= portion); to++ {
			size += sizes[to]
		}
		if err := w.writePortion(ctx, tenant, ids[from:to], ids[to:]); err != nil {
			return err
		}
	}
	return nil
}

func (w *Worker) writePortion(ctx context.Context, tenant uuid.UUID, ids, others []uuid.UUID) error {
	var entries []entry
	if err := w.db.InTenant(ctx, tenant, func(tx pgx.Tx) (err error) {
		entries, err = read(ctx, tx, tenant, ids)
		return err
	}); err != nil {
		return err
	}
	slices.SortFunc(entries, func(a, b entry) int { return a.ID.Compare(b.ID) })
	err := w.index.write(ctx, entries)
	if err == nil {
		return w.written(ctx, tenant, entries)
	}
	if down := w.Check(ctx); down != nil { // nobody's fault: this was no attempt
		end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return errors.Join(down, w.db.InTenant(end, tenant, func(tx pgx.Tx) error {
			_, err := tx.Exec(end, `UPDATE search_entries SET attempts = greatest(attempts - 1, 0), next_try_at = now() WHERE tenant_id = $1 AND document_id = ANY ($2) AND indexed < wanted`, tenant, slices.Concat(ids, others))
			return err
		}))
	}
	// One entry must not hold up the others.
	for _, e := range entries {
		err := w.index.write(ctx, []entry{e})
		var refused answerError
		switch {
		case err == nil:
			err = w.written(ctx, tenant, []entry{e})
		case errors.As(err, &refused):
			w.log.WarnContext(ctx, "document not indexed", "tenant_id", tenant, "document_id", e.ID, "error", err)
			err = w.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, `UPDATE search_entries SET next_try_at = now() + least(interval '1 minute' * 2 ^ least(attempts - 1, 10), interval '1 hour'), problem = $3
					WHERE tenant_id = $1 AND document_id = $2 AND indexed < wanted AND attempts > 0`, tenant, e.ID, err.Error())
				return err
			})
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// written notes which state the index has now. What has changed since then is due again.
func (w *Worker) written(ctx context.Context, tenant uuid.UUID, entries []entry) error {
	ids, stamps := make([]uuid.UUID, len(entries)), make([]int64, len(entries))
	for i, e := range entries {
		ids[i], stamps[i] = e.ID, e.Stamp
	}
	return w.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
		// In the same order as the changes, so that they cannot block each other.
		if _, err := tx.Exec(ctx, `SELECT FROM search_entries WHERE tenant_id = $1 AND document_id = ANY ($2) ORDER BY document_id FOR UPDATE`, tenant, ids); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE search_entries e SET indexed = x.stamp, indexed_at = now(), attempts = 0, next_try_at = now(), problem = ''
			FROM unnest($2::uuid[], $3::bigint[]) x (id, stamp) WHERE e.tenant_id = $1 AND e.document_id = x.id AND e.indexed < x.stamp`, tenant, ids, stamps)
		return err
	})
}

// Compare looks for differences between the index and the database, for every tenant that is
// due, and has them repaired.
func (w *Worker) Compare(ctx context.Context) error {
	for ctx.Err() == nil {
		tenant, err := w.db.ClaimSearchCheck(ctx, format, checkLease)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err == nil {
			err = w.compare(ctx, tenant)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (w *Worker) compare(ctx context.Context, tenant uuid.UUID) error {
	if err := w.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
		var was int
		if err := tx.QueryRow(ctx, `SELECT format FROM search_checks WHERE tenant_id = $1 FOR UPDATE`, tenant).Scan(&was); err != nil || was >= format {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE search_entries SET wanted = wanted + 1, attempts = 0, next_try_at = now() WHERE tenant_id = $1 AND indexed > 0`, tenant); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE search_checks SET format = $2 WHERE tenant_id = $1`, tenant, format)
		return err
	}); err != nil {
		return err
	}
	var after uuid.UUID
	repaired, removed := int64(0), 0
	for more := true; more; {
		var a answer
		if err := w.index.call(ctx, "/select", object{
			"query": "*:*", "fields": "id,stamp", "sort": "id asc", "limit": checkPage,
			"filter": []any{equals("tenant", tenant.String()), "{!lucene cache=false}id:{" + after.String() + " TO *]"},
		}, &a); err != nil {
			return err
		}
		found := a.Response.Docs
		ids, stamps := make([]uuid.UUID, len(found)), make([]int64, len(found))
		for i, f := range found {
			ids[i], stamps[i] = f.ID, f.Stamp
		}
		more = len(found) == checkPage
		var until *uuid.UUID // the last page also stands for everything behind it
		if more {
			until = &ids[len(ids)-1]
		}
		var strangers []uuid.UUID
		if err := w.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
			// A stamp from the future: the database was restored from a backup.
			tag, err := tx.Exec(ctx, `
				WITH there AS (SELECT * FROM unnest($2::uuid[], $3::bigint[]) x (id, stamp)), wrong AS (
					SELECT e.document_id, there.stamp FROM search_entries e LEFT JOIN there ON there.id = e.document_id
					WHERE e.tenant_id = $1 AND e.document_id > $4 AND ($5::uuid IS NULL OR e.document_id <= $5) AND (there.stamp > e.wanted
						OR e.indexed = e.wanted AND e.indexed_at <= now() - $6::interval AND (there.stamp IS NULL OR there.stamp < e.indexed))
					ORDER BY e.document_id FOR UPDATE OF e)
				UPDATE search_entries e SET wanted = greatest(e.wanted, wrong.stamp) + 1, attempts = 0, next_try_at = now()
				FROM wrong WHERE e.tenant_id = $1 AND e.document_id = wrong.document_id`, tenant, ids, stamps, after, until, settled)
			if err != nil {
				return err
			}
			repaired += tag.RowsAffected()
			rows, err := tx.Query(ctx, `SELECT id FROM unnest($2::uuid[]) id WHERE NOT EXISTS (SELECT FROM search_entries e WHERE e.tenant_id = $1 AND e.document_id = id)`, tenant, ids)
			if err != nil {
				return err
			}
			strangers, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
			return err
		}); err != nil {
			return err
		}
		if len(strangers) > 0 {
			if err := w.index.remove(ctx, strangers); err != nil {
				return err
			}
			removed += len(strangers)
		}
		if more {
			after = *until
		}
	}
	if cmp.Or(repaired, int64(removed)) != 0 {
		w.log.WarnContext(ctx, "search index did not match", "tenant_id", tenant, "written_again", repaired, "removed", removed)
	}
	return w.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE search_checks SET due_at = now() + $2::interval, checked_at = now() WHERE tenant_id = $1`, tenant, checkEvery)
		return err
	})
}
