package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"

	"filippo.io/age"
)

// The name of the list of what was destroyed lately. A set that is older still has it, so it
// must be destroyed again after a restore. The list is stored for itself and much more often than
// sets are made, because what is not on it comes back.
const destructions = "destructions.json"

// Note stores the list.
func (b *Backup) Note(ctx context.Context, list any) error {
	var out bytes.Buffer
	w, err := age.Encrypt(&out, b.Recipient)
	if err != nil {
		return err
	}
	if err := errors.Join(json.NewEncoder(w).Encode(list), w.Close()); err != nil {
		return err
	}
	return putSigned(ctx, b.Store, b.Signing, destructions, out.Bytes())
}

// Destructions reads the list that was stored last.
func (r *Restore) Destructions(ctx context.Context, list any) error {
	var stored []byte
	if err := openSigned(ctx, r.Store, r.Verify, destructions, &stored); err != nil {
		return err
	}
	in, err := age.Decrypt(bytes.NewReader(stored), r.Identity)
	if err != nil {
		return err
	}
	b, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, list)
}
