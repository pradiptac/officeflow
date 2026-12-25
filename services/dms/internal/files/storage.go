package files

import (
	"context"
	"errors"
	"net/http"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
)

// Usage tells how much space a tenant has and what takes it. All sizes are in bytes.
type Usage struct {
	Quota       int64 `json:"quota"`
	MaxFileSize int64 `json:"max_file_size"`
	Files       int64 `json:"files"`
	Stored      int64 `json:"stored"`
	Uploading   int64 `json:"uploading"` // reserved for uploads that are not finished
	Locked      int64 `json:"locked"`    // infected files; they count, because they fill the staging area
}

func (u Usage) free() int64 { return u.Quota - u.Stored - u.Uploading - u.Locked }

// usage reads everything in one statement. So a file that is being registered right now
// counts once: either as an upload or as a file.
func usage(ctx context.Context, tx pgx.Tx, tenant uuid.UUID) (Usage, error) {
	rows, err := tx.Query(ctx, `
		SELECT p.quota, p.max_file_size, coalesce(s.files, 0), coalesce(s.bytes, 0),
			coalesce(h.uploading, 0)::bigint, coalesce(h.locked, 0)::bigint
		FROM file_platforms p LEFT JOIN storage_usage s ON s.tenant_id = p.tenant_id
		CROSS JOIN (SELECT sum(size) FILTER (WHERE state <> 'infected') AS uploading, sum(size) FILTER (WHERE state = 'infected') AS locked
			FROM uploads WHERE tenant_id = $1 AND (state IN ('waiting', 'checking') OR (state = 'infected' AND staging_key IS NOT NULL))) h
		WHERE p.tenant_id = $1`, tenant)
	if err != nil {
		return Usage{}, err
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Usage])
}

// Infected is a file that is locked in the staging area.
type Infected struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Malware   string    `json:"malware"`
	User      string    `json:"user"`
	FoundAt   time.Time `json:"found_at"`
	DeletedAt time.Time `json:"deleted_at"`
}

// Damaged is a stored file with a problem.
type Damaged struct {
	FileID  uuid.UUID `json:"file_id"`
	Name    string    `json:"name"`
	Problem string    `json:"problem"`
	User    string    `json:"user"`
	FoundAt time.Time `json:"found_at"`
}

const newest = 50 // entries in the lists of the storage page

func (s *Service) getStorage(w http.ResponseWriter, r *http.Request) error {
	me, ctx := sender(r), r.Context()
	type check struct {
		FinishedAt time.Time `json:"finished_at"`
		Complete   bool      `json:"complete"`
	}
	out := struct {
		Connected bool `json:"connected"`
		Usage
		Check         *check     `json:"check"`
		Infected      []Infected `json:"infected"`
		InfectedTotal int        `json:"infected_total"`
		Damaged       []Damaged  `json:"damaged"`
		DamagedTotal  int        `json:"damaged_total"`
	}{Connected: true, Infected: []Infected{}, Damaged: []Damaged{}}
	err := s.db.InTenant(ctx, me.tenant.ID, func(tx pgx.Tx) error {
		if ok, err := access.Can(ctx, tx, me.tenant.ID, me.user, access.ViewStorage, nil); err != nil || !ok {
			return orElse(err, errForbidden)
		}
		var err error
		if out.Usage, err = usage(ctx, tx, me.tenant.ID); errors.Is(err, pgx.ErrNoRows) {
			out.Connected = false
			return nil
		} else if err != nil {
			return err
		}
		out.MaxFileSize = min(out.MaxFileSize, s.maxSize)

		var last check
		err = tx.QueryRow(ctx, `SELECT finished_at, error = '' FROM storage_checks WHERE tenant_id = $1 ORDER BY finished_at DESC LIMIT 1`, me.tenant.ID).
			Scan(&last.FinishedAt, &last.Complete)
		if err == nil {
			out.Check = &last
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		rows, err := tx.Query(ctx, `
			SELECT u.id, u.name, u.reason, coalesce(nullif(p.display_name, ''), p.email), u.updated_at, u.updated_at + interval '`+quarantineTime+`'
			FROM uploads u JOIN users p ON p.tenant_id = u.tenant_id AND p.id = u.user_id
			WHERE u.tenant_id = $1 AND u.state = 'infected' AND u.staging_key IS NOT NULL ORDER BY u.updated_at DESC, u.id LIMIT $2`, me.tenant.ID, newest)
		if err != nil {
			return err
		}
		if out.Infected, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Infected]); err != nil {
			return err
		}
		// A file can be found missing and changed, but it is one file.
		rows, err = tx.Query(ctx, `
			SELECT * FROM (
				SELECT DISTINCT ON (f.file_id) f.file_id, u.name, f.kind, coalesce(nullif(p.display_name, ''), p.email), f.found_at
				FROM storage_findings f JOIN uploads u ON u.tenant_id = f.tenant_id AND u.file_id = f.file_id
				JOIN users p ON p.tenant_id = u.tenant_id AND p.id = u.user_id
				WHERE f.tenant_id = $1 AND f.resolved_at IS NULL ORDER BY f.file_id, f.found_at DESC) d
			ORDER BY found_at DESC, file_id LIMIT $2`, me.tenant.ID, newest)
		if err != nil {
			return err
		}
		if out.Damaged, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Damaged]); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM uploads WHERE tenant_id = $1 AND state = 'infected' AND staging_key IS NOT NULL),
			(SELECT count(DISTINCT file_id) FROM storage_findings WHERE tenant_id = $1 AND resolved_at IS NULL)`, me.tenant.ID).Scan(&out.InfectedTotal, &out.DamagedTotal)
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, out)
	return nil
}
