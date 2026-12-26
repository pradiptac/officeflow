package backup

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/seals"
)

const sealsAtOnce = 10_000

// CopySeals stores the seals of the logs that are not in the store yet. If somebody has the key
// of the seals and makes all of them again, the copies tell. So first it compares the seals that
// were stored last: each stands for all before it. If they do not fit, nothing is stored. The
// copies have no names and no content, only times, numbers and hashes. They are never removed.
func (b *Backup) CopySeals(ctx context.Context, chain uuid.UUID, read func(ctx context.Context, from int64, most int) ([]seals.Seal, error)) (last int64, fits bool, err error) {
	prefix, newest := "audit/"+chain.String()+"/", ""
	if err := b.Store.Each(ctx, prefix, func(name string, _ int64) error { newest = max(newest, name); return nil }); err != nil {
		return 0, false, err
	}
	if newest != "" {
		var stored []seals.Seal
		if err := openSigned(ctx, b.Store, b.verify(), newest, &stored); err != nil {
			return 0, false, err
		}
		if last, err = strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(newest, prefix), ".json"), 10, 64); err != nil || len(stored) == 0 || stored[len(stored)-1].Number != last {
			return 0, false, fmt.Errorf("%s is damaged", newest)
		}
		there, err := read(ctx, stored[0].Number, len(stored))
		if err != nil {
			return last, false, err
		}
		if !slices.EqualFunc(stored, there, func(a, b seals.Seal) bool { return a.Number == b.Number && slices.Equal(a.Signature, b.Signature) }) {
			return last, false, nil
		}
	}
	for {
		next, err := read(ctx, last+1, sealsAtOnce)
		if err != nil || len(next) == 0 {
			return last, err == nil, err
		}
		n := next[len(next)-1].Number
		if err := putSigned(ctx, b.Store, b.Signing, fmt.Sprintf("%s%015d.json", prefix, n), next); err != nil {
			return last, false, err
		}
		last = n
	}
}
