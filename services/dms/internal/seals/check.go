package seals

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// Finding is a seal that does not fit.
type Finding struct {
	Seal int64
	// Problem is "entries": entries were changed, removed or added; "signature": the seal itself was
	// changed, or the one before; "missing": there is no such seal; or "unknown": entries say
	// that they are under a seal that never was.
	Problem string
	FoundAt time.Time
}

// verify looks at one seal. An empty problem means that all is well. found is a hash of what is there.
func (k *Keeper) verify(ctx context.Context, tx pgx.Tx, number int64) (problem string, found []byte, entries int64, err error) {
	sum, entries, err := content(ctx, tx, number)
	if err != nil {
		return "", nil, 0, err
	}
	rows, err := tx.Query(ctx, `SELECT `+columns+` FROM audit_seals WHERE number = $1`, number)
	if err != nil {
		return "", nil, 0, err
	}
	s, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Seal])
	if errors.Is(err, pgx.ErrNoRows) {
		return "missing", sum, entries, nil
	}
	if err != nil {
		return "", nil, 0, err
	}
	before, err := signature(ctx, tx, number-1)
	if err != nil {
		return "", nil, 0, err
	}
	text := s.text(before)
	all := sha256.Sum256(slices.Concat(text, s.Signature, sum))
	switch {
	case !ed25519.Verify(k.public(number), text, s.Signature):
		problem = "signature"
	case s.Entries != entries || !slices.Equal(s.Content, sum):
		problem = "entries"
	}
	return problem, all[:], entries, nil
}

// OldKey is a key that made seals before. It counts only for those: whoever finds it later cannot make new ones.
type OldKey struct {
	Until int64 // the number of its last seal
	Key   ed25519.PublicKey
}

// public returns the key with which this seal must have been made. Old must be in the order of time.
func (k *Keeper) public(number int64) ed25519.PublicKey {
	for _, old := range k.Old {
		if number <= old.Until {
			return old.Key
		}
	}
	return k.Key.Public().(ed25519.PublicKey) //nolint:forcetypeassert,errcheck // always, for this kind of key
}

// Retire says what must be known about the present key when another one takes its place.
func (k *Keeper) Retire(ctx context.Context) (OldKey, error) {
	old := OldKey{Key: k.Key.Public().(ed25519.PublicKey)} //nolint:forcetypeassert,errcheck // as above
	return old, pgx.BeginFunc(ctx, k.DB, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT last_seal FROM audit_state`).Scan(&old.Until)
	})
}

func note(ctx context.Context, tx pgx.Tx, number int64, problem string, found []byte) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO audit_findings AS f (seal, problem, found) VALUES ($1, $2, $3)
		ON CONFLICT (seal) DO UPDATE SET problem = excluded.problem, found = excluded.found, found_at = now(), accepted_at = NULL WHERE f.found <> excluded.found`, number, problem, found)
	return err
}

// strays looks for entries under seals that never were.
func strays(ctx context.Context, tx pgx.Tx, last int64) error {
	var number *int64
	if err := tx.QueryRow(ctx, `SELECT min(seal) FROM (
		(SELECT seal FROM audit_logs WHERE seal < 1 ORDER BY seal LIMIT 1) UNION ALL (SELECT seal FROM audit_logs WHERE seal > $1 ORDER BY seal LIMIT 1) UNION ALL
		(SELECT seal FROM platform_logs WHERE seal < 1 ORDER BY seal LIMIT 1) UNION ALL (SELECT seal FROM platform_logs WHERE seal > $1 ORDER BY seal LIMIT 1) UNION ALL
		(SELECT number FROM audit_seals WHERE number > $1 ORDER BY number LIMIT 1)) s`, last).Scan(&number); err != nil || number == nil {
		return err
	}
	sum, _, err := content(ctx, tx, *number)
	if err != nil {
		return err
	}
	return note(ctx, tx, *number, "unknown", sum)
}

// checkSome goes on with the round for a few seconds. When it has reached the end, it looks at
// each new seal, until a new round begins a day after the last one began.
func (k *Keeper) checkSome(ctx context.Context) error {
	limit := checkTime
	if k.time > 0 {
		limit = k.time
	}
	begun := time.Now()
	return pgx.BeginFunc(ctx, k.DB, func(tx pgx.Tx) error {
		var alone bool
		if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended('seals', 0))`).Scan(&alone); err != nil || !alone {
			return err
		}
		var next, last int64
		var again bool
		if err := tx.QueryRow(ctx, `SELECT next_check, last_seal, check_begun < now() - $1::interval AND checked_at >= check_begun FROM audit_state`, roundEvery).Scan(&next, &last, &again); err != nil {
			return err
		}
		if last == 0 {
			return nil
		}
		if again || next <= 1 {
			next = 1
			if _, err := tx.Exec(ctx, `UPDATE audit_state SET check_begun = now(), next_check = 1`); err != nil {
				return err
			}
		}
		for ; next <= last && time.Since(begun) < limit; next++ {
			problem, found, _, err := k.verify(ctx, tx, next)
			if err == nil && problem != "" {
				k.Log.ErrorContext(ctx, "the log does not fit to its seal", "seal", next, "problem", problem)
				err = note(ctx, tx, next, problem, found)
			}
			if err != nil {
				return err
			}
		}
		if next <= last {
			_, err := tx.Exec(ctx, `UPDATE audit_state SET next_check = $1`, next)
			return err
		}
		if err := strays(ctx, tx, last); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE audit_state SET next_check = $1, checked_at = CASE WHEN checked_at >= check_begun THEN checked_at ELSE now() END`, next)
		return err
	})
}

// Report is the result of a complete check.
type Report struct {
	Seals, Entries, Waiting int64
	Chains                  []Seal // the first seal of each
	Findings                []Finding
}

// Check looks at everything now and writes down what it finds. Findings that an operator has accepted are not in the report.
func (k *Keeper) Check(ctx context.Context) (r Report, err error) {
	var last int64
	in := func(f func(pgx.Tx) error) error { return pgx.BeginFunc(ctx, k.DB, f) }
	if err := in(func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT last_seal, (SELECT count(*) FROM audit_logs WHERE seal IS NULL) + (SELECT count(*) FROM platform_logs WHERE seal IS NULL) FROM audit_state`).Scan(&last, &r.Waiting)
	}); err != nil {
		return r, err
	}
	for n := int64(1); n <= last; n++ {
		if err := in(func(tx pgx.Tx) error {
			problem, found, entries, err := k.verify(ctx, tx, n)
			r.Seals, r.Entries = r.Seals+1, r.Entries+entries
			if err != nil || problem == "" {
				return err
			}
			return note(ctx, tx, n, problem, found)
		}); err != nil {
			return r, err
		}
	}
	return r, in(func(tx pgx.Tx) error {
		// Meanwhile the provisioner may have gone on.
		if err := tx.QueryRow(ctx, `SELECT last_seal FROM audit_state FOR UPDATE`).Scan(&last); err != nil {
			return err
		}
		if err := strays(ctx, tx, last); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT seal, problem, found_at FROM audit_findings WHERE accepted_at IS NULL ORDER BY seal`)
		if err != nil {
			return err
		}
		if r.Findings, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Finding]); err != nil {
			return err
		}
		if rows, err = tx.Query(ctx, `SELECT `+columns+` FROM (SELECT DISTINCT ON (chain) * FROM audit_seals ORDER BY chain, number) s ORDER BY number`); err != nil {
			return err
		}
		r.Chains, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Seal])
		return err
	})
}
