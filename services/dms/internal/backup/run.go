package backup

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"filippo.io/age"
	"golang.org/x/sync/errgroup"
)

const (
	parallel = 8              // files at the same time
	everySet = 48 * time.Hour // for so long every set is kept, then one of each day
)

// Backup makes sets.
type Backup struct {
	Store     Store
	Recipient age.Recipient
	Signing   ed25519.PrivateKey
	Days      int // nothing is in the store for longer, if a set is made every day
	Now       func() time.Time
}

// Content is what a set is made of.
type Content struct {
	Schema int64
	// Dump writes a database as pg_dump does.
	Dump    func(ctx context.Context, database string, w io.Writer) error
	Waiting Source   // uploads that are not stored yet
	Tenants []Source // the files of each tenant
	Secrets []byte
}

// Source is a bucket whose files are copied, and what belongs to it.
type Source struct {
	Bucket string
	Store  Store
	Skip   string // start of the keys of what can be made again
	Tenant string
	Dir    string // configuration and metadata of the OpenCloud of the tenant
}

// Result says what a run has done.
type Result struct {
	Set      Set
	NewFiles int64
	NewBytes int64 // in the store
}

func (b *Backup) verify() ed25519.PublicKey { return Public(b.Signing) }

// Run makes a set and removes what is too old. Only one may run at a time.
//
// The order matters (ADR-010): databases first, then the metadata of OpenCloud, then the files. So
// every file that the databases know is in the set, also if people go on working.
func (b *Backup) Run(ctx context.Context, c Content) (result Result, err error) {
	begun := b.Now().UTC()
	r := &run{Backup: b, set: Set{ID: begun.Format(idFormat), Schema: c.Schema, Databases: map[string]Piece{}, Volumes: map[string]Piece{}}}
	before, err := Sets(ctx, b.Store)
	if err != nil {
		return result, err
	}
	if slices.Contains(before, r.set.ID) || len(before) > 0 && before[len(before)-1] > r.set.ID {
		return result, errors.New("there is a set of the same time or a later one; is the clock of this server right?")
	}
	var last Set // its files are not copied again
	if len(before) > 0 {
		if last, err = OpenSet(ctx, b.Store, b.verify(), before[len(before)-1]); err != nil {
			return result, err
		}
	}
	// What is really there, in case somebody has removed something.
	r.there = map[string]int64{}
	if err := b.Store.Each(ctx, "files/", func(name string, size int64) error { r.there[name] = size; return nil }); err != nil {
		return result, err
	}

	// An upload leaves the staging area as soon as it is stored. Those that wait now are copied
	// before the database, new ones after it.
	waiting, err := r.files(ctx, c.Waiting, nil, nil) // always all: an upload can be sent again under the same name
	if err != nil {
		return result, err
	}
	data := "data/" + r.set.ID + "/"
	for _, name := range []string{"dms", "keycloak"} {
		if r.set.Databases[name], err = seal(ctx, b.Store, b.Recipient, data+"database-"+name, -1, func(w io.Writer) error { return c.Dump(ctx, name, w) }); err != nil {
			return result, err
		}
	}
	if r.set.Secrets, err = seal(ctx, b.Store, b.Recipient, data+"secrets", int64(len(c.Secrets)), func(w io.Writer) error { _, err := w.Write(c.Secrets); return err }); err != nil {
		return result, err
	}
	if waiting, err = r.files(ctx, c.Waiting, waiting, nil); err == nil {
		err = r.add(ctx, c.Waiting.Bucket, waiting)
	}
	if err != nil {
		return result, err
	}
	for _, t := range c.Tenants {
		if r.set.Volumes[t.Tenant], err = seal(ctx, b.Store, b.Recipient, data+"volume-"+t.Tenant, -1, func(w io.Writer) error { return pack(t.Dir, w) }); err != nil {
			return result, err
		}
		files, err := r.files(ctx, t, nil, r.known(ctx, last, t.Bucket))
		if err == nil {
			err = r.add(ctx, t.Bucket, files)
		}
		if err != nil {
			return result, err
		}
	}
	r.set.Ended = b.Now().UTC()
	if err := putSigned(ctx, b.Store, b.Signing, "sets/"+r.set.ID+".json", r.set); err != nil {
		return result, err
	}
	result = Result{r.set, r.newFiles.Load(), r.newBytes.Load()}
	if err := b.tidy(ctx, append(before, r.set.ID), r.there); err != nil {
		return result, fmt.Errorf("the set %s is complete, but old ones could not be removed: %w", r.set.ID, err)
	}
	return result, nil
}

type run struct {
	*Backup
	set                Set
	there              map[string]int64
	newFiles, newBytes atomic.Int64
}

// known returns the files of a bucket that an earlier set has, as far as they still exist.
func (r *run) known(ctx context.Context, last Set, bucket string) func() (map[string]file, error) {
	return func() (map[string]file, error) {
		known := map[string]file{}
		for _, f := range last.Files {
			if f.Bucket != bucket {
				continue
			}
			if err := openList(ctx, r.Store, f.List, func(f file) error {
				if size, ok := r.there[f.Stored.Name]; ok && size == f.Stored.Size {
					known[f.Key] = f
				}
				return nil
			}); err != nil && !errors.Is(err, ErrNotFound) { // without the list everything is copied again
				return nil, err
			}
		}
		return known, nil
	}
}

