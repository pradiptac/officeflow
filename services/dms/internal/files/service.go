package files

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/identity"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

const (
	maxWaiting = 100              // uploads of one person without content
	silence    = 30 * time.Second // a transfer in which nothing moves for so long is ended
)

// Service handles uploads and downloads.
type Service struct {
	db        *postgres.DB
	staging   Staging
	platforms *Platforms
	maxSize   int64
	log       *slog.Logger
}

// New returns the service. maxSize is the largest file in bytes.
func New(db *postgres.DB, staging Staging, platforms *Platforms, maxSize int64, log *slog.Logger) *Service {
	return &Service{db, staging, platforms, maxSize, log}
}

// Routes returns the endpoints of this package. All need a session.
func (s *Service) Routes() []httpapi.Route {
	return []httpapi.Route{
		{Pattern: "POST /api/v1/uploads", Handler: s.startUpload},
		{Pattern: "GET /api/v1/uploads", Handler: s.listUploads},
		{Pattern: "GET /api/v1/uploads/{id}", Handler: s.getUpload},
		{Pattern: "PUT /api/v1/uploads/{id}/content", Handler: s.receive},
		{Pattern: "GET /api/v1/storage", Handler: s.getStorage},
	}
}

func problem(status int, code, message string) *httpapi.Problem {
	return &httpapi.Problem{Status: status, Code: code, Message: message}
}

func tooLarge(limit int64) error {
	return problem(http.StatusRequestEntityTooLarge, "FILE_TOO_LARGE", fmt.Sprintf("Files can have up to %d MB.", limit>>20))
}

var (
	errForbidden   = problem(http.StatusForbidden, "FORBIDDEN", "You do not have permission to do this.")
	errNoPlatform  = problem(http.StatusServiceUnavailable, "FILES_NOT_READY", "This organization cannot store files yet.")
	errTooMany     = problem(http.StatusTooManyRequests, "TOO_MANY_UPLOADS", "Finish the uploads you have started first.")
	errKeyReused   = problem(http.StatusConflict, "IDEMPOTENCY_KEY_REUSED", "This Idempotency-Key was used for another file.")
	errNoSpace     = problem(http.StatusConflict, "QUOTA_EXCEEDED", "Your organization does not have enough space for this file.")
	errExpired     = problem(http.StatusGone, "UPLOAD_EXPIRED", "This upload was not finished in time. Start a new one.")
	errSize        = problem(http.StatusBadRequest, "SIZE_MISMATCH", "The content does not have the size that was announced.")
	errNoLength    = problem(http.StatusLengthRequired, "LENGTH_REQUIRED", "Send the size of the content in Content-Length.")
	errInterrupted = problem(http.StatusBadRequest, "UPLOAD_INTERRUPTED", "The content did not arrive completely. Send it again.")
	errStaging     = problem(http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE", "The file cannot be accepted at the moment. Send it again later.")
)

// Upload is what a person sees of an upload.
type Upload struct {
	ID        uuid.UUID  `json:"id"`
	Name      string     `json:"name"`
	Size      int64      `json:"size"`
	State     string     `json:"state"`
	Reason    string     `json:"reason"` // empty unless it failed
	FileID    *uuid.UUID `json:"file_id"`
	CreatedAt time.Time  `json:"created_at"`
	// The document that it became, or whose new version it is.
	DocumentID *uuid.UUID `json:"document_id"`
}

// Pending tells whether it can still become a stored file.
func (u Upload) Pending() bool { return u.State == waiting || u.State == checking }

const uploadColumns = `id, name, size, state, reason, file_id, created_at,
	(SELECT document_id FROM document_versions v WHERE v.tenant_id = uploads.tenant_id AND v.file_id = uploads.file_id)`

// Lock returns an upload of a person and keeps it as it is until the transaction ends.
func Lock(ctx context.Context, tx pgx.Tx, tenant, user, id uuid.UUID) (Upload, error) {
	if _, err := tx.Exec(ctx, `SELECT FROM uploads WHERE tenant_id = $1 AND id = $2 FOR UPDATE`, tenant, id); err != nil {
		return Upload{}, err
	}
	return person{tenancy.Tenant{ID: tenant}, user}.find(ctx, tx, "id", id)
}

// person is who sends the request.
type person struct {
	tenant tenancy.Tenant
	user   uuid.UUID
}

func sender(r *http.Request) person {
	return person{tenancy.From(r.Context()), identity.From(r.Context()).UserID}
}

// find returns an upload of this person. Uploads of others are as unknown as any other ID.
func (p person) find(ctx context.Context, tx pgx.Tx, column string, value any) (Upload, error) {
	rows, err := tx.Query(ctx, `SELECT `+uploadColumns+` FROM uploads WHERE tenant_id = $1 AND user_id = $2 AND `+column+` = $3`, p.tenant.ID, p.user, value)
	if err != nil {
		return Upload{}, err
	}
	u, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Upload])
	if errors.Is(err, pgx.ErrNoRows) {
		return u, httpapi.ErrNotFound
	}
	return u, err
}

