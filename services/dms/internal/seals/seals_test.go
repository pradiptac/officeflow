package seals

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pradiptac/officeflow/services/dms/internal/audit"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/testdb"
	"github.com/pradiptac/officeflow/services/dms/internal/platformlog"
)

type logs struct {
	*testing.T
	db     testdb.DB
	k      *Keeper
	tenant uuid.UUID
	other  uuid.UUID
}

func key(t *testing.T, letter string) *secret.Keys {
	keys, err := secret.New(strings.Repeat(letter, 32))
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

func start(t *testing.T) *logs {
	d := testdb.Migrated(t)
	pool, err := pgxpool.New(t.Context(), d.URL("dms_owner"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return &logs{t, d, &Keeper{DB: pool, Key: key(t, "a").Seals(), Log: slog.New(slog.DiscardHandler)}, d.AddTenant(t, "acme"), d.AddTenant(t, "globex")}
}

func (l *logs) must(err error) {
	l.Helper()
	if err != nil {
		l.Fatal(err)
	}
}

// write adds one entry for each tenant and one for the platform alone.
func (l *logs) write() {
	l.Helper()
	db := l.db.App(l.T, 1)
	defer db.Close()
	for _, tenant := range []uuid.UUID{l.tenant, l.other} {
		l.must(db.InTenant(l.Context(), tenant, func(tx pgx.Tx) error {
			return audit.Write(l.Context(), tx, audit.Event{Tenant: tenant, Actor: audit.System, Action: "user.login", ResourceType: "identity", ResourceID: "x", Details: map[string]any{"b": "ü", "a": 1.50}})
		}))
	}
	l.must(pgx.BeginFunc(l.Context(), l.k.DB, func(tx pgx.Tx) error {
		return platformlog.Write(l.Context(), tx, platformlog.Event{Actor: platformlog.System, Action: "plan.created"})
	}))
}

func (l *logs) seal() {
	l.Helper()
	l.must(l.k.Seal(l.Context()))
}

// check returns the findings as text.
func (l *logs) check() string {
	l.Helper()
	r, err := l.k.Check(l.Context())
	l.must(err)
	all := make([]string, len(r.Findings))
	for i, f := range r.Findings {
		all[i] = fmt.Sprintf("%d %s", f.Seal, f.Problem)
	}
	return strings.Join(all, ", ")
}

func TestSealing(t *testing.T) {
	l := start(t)
	l.seal()
	if n := l.db.Count(t, `SELECT count(*) FROM audit_seals`); n != 0 {
		t.Errorf("%d seals for nothing", n)
	}
	for range 3 {
		l.write()
		l.seal()
	}
	if n := l.db.Count(t, `SELECT count(*) FROM audit_seals WHERE entries = 3`); n != 3 {
		t.Errorf("%d seals", n)
	}
	l.write()
	r, err := l.k.Check(t.Context())
	if err != nil || r.Seals != 3 || r.Entries != 9 || r.Waiting != 3 || len(r.Findings) != 0 || len(r.Chains) != 1 {
		t.Errorf("%+v, %v", r, err)
	}
	// Another time zone of the server or of the connection changes nothing.
	pool, err := pgxpool.New(t.Context(), l.db.URL("dms_owner")+"&timezone=Asia/Tokyo&datestyle=German")
	l.must(err)
	defer pool.Close()
	l.k.DB = pool
	if got := l.check(); got != "" {
		t.Error(got)
	}
}

func TestManyEntriesAndSeveralPrograms(t *testing.T) {
	l := start(t)
	l.k.entries = 2
	for range 5 {
		l.write()
	}
	var all sync.WaitGroup
	for range 4 {
		all.Go(func() {
			if err := l.k.Seal(context.Background()); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	if n := l.db.Count(t, `SELECT sum(entries) FROM audit_seals`); n != 15 || l.db.Count(t, `SELECT max(entries) FROM audit_seals`) > 4 {
		t.Errorf("%d entries under seals", n)
	}
	if got := l.check(); got != "" {
		t.Error(got)
	}
}

func TestEveryChangeIsNoticed(t *testing.T) {
	l := start(t)
	for range 4 {
		l.write()
		l.seal()
	}
	const second = `(SELECT id FROM audit_logs WHERE seal = 2 ORDER BY id LIMIT 1)`
	for change, want := range map[string]string{
		`UPDATE audit_logs SET occurred_at = occurred_at - interval '1 second' WHERE id = ` + second:         "2 entries",
		`UPDATE audit_logs SET details = '{}' WHERE id = ` + second:                                          "2 entries",
		`UPDATE audit_logs SET outcome = 'denied' WHERE id = ` + second:                                      "2 entries",
		`UPDATE audit_logs SET resource_type = 'identit', resource_id = 'yx' WHERE id = ` + second:           "2 entries",
		`UPDATE audit_logs SET tenant_id = (SELECT id FROM tenants ORDER BY slug DESC LIMIT 1) WHERE seal=2`: "2 entries",
		`DELETE FROM audit_logs WHERE id = ` + second:                                                        "2 entries",
		`DELETE FROM audit_logs WHERE seal = 2`:                                                              "2 entries",
		`UPDATE platform_logs SET action = 'plan.changed' WHERE seal = 3`:                                    "3 entries",
		`UPDATE audit_logs SET seal = 3 WHERE id = ` + second:                                                "2 entries, 3 entries",
		`UPDATE audit_logs SET seal = NULL WHERE id = ` + second:                                             "2 entries",
		`UPDATE audit_logs SET seal = 9 WHERE id = ` + second:                                                "2 entries, 9 unknown",
		`INSERT INTO audit_logs (id, tenant_id, actor_kind, action, resource_type, resource_id, outcome, request_id, seal) SELECT gen_random_uuid(), tenant_id, actor_kind, action, resource_type, resource_id, outcome, request_id, 2 FROM audit_logs WHERE id = ` + second: "2 entries",
		`DELETE FROM audit_seals WHERE number = 2`:                                                                 "2 missing, 3 signature",
		`DELETE FROM audit_seals WHERE number = 4`:                                                                 "4 missing",
		`UPDATE audit_seals SET sealed_at = sealed_at - interval '1 hour' WHERE number = 2`:                        "2 signature",
		`UPDATE audit_seals SET content = sha256('x') WHERE number = 2`:                                            "2 signature",
		`UPDATE audit_seals SET chain = gen_random_uuid() WHERE number = 1`:                                        "1 signature",
		`UPDATE audit_seals SET signature = (SELECT signature FROM audit_seals WHERE number = 3) WHERE number = 2`: "2 signature, 3 signature",
	} {
		// Each on a copy of the database, inside a transaction that is given up.
		tx, err := l.k.DB.Begin(t.Context())
		l.must(err)
		tag, err := tx.Exec(t.Context(), change)
		if err != nil || tag.RowsAffected() == 0 {
			t.Fatalf("%s: %v", change, err)
		}
		k := *l.k
		k.DB = tx
		r, err := k.Check(t.Context())
		l.must(err)
		var got []string
		for _, f := range r.Findings {
			got = append(got, fmt.Sprintf("%d %s", f.Seal, f.Problem))
		}
		if strings.Join(got, ", ") != want {
			t.Errorf("%s\ngot  %v\nwant %s", change, got, want)
		}
		l.must(tx.Rollback(t.Context()))
	}
	if got := l.check(); got != "" {
		t.Error("without a change:", got)
	}
	l.k.Key = key(t, "b").Seals()
	if got := l.check(); got != "1 signature, 2 signature, 3 signature, 4 signature" {
		t.Error("with another key:", got)
	}
}

func TestCheckingGoesOnByItself(t *testing.T) {
	l := start(t)
	some := func() {
		t.Helper()
		l.must(l.k.checkSome(t.Context()))
	}
	some() // nothing is there yet
	for range 3 {
		l.write()
		l.seal()
	}
	l.k.time = time.Nanosecond // no time at all
	some()
	if n := l.db.Count(t, `SELECT next_check FROM audit_state WHERE checked_at IS NULL`); n != 1 {
		t.Errorf("next: %d", n)
	}
	l.k.time = 0
	some()
	if n := l.db.Count(t, `SELECT next_check FROM audit_state WHERE checked_at IS NOT NULL`); n != 4 {
		t.Errorf("next: %d", n)
	}
	// A change of something old is found in the next round, one day later.
	l.db.Exec(t, `UPDATE audit_logs SET action = 'user.logout' WHERE seal = 1`)
	l.write()
	l.seal()
	some()
	if n := l.db.Count(t, `SELECT count(*) FROM audit_findings`); n != 0 || l.db.Count(t, `SELECT next_check FROM audit_state`) != 5 {
		t.Errorf("%d findings", n)
	}
	l.db.Exec(t, `UPDATE audit_state SET check_begun = check_begun - interval '25 hours', checked_at = checked_at - interval '25 hours'`)
	some()
	if n := l.db.Count(t, `SELECT count(*) FROM audit_findings WHERE seal = 1 AND problem = 'entries'`); n != 1 {
		t.Errorf("%d findings", n)
	}
	if n := l.db.Count(t, `SELECT count(*) FROM audit_state WHERE checked_at > now() - interval '1 minute' AND check_begun > now() - interval '1 minute'`); n != 1 {
		t.Error("the end of the round was not noted")
	}
}

func TestAccepting(t *testing.T) {
	l := start(t)
	l.write()
	l.seal()
	accept := func(want int64) {
		t.Helper()
		l.must(pgx.BeginFunc(t.Context(), l.k.DB, func(tx pgx.Tx) error {
			n, err := Accept(t.Context(), tx)
			if n != want {
				t.Errorf("%d findings, want %d", n, want)
			}
			return err
		}))
	}
	accept(0)
	l.db.Exec(t, `UPDATE audit_logs SET action = 'user.logout'`)
	if got := l.check(); got != "1 entries" {
		t.Error(got)
	}
	accept(1)
	if got := l.check(); got != "" {
		t.Error("it was accepted, but comes back:", got)
	}
	l.db.Exec(t, `UPDATE audit_logs SET action = 'user.invited'`)
	if got := l.check(); got != "1 entries" {
		t.Error("another change of the same entries:", got)
	}
	// The copies do not fit any more.
	l.db.Exec(t, `INSERT INTO audit_copies (copied_at, last_seal, differs) VALUES (now(), 1, true)`)
	accept(2)
	l.write()
	l.seal()
	r, err := l.k.Check(t.Context())
	l.must(err)
	if len(r.Chains) != 2 || r.Chains[1].Number != 2 || len(r.Findings) != 0 {
		t.Errorf("%+v", r)
	}
	if n := l.db.Count(t, `SELECT count(*) FROM audit_copies WHERE differs`); n != 0 {
		t.Error("the copies still differ")
	}
}

// Programs that write logs cannot choose a seal, and cannot change what is under one.
func TestOnlyTheOwnerCanSeal(t *testing.T) {
	l := start(t)
	l.write()
	for role, stmts := range map[string][]string{
		"dms_app":      {`INSERT INTO audit_logs (id, tenant_id, actor_kind, action, resource_type, resource_id, outcome, request_id, seal) VALUES (gen_random_uuid(), current_tenant_id(), 'system', 'user.login', '', '', 'success', '', 1)`, `UPDATE audit_logs SET seal = 1`, `SELECT * FROM audit_seals`, `SELECT * FROM audit_state`},
		"dms_worker":   {`INSERT INTO audit_logs (id, tenant_id, actor_kind, action, resource_type, resource_id, outcome, request_id, seal) VALUES (gen_random_uuid(), current_tenant_id(), 'system', 'user.login', '', '', 'success', '', 1)`, `SELECT * FROM audit_seals`},
		"dms_platform": {`INSERT INTO platform_logs (id, actor_kind, action, outcome, request_id, seal) VALUES (gen_random_uuid(), 'system', 'plan.created', 'success', '', 1)`, `UPDATE platform_logs SET seal = 1`, `UPDATE audit_state SET sealed_at = now()`, `DELETE FROM audit_findings`, `UPDATE audit_findings SET accepted_at = now()`, `UPDATE audit_copies SET differs = false`, `DELETE FROM audit_seals`},
	} {
		db := l.db.As(t, role, 1)
		for _, stmt := range stmts {
			err := db.InTenant(t.Context(), l.tenant, func(tx pgx.Tx) error { _, err := tx.Exec(t.Context(), stmt); return err })
			if err == nil || !strings.Contains(err.Error(), "permission denied") {
				t.Errorf("%s: %s: %v", role, stmt, err)
			}
		}
	}
}

func TestList(t *testing.T) {
	l := start(t)
	for range 3 {
		l.write()
		l.seal()
	}
	c, err := pgx.Connect(t.Context(), l.db.URL("dms_backup"))
	l.must(err)
	defer func() { _ = c.Close(t.Context()) }()
	var chain uuid.UUID
	l.must(c.QueryRow(t.Context(), `SELECT chain FROM audit_state`).Scan(&chain))
	got, err := List(t.Context(), c, chain, 2, 10)
	l.must(err)
	if !slices.EqualFunc(got, []int64{2, 3}, func(s Seal, n int64) bool { return s.Number == n && len(s.Signature) == 64 }) {
		t.Errorf("%+v", got)
	}
	if got, err := List(t.Context(), c, uuid.NewV4(), 1, 10); err != nil || len(got) != 0 {
		t.Error("another chain:", got, err)
	}
}

// After DMS_AUDIT_SECRET was changed, old seals are still right, but only the old ones.
func TestAnotherKey(t *testing.T) {
	l := start(t)
	round := func() { l.write(); l.seal() }
	round()
	round()
	old, err := l.k.Retire(t.Context())
	l.must(err)
	if old.Until != 2 {
		t.Fatalf("the last seal is %d", old.Until)
	}
	stolen := l.k.Key
	l.k.Key, l.k.Old = key(t, "b").Seals(), []OldKey{old}
	round()
	if got := l.check(); got != "" {
		t.Error("after a change of the key:", got)
	}
	second, err := l.k.Retire(t.Context())
	l.must(err)
	l.k.Key, l.k.Old = key(t, "c").Seals(), append(l.k.Old, second)
	round()
	if got := l.check(); got != "" {
		t.Error("after another change:", got)
	}
	// Somebody still has the first key and makes a new seal with it.
	now := l.k.Key
	l.k.Key = stolen
	round()
	l.k.Key = now
	if got := l.check(); got != "5 signature" {
		t.Errorf("a new seal with an old key: %q", got)
	}
	l.k.Old = nil
	if got := l.check(); got != "1 signature, 2 signature, 3 signature, 5 signature" {
		t.Errorf("without the old keys: %q", got)
	}
}
