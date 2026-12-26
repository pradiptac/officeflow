package retention

import (
	"context"
	"errors"
	"net/http"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/text"
)

// Hold is a case with documents that nobody may destroy until it is released.
type Hold struct {
	ID            uuid.UUID  `json:"id"`
	Name          string     `json:"name"`
	Reason        string     `json:"reason"`
	CreatedBy     string     `json:"created_by"`
	CreatedAt     time.Time  `json:"created_at"`
	ReleasedAt    *time.Time `json:"released_at"`
	ReleasedBy    string     `json:"released_by"`
	ReleaseReason string     `json:"release_reason"`
	Documents     int        `json:"documents"` // also those that the user cannot see; at the end, if it was released
}

// Holds reads cases, the newest first. $1 is the tenant.
func Holds(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, filter string, args ...any) ([]Hold, error) {
	rows, err := tx.Query(ctx, `
		SELECT l.id, l.name, l.reason, coalesce(nullif(a.display_name, ''), a.email), l.created_at, l.released_at, coalesce(nullif(b.display_name, ''), b.email, ''), l.release_reason,
			(SELECT count(*) FROM legal_hold_documents h WHERE h.tenant_id = l.tenant_id AND h.hold_id = l.id AND h.removed_at IS NULL)
		FROM legal_holds l JOIN users a ON a.tenant_id = l.tenant_id AND a.id = l.created_by LEFT JOIN users b ON b.tenant_id = l.tenant_id AND b.id = l.released_by
		WHERE l.tenant_id = $1 AND `+filter, append([]any{tenant}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Hold])
}

func (c call) hold(id uuid.UUID) (h Hold, err error) {
	found, err := Holds(c, c.Tx, c.tenant, `l.id = $2`, id)
	if err == nil && len(found) == 0 {
		err = httpapi.ErrNotFound
	}
	if err != nil {
		return h, err
	}
	return found[0], nil
}

// listHolds returns the open cases, or with released=true the others.
func (s *Service) listHolds(w http.ResponseWriter, r *http.Request) error {
	limit, after, err := httpapi.Page(r)
	if err != nil {
		return err
	}
	var last *uuid.UUID
	if after != "" {
		id, err := uuid.Parse(after)
		if err != nil {
			return httpapi.Invalid("cursor is not valid.")
		}
		last = &id
	}
	released := `NULL`
	switch r.URL.Query().Get("released") {
	case "", "false":
	case "true":
		released = `NOT NULL`
	default:
		return httpapi.Invalid("released must be true or false.")
	}
	var found []Hold
	if err := s.with(access.ManageHolds, r, func(c call) (err error) {
		found, err = Holds(c, c.Tx, c.tenant, `l.released_at IS `+released+` AND ($2::uuid IS NULL OR l.id < $2) ORDER BY l.id DESC LIMIT $3`, last, limit+1)
		return err
	}); err != nil {
		return err
	}
	found, next := httpapi.Cut(found, limit, func(h Hold) string { return h.ID.String() })
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"holds": found, "next_cursor": next})
	return nil
}

func (s *Service) getHold(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var h Hold
	if err := s.with(access.ManageHolds, r, func(c call) error {
		h, err = c.hold(id)
		return err
	}); err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, h)
	return nil
}

func cleanReason(s string) (string, error) {
	s, ok := text.Lines(s, 2000)
	if !ok || s == "" {
		return "", httpapi.Invalid("The reason must have 1 to 2000 visible characters.")
	}
	return s, nil
}

func (s *Service) createHold(w http.ResponseWriter, r *http.Request) error {
	var in struct{ Name, Reason string }
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	var h Hold
	if err := s.with(access.ManageHolds, r, func(c call) error {
		name, err := cleanName(in.Name)
		if err != nil {
			return err
		}
		reason, err := cleanReason(in.Reason)
		if err != nil {
			return err
		}
		id := uuid.NewV7()
		if _, err := c.Exec(c, `INSERT INTO legal_holds (id, tenant_id, name, reason, created_by) VALUES ($1, $2, $3, $4, $5)`, id, c.tenant, name, reason, c.user); err != nil {
			return err
		}
		if err := c.audit("legal_hold.created", "legal_hold", id, map[string]any{"name": name}); err != nil {
			return err
		}
		h, err = c.hold(id)
		return err
	}); err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusCreated, h)
	return nil
}

// Open locks a case, so that nobody releases it before the transaction ends.
func Open(ctx context.Context, tx pgx.Tx, tenant, id uuid.UUID) error {
	var released bool
	err := tx.QueryRow(ctx, `SELECT released_at IS NOT NULL FROM legal_holds WHERE tenant_id = $1 AND id = $2 FOR SHARE`, tenant, id).Scan(&released)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.Invalid("This legal hold does not exist.")
	}
	if err == nil && released {
		err = errReleased
	}
	return err
}

// releaseHold ends a case for all its documents. It cannot be opened again.
func (s *Service) releaseHold(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct{ Reason string }
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	return noContent(w, s.with(access.ManageHolds, r, func(c call) error {
		reason, err := cleanReason(in.Reason)
		if err != nil {
			return err
		}
		if _, err := c.Exec(c, `SELECT FROM legal_holds WHERE tenant_id = $1 AND id = $2 FOR UPDATE`, c.tenant, id); err != nil {
			return err
		}
		h, err := c.hold(id)
		if err != nil {
			return err
		}
		if h.ReleasedAt != nil {
			return errReleased
		}
		if _, err := c.Exec(c, `UPDATE legal_holds SET released_at = now(), released_by = $3, release_reason = $4 WHERE tenant_id = $1 AND id = $2`, c.tenant, id, c.user, reason); err != nil {
			return err
		}
		return c.audit("legal_hold.released", "legal_hold", id, map[string]any{"name": h.Name, "documents": h.Documents})
	}))
}