// mayUpload tells whether the person can use an uploaded file for anything: a new document,
// or a new version of one that they may edit.
func (p person) mayUpload(ctx context.Context, tx pgx.Tx) (ok bool, err error) {
	if ok, err = access.Somewhere(ctx, tx, p.tenant.ID, p.user, access.CreateDocuments); ok || err != nil {
		return ok, err
	}
	edit, err := access.Documents(ctx, tx, p.tenant.ID, p.user, access.EditDocuments)
	if err != nil {
		return false, err
	}
	args := []any{p.tenant.ID}
	err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM documents d WHERE d.tenant_id = $1 AND d.deleted_at IS NULL AND `+edit.Where(&args)+`)`, args...).Scan(&ok)
	return ok, err
}

func (s *Service) startUpload(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	key := r.Header.Get("Idempotency-Key")
	if key == "" || len(key) > 100 || strings.ContainsFunc(key, func(c rune) bool { return c <= ' ' || c > '~' }) {
		return httpapi.Invalid("Send an Idempotency-Key of 1 to 100 characters, a new one for every file.")
	}
	name, err := cleanName(in.Name)
	if err != nil {
		return err
	}
	if in.Size < 0 {
		return httpapi.Invalid("size must be the number of bytes.")
	}
	if in.Size > s.maxSize {
		return tooLarge(s.maxSize)
	}
	me, ctx, status := sender(r), r.Context(), http.StatusOK
	var u Upload
	err = s.db.InTenant(ctx, me.tenant.ID, func(tx pgx.Tx) error {
		if ok, err := me.mayUpload(ctx, tx); err != nil || !ok {
			return orElse(err, errForbidden)
		}
		// Uploads of one tenant start one after the other. Otherwise the limits below could be passed.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('uploads ' || $1::text, 0))`, me.tenant.ID.String()); err != nil {
			return err
		}
		var err error
		if u, err = me.find(ctx, tx, "idempotency_key", key); !errors.Is(err, httpapi.ErrNotFound) {
			if err == nil && (u.Name != name || u.Size != in.Size) {
				err = errKeyReused
			}
			return err
		}
		space, err := usage(ctx, tx, me.tenant.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoPlatform
		}
		if err != nil {
			return err
		}
		if in.Size > space.MaxFileSize {
			return tooLarge(space.MaxFileSize)
		}
		// From here on the upload counts, until it is stored, refused or ended.
		if in.Size > space.free() {
			return errNoSpace
		}
		var open int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM uploads WHERE tenant_id = $1 AND user_id = $2 AND state = 'waiting'`, me.tenant.ID, me.user).Scan(&open); err != nil {
			return err
		}
		if open >= maxWaiting {
			return errTooMany
		}
		id := uuid.NewV7()
		if _, err := tx.Exec(ctx, `INSERT INTO uploads (id, tenant_id, user_id, idempotency_key, name, size) VALUES ($1, $2, $3, $4, $5, $6)`,
			id, me.tenant.ID, me.user, key, name, in.Size); err != nil {
			return err
		}
		status = http.StatusCreated
		u, err = me.find(ctx, tx, "id", id)
		return err
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, status, u)
	return nil
}

// listUploads returns what became no file, or not yet, in the last days. So people learn
// about it who closed the browser meanwhile.
func (s *Service) listUploads(w http.ResponseWriter, r *http.Request) error {
	me, ctx := sender(r), r.Context()
	var uploads []Upload
	err := s.db.InTenant(ctx, me.tenant.ID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+uploadColumns+` FROM uploads WHERE tenant_id = $1 AND user_id = $2 AND state <> 'stored' AND created_at > now() - interval '7 days'
			ORDER BY id DESC LIMIT 100`, me.tenant.ID, me.user)
		if err != nil {
			return err
		}
		uploads, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Upload])
		return err
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"uploads": uploads})
	return nil
}

func (s *Service) load(ctx context.Context, r *http.Request) (u Upload, err error) {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return u, err
	}
	me := sender(r)
	err = s.db.InTenant(ctx, me.tenant.ID, func(tx pgx.Tx) error {
		u, err = me.find(ctx, tx, "id", id)
		return err
	})
	return u, err
}

func (s *Service) getUpload(w http.ResponseWriter, r *http.Request) error {
	u, err := s.load(r.Context(), r)
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, u)
	return nil
}

// receive takes the content. If the answer got lost, the browser may send it again: the
// first complete content counts, every later one is ignored.
func (s *Service) receive(w http.ResponseWriter, r *http.Request) error {
	u, err := s.load(r.Context(), r)
	if err != nil {
		return err
	}
	if u.State == expired {
		return errExpired
	}
	if u.State != waiting {
		httpapi.WriteJSON(w, http.StatusOK, u)
		return nil
	}
	if r.ContentLength < 0 {
		return errNoLength
	}
	if r.ContentLength != u.Size {
		return errSize
	}
	me, ctx, hash := sender(r), r.Context(), sha256.New()
	// Every transfer has its own place, so that two at the same time cannot mix.
	key := me.tenant.ID.String() + "/" + u.ID.String() + "/" + uuid.NewV4().String()
	body := &transfer{Reader: r.Body, limit: http.NewResponseController(w)}
	if err := s.staging.Put(ctx, key, io.TeeReader(body, hash), u.Size); err != nil {
		if body.err != nil {
			return errInterrupted
		}
		s.log.ErrorContext(ctx, "staging refused an upload", "request_id", httpapi.RequestID(ctx), "upload_id", u.ID, "error", err)
		return errStaging
	}
	body.extend()

	// Without an answer from the database nobody knows whether this content counts. Then it
	// stays, and the worker removes it later if it does not.
	won := false
	err = s.db.InTenant(ctx, me.tenant.ID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE uploads SET state = 'checking', sha256 = $4, staging_key = $5, received_at = now(), next_attempt_at = now(), updated_at = now()
			WHERE tenant_id = $1 AND user_id = $2 AND id = $3 AND state = 'waiting'`, me.tenant.ID, me.user, u.ID, hash.Sum(nil), key)
		if err != nil {
			return err
		}
		won = tag.RowsAffected() == 1
		u, err = me.find(ctx, tx, "id", u.ID)
		return err
	})
	if err != nil {
		return err
	}
	if !won {
		if err := s.staging.Remove(context.WithoutCancel(ctx), key); err != nil {
			s.log.WarnContext(ctx, "a second copy stays in staging for now", "upload_id", u.ID, "error", err)
		}
		if u.State == expired {
			return errExpired
		}
	}
	httpapi.WriteJSON(w, http.StatusAccepted, u)
	return nil
}

// transfer reads the body of a request that may take long. The normal time limits of the
// server are replaced: the transfer may go on as long as something arrives.
type transfer struct {
	io.Reader
	limit *http.ResponseController
	err   error
}

func (t *transfer) Read(b []byte) (int, error) {
	t.extend()
	n, err := t.Reader.Read(b)
	if err != nil && !errors.Is(err, io.EOF) {
		t.err = err
	}
	return n, err
}

func (t *transfer) extend() {
	end := time.Now().Add(silence)
	_ = t.limit.SetReadDeadline(end)
	_ = t.limit.SetWriteDeadline(end) // it covers the answer after the transfer
}

func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || len([]rune(name)) > 255 ||
		strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) || r == '/' || r == '\\' || r == unicode.ReplacementChar }) {
		return "", httpapi.Invalid("The file name must have 1 to 255 visible characters, without / and \\.")
	}
	return name, nil
}

func orElse(err, other error) error {
	if err != nil {
		return err
	}
	return other
}
