package backup

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"

	"filippo.io/age"
	"golang.org/x/sync/errgroup"
)

// Restore reads sets with the key that is kept outside of the server.
type Restore struct {
	Store    Store
	Identity age.Identity
	Verify   ed25519.PublicKey // of Keys.Verify
}

// Secrets returns the secrets of a set as they were given to Run.
func (r *Restore) Secrets(ctx context.Context, s Set) (secrets []byte, err error) {
	err = open(ctx, r.Store, r.Identity, s.Secrets, func(in io.Reader) (err error) {
		secrets, err = io.ReadAll(in)
		return err
	})
	return secrets, err
}

// Database hands a database to load, as pg_dump has written it. It is read twice, so that load
// gets nothing if a part of it is damaged.
func (r *Restore) Database(ctx context.Context, s Set, name string, load func(io.Reader) error) error {
	p, ok := s.Databases[name]
	if !ok {
		return fmt.Errorf("the set has no database %s", name)
	}
	if err := open(ctx, r.Store, r.Identity, p, func(io.Reader) error { return nil }); err != nil {
		return err
	}
	return open(ctx, r.Store, r.Identity, p, load)
}

// Volume writes configuration and metadata of the OpenCloud of a tenant into directories that must be empty.
func (r *Restore) Volume(ctx context.Context, s Set, tenant, dir string) error {
	p, ok := s.Volumes[tenant]
	if !ok {
		return fmt.Errorf("the set has nothing of the tenant %s", tenant)
	}
	if ok, err := empty(dir); err != nil || !ok {
		return errors.Join(err, fmt.Errorf("there is something of the tenant %s already; a restore never overwrites", tenant))
	}
	return open(ctx, r.Store, r.Identity, p, func(in io.Reader) error { return unpack(in, dir) })
}

// Files copies the files of a bucket into another one. Those that are there already with the same size
// stay, so that a restore can go on after an interruption.
func (r *Restore) Files(ctx context.Context, s Set, bucket string, to Store) (restored int64, err error) {
	there := map[string]int64{}
	if err := to.Each(ctx, "", func(key string, size int64) error { there[key] = size; return nil }); err != nil {
		return 0, err
	}
	for _, f := range s.Files {
		if f.Bucket != bucket {
			continue
		}
		jobs, ctx := errgroup.WithContext(ctx)
		jobs.SetLimit(parallel)
		err := openList(ctx, r.Store, f.List, func(f file) error {
			restored++
			if size, ok := there[f.Key]; ok && size == f.Size {
				return nil
			}
			jobs.Go(func() error {
				return open(ctx, r.Store, r.Identity, f.Stored, func(in io.Reader) error { return to.Put(ctx, f.Key, in, f.Size) })
			})
			return ctx.Err()
		})
		if failed := jobs.Wait(); failed != nil {
			err = failed
		}
		return restored, err
	}
	return 0, fmt.Errorf("the set has no bucket %s", bucket)
}

// Report says what is wrong with the backups.
type Report struct {
	Sets    int
	Pieces  int      // that belong to a set
	Wrong   []string // names of pieces that are missing or damaged
	Checked int      // that were read completely
}

// Check looks whether everything that belongs to the sets is there with the right size. If all is true, it
// also reads everything and compares it with what it was. It needs no key that can decrypt.
func Check(ctx context.Context, store Store, key ed25519.PublicKey, all bool) (report Report, err error) {
	there := map[string]int64{}
	for _, prefix := range []string{"data/", "lists/", "files/"} {
		if err := store.Each(ctx, prefix, func(name string, size int64) error { there[name] = size; return nil }); err != nil {
			return report, err
		}
	}
	ids, err := Sets(ctx, store)
	if err != nil {
		return report, err
	}
	pieces := map[string]Piece{}
	for _, id := range ids {
		s, err := OpenSet(ctx, store, key, id)
		if err != nil {
			report.Wrong = append(report.Wrong, "sets/"+id+".json")
			continue
		}
		for _, p := range s.pieces() {
			pieces[p.Name] = p
		}
		for _, f := range s.Files {
			if _, ok := there[f.List.Name]; !ok {
				continue // noted below
			}
			if err := openList(ctx, store, f.List, func(f file) error { pieces[f.Stored.Name] = f.Stored; return nil }); err != nil {
				report.Wrong = append(report.Wrong, f.List.Name)
			}
		}
	}
	report.Sets, report.Pieces = len(ids), len(pieces)
	wrong := make(chan string, len(pieces))
	jobs, ctx := errgroup.WithContext(ctx)
	jobs.SetLimit(parallel)
	for _, p := range pieces {
		if size, ok := there[p.Name]; !ok || size != p.Size {
			wrong <- p.Name
			continue
		}
		if !all {
			continue
		}
		report.Checked++
		jobs.Go(func() error {
			if err := check(ctx, store, p, func(io.Reader) error { return nil }); err != nil {
				wrong <- p.Name
			}
			return ctx.Err()
		})
	}
	err = jobs.Wait()
	close(wrong)
	for name := range wrong {
		report.Wrong = append(report.Wrong, name)
	}
	return report, err
}
