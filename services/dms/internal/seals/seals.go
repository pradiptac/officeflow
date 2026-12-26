// Package seals makes it visible if somebody changes the audit logs afterwards (ADR-042).
// Every minute the new entries of all logs get a seal: a signature over them and over the seal
// before. Whoever changes, removes or adds an old entry would need the key, which only the
// provisioner and tenantctl have, and would have to change all later seals too. The program for
// backups keeps copies of the seals outside of the server.
package seals

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"log/slog"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
)

const (
	most       = 10_000          // entries of each log under one seal
	checkTime  = 5 * time.Second // of every minute
	roundEvery = 24 * time.Hour
)

// Seal is one row of audit_seals.
type Seal struct {
	Number    int64     `json:"number"`
	Chain     uuid.UUID `json:"chain"`
	SealedAt  time.Time `json:"sealed_at"`
	Entries   int64     `json:"entries"`
	Content   []byte    `json:"content"`
	Signature []byte    `json:"signature"`
}

const columns = `number, chain, sealed_at, entries, content, signature`

// text is what is signed. The signature before stands for everything before.
func (s Seal) text(before []byte) []byte {
	return fmt.Appendf(nil, "dms log seal v1\n%d\n%s\n%d\n%d\n%x\n%x\n", s.Number, s.Chain, s.SealedAt.UnixMicro(), s.Entries, s.Content, before)
}

// DB is a pool or a connection of the owner of the schema.
type DB interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Keeper seals and checks.
type Keeper struct {
	DB  DB
	Key ed25519.PrivateKey
	Old []OldKey // from before DMS_AUDIT_SECRET was changed
	Log *slog.Logger
	// most and checkTime, smaller in tests
	entries int
	time    time.Duration
}

// Run works until ctx ends. Several programs can do this at the same time.
func (k *Keeper) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if err := k.Seal(ctx); err != nil && ctx.Err() == nil {
			k.Log.ErrorContext(ctx, "sealing the logs", "error", err)
		}
		if err := k.checkSome(ctx); err != nil && ctx.Err() == nil {
			k.Log.ErrorContext(ctx, "checking the logs", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Seal puts everything that is new under seals.
func (k *Keeper) Seal(ctx context.Context) error {
	for more := true; more; {
		if err := pgx.BeginFunc(ctx, k.DB, func(tx pgx.Tx) (err error) {
			more, err = k.next(ctx, tx)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

func (k *Keeper) next(ctx context.Context, tx pgx.Tx) (more bool, err error) {
	s, atOnce := Seal{}, most
	if k.entries > 0 {
		atOnce = k.entries
	}
	// The others wait here.
	if err := tx.QueryRow(ctx, `SELECT chain, last_seal + 1, clock_timestamp() FROM audit_state FOR UPDATE`).Scan(&s.Chain, &s.Number, &s.SealedAt); err != nil {
		return false, err
	}
	for _, table := range []string{"audit_logs", "platform_logs"} {
		tag, err := tx.Exec(ctx, `UPDATE `+table+` SET seal = $1 WHERE id IN (SELECT id FROM `+table+` WHERE seal IS NULL ORDER BY id LIMIT $2)`, s.Number, atOnce)
		if err != nil {
			return false, err
		}
		more = more || tag.RowsAffected() == int64(atOnce)
	}
	if s.Content, s.Entries, err = content(ctx, tx, s.Number); err != nil {
		return false, err
	}
	if s.Entries > 0 {
		before, err := signature(ctx, tx, s.Number-1)
		if err != nil {
			return false, err
		}
		s.Signature = ed25519.Sign(k.Key, s.text(before))
		if _, err := tx.Exec(ctx, `INSERT INTO audit_seals (`+columns+`) VALUES ($1, $2, $3, $4, $5, $6)`, s.Number, s.Chain, s.SealedAt, s.Entries, s.Content, s.Signature); err != nil {
			return false, err
		}
		if _, err := tx.Exec(ctx, `UPDATE audit_state SET last_seal = $1`, s.Number); err != nil {
			return false, err
		}
	}
	if !more {
		_, err = tx.Exec(ctx, `UPDATE audit_state SET sealed_at = $1`, s.SealedAt)
	}
	return more, err
}

// List returns seals of a chain, starting with the number from. The program for backups uses it.
func List(ctx context.Context, db *pgx.Conn, chain uuid.UUID, from int64, most int) ([]Seal, error) {
	rows, err := db.Query(ctx, `SELECT `+columns+` FROM audit_seals WHERE number >= $1 AND chain = $2 ORDER BY number LIMIT $3`, from, chain, most)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Seal])
}

// signature of a seal; nothing if there is none, such as before the first one.
func signature(ctx context.Context, tx pgx.Tx, number int64) (signature []byte, err error) {
	err = tx.QueryRow(ctx, `SELECT signature FROM audit_seals WHERE number = $1`, number).Scan(&signature)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return signature, err
}

// content hashes the entries under a seal. The order and form must never change; new columns
// need a new version of Seal.text. audit_logs.document_id is made of other columns.
func content(ctx context.Context, tx pgx.Tx, number int64) (sum []byte, entries int64, err error) {
	rows, err := tx.Query(ctx, `
		SELECT id, 'tenant' AS log, tenant_id::text, occurred_at, actor_kind, coalesce(actor_user_id::text, ''), action, resource_type, resource_id, outcome, request_id, details::text
		FROM audit_logs WHERE seal = $1
		UNION ALL
		SELECT id, 'platform', coalesce(tenant_id::text, ''), occurred_at, actor_kind, coalesce(operator_id::text, ''), action, '', '', outcome, request_id, details::text
		FROM platform_logs WHERE seal = $1
		ORDER BY 1, 2`, number)
	if err != nil {
		return nil, 0, err
	}
	h := sha256.New()
	var id uuid.UUID
	var at time.Time
	var t [10]string
	_, err = pgx.ForEachRow(rows, []any{&id, &t[0], &t[1], &at, &t[2], &t[3], &t[4], &t[5], &t[6], &t[7], &t[8], &t[9]}, func() error {
		entries++
		return line(h, id, at, t)
	})
	return h.Sum(nil), entries, err
}

// line writes an entry so that no two different ones can look the same.
func line(h hash.Hash, id uuid.UUID, at time.Time, texts [10]string) error {
	return json.NewEncoder(h).Encode([]any{id.String(), at.UnixMicro(), texts})
}

// NewChain begins a new chain. This is needed after a restore: the copies outside of the server
// have later seals, whose numbers are used again now.
func NewChain(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, `UPDATE audit_state SET chain = gen_random_uuid()`); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE audit_copies SET differs = false`)
	return err
}

// Accept notes that an operator knows about everything that was found, and begins a new
// chain if the copies do not fit any more. It returns how many findings there were.
func Accept(ctx context.Context, tx pgx.Tx) (int64, error) {
	tag, err := tx.Exec(ctx, `UPDATE audit_findings SET accepted_at = now() WHERE accepted_at IS NULL`)
	if err != nil {
		return 0, err
	}
	found := tag.RowsAffected()
	var differs bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM audit_copies WHERE differs)`).Scan(&differs); err != nil || !differs {
		return found, err
	}
	return found + 1, NewChain(ctx, tx)
}
