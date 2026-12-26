package backup

import (
	"context"
	"slices"
	"testing"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/seals"
)

func TestCopiesOfSeals(t *testing.T) {
	p, ctx, chain := start(t), t.Context(), uuid.NewV4()
	var all []seals.Seal // in the database
	add := func(n int, letter byte) {
		for range n {
			all = append(all, seals.Seal{Number: int64(len(all)) + 1, Chain: chain, Entries: 1, Signature: []byte{letter, byte(len(all))}}) //nolint:gosec // a few
		}
	}
	read := func(_ context.Context, from int64, most int) ([]seals.Seal, error) { //nolint:unparam // as the caller wants it
		from = min(from-1, int64(len(all)))
		return all[from:min(int(from)+most, len(all))], nil
	}
	want := func(what string, last int64, fits bool, files int) {
		t.Helper()
		n, ok, err := p.backup.CopySeals(ctx, chain, read)
		if err != nil || n != last || ok != fits || len(p.store.names("audit/")) != files {
			t.Errorf("%s: last %d, fits %v, files %v, %v", what, n, ok, p.store.names("audit/"), err)
		}
	}
	want("nothing yet", 0, true, 0)
	add(3, 'a')
	want("the first ones", 3, true, 1)
	want("nothing new", 3, true, 1)
	add(sealsAtOnce+5, 'a')
	want("many", sealsAtOnce+8, true, 3)

	good := slices.Clone(all)
	add(1, 'a')
	all[len(all)-3].Signature = []byte("other")
	want("a seal was made again", sealsAtOnce+8, false, 3)
	all = good[:sealsAtOnce]
	want("the last ones were removed", sealsAtOnce+8, false, 3)
	all = good
	want("as before", sealsAtOnce+8, true, 3)

	// Old sets are removed, these are not.
	p.run()
	want("after a backup", sealsAtOnce+8, true, 3)

	// Somebody has changed the copy.
	name := slices.Max(p.store.names("audit/"))
	p.store.files[name] = p.store.files[slices.Min(p.store.names("audit/"))]
	if _, ok, err := p.backup.CopySeals(ctx, chain, read); err == nil || ok {
		t.Error("a changed copy was accepted")
	}
	// After a restore the numbers begin elsewhere.
	chain, all = uuid.NewV4(), nil
	add(2, 'b')
	want("another chain", 2, true, 4)
}