// files copies what is new in a bucket and returns everything that is there, and what was found
// earlier in this run.
func (r *run) files(ctx context.Context, from Source, earlier []file, before func() (map[string]file, error)) ([]file, error) {
	known := map[string]file{}
	if before != nil {
		var err error
		if known, err = before(); err != nil {
			return nil, err
		}
	}
	all, have := earlier, map[string]bool{}
	for _, f := range earlier {
		have[f.Key] = true
	}
	var lock sync.Mutex
	jobs, ctx := errgroup.WithContext(ctx)
	jobs.SetLimit(parallel)
	err := from.Store.Each(ctx, "", func(key string, size int64) error {
		if have[key] || from.Skip != "" && strings.HasPrefix(key, from.Skip) {
			return nil
		}
		if f, ok := known[key]; ok && f.Size == size {
			lock.Lock()
			defer lock.Unlock()
			all = append(all, f)
			return nil
		}
		jobs.Go(func() error {
			p, err := r.copy(ctx, from, key, size)
			if errors.Is(err, ErrNotFound) { // destroyed or stored since the list was read
				return nil
			}
			if err != nil {
				return fmt.Errorf("bucket %s: %w", from.Bucket, err)
			}
			r.newFiles.Add(1)
			r.newBytes.Add(p.Size)
			lock.Lock()
			defer lock.Unlock()
			all = append(all, file{key, size, p})
			r.there[p.Name] = p.Size
			return nil
		})
		return nil
	})
	// If a copy fails, the list ends with an error too, which says less.
	if failed := jobs.Wait(); failed != nil {
		err = failed
	}
	return all, err
}

func (r *run) copy(ctx context.Context, from Source, key string, size int64) (Piece, error) {
	content, err := from.Store.Open(ctx, key)
	if err != nil {
		return Piece{}, err
	}
	defer func() { _ = content.Close() }()
	return seal(ctx, r.Store, r.Recipient, "files/"+from.Bucket+"/"+uuid.NewV7().String(), size, func(w io.Writer) error {
		n, err := io.Copy(w, content)
		if err == nil && n != size {
			err = fmt.Errorf("a file has %d bytes instead of %d", n, size)
		}
		return err
	})
}

func (r *run) add(ctx context.Context, bucket string, files []file) error {
	list, err := putList(ctx, r.Store, files)
	if err != nil {
		return err
	}
	f := Files{Bucket: bucket, Count: int64(len(files)), List: list}
	for _, x := range files {
		f.Bytes += x.Size
	}
	r.set.Files = append(r.set.Files, f)
	return nil
}

// tooOld chooses the sets that are not needed any more. Of the last two days all stay, before
// that the first one of each day. The newest set always stays. ids are sorted.
func tooOld(ids []string, now time.Time, days int) (old []string) {
	day := ""
	for i, id := range ids {
		t, _ := time.Parse(idFormat, id) // Sets has checked it
		age, first := now.Sub(t), id[:8] != day
		day = id[:8]
		// One day less, because the next set can be a day away.
		if i < len(ids)-1 && (age >= time.Duration(days-1)*24*time.Hour || age > everySet && !first) {
			old = append(old, id)
		}
	}
	return old
}

// tidy removes old sets, and what no set needs any more. A set goes first, so that there is
// never one that is not complete. Files are looked at only if a set has reached the end of its time
// and on the first run of a day, because all lists must be read for that.
func (b *Backup) tidy(ctx context.Context, ids []string, files map[string]int64) error {
	now := b.Now().UTC()
	old := tooOld(ids, now, b.Days)
	for _, id := range old {
		if err := b.Store.Remove(ctx, "sets/"+id+".json"); err != nil {
			return err
		}
	}
	first := len(ids) < 2 || ids[len(ids)-1][:8] != ids[len(ids)-2][:8]
	if !first && !slices.ContainsFunc(old, func(id string) bool {
		t, _ := time.Parse(idFormat, id)
		return now.Sub(t) > everySet+24*time.Hour
	}) {
		return nil
	}
	needed := map[string]bool{}
	for _, id := range ids {
		if slices.Contains(old, id) {
			continue
		}
		s, err := OpenSet(ctx, b.Store, b.verify(), id)
		if err != nil {
			return err // rather keep too much than remove something that is needed
		}
		if err := s.each(ctx, b.Store, needed); err != nil {
			return err
		}
	}
	var unneeded []string
	note := func(name string, _ int64) error {
		if !needed[name] {
			unneeded = append(unneeded, name)
		}
		return nil
	}
	for name := range files {
		_ = note(name, 0)
	}
	for _, prefix := range []string{"data/", "lists/"} {
		if err := b.Store.Each(ctx, prefix, note); err != nil {
			return err
		}
	}
	jobs, ctx := errgroup.WithContext(ctx)
	jobs.SetLimit(parallel)
	for _, name := range unneeded {
		jobs.Go(func() error { return b.Store.Remove(ctx, name) })
	}
	return jobs.Wait()
}

// pieces are all but the files themselves.
func (s Set) pieces() (all []Piece) {
	all = append(all, s.Secrets)
	for _, p := range s.Databases {
		all = append(all, p)
	}
	for _, p := range s.Volumes {
		all = append(all, p)
	}
	for _, f := range s.Files {
		all = append(all, f.List)
	}
	return all
}

// each notes the names of everything that belongs to the set. Lists that were noted before are
// not read again.
func (s Set) each(ctx context.Context, store Store, names map[string]bool) error {
	for _, f := range s.Files {
		if names[f.List.Name] {
			continue
		}
		if err := openList(ctx, store, f.List, func(f file) error { names[f.Stored.Name] = true; return nil }); err != nil {
			return err
		}
	}
	for _, p := range s.pieces() {
		names[p.Name] = true
	}
	return nil
}
