// Package backup keeps copies of the whole platform in another place (ADR-038): databases, the
// OpenCloud of every tenant, all files, and the secrets that belong to them.
//
// Every copy is a set. A set is complete in itself, but files that have not changed are stored
// only once. Everything is encrypted for a key that is not on this server, so whoever takes the
// server over cannot read old backups. A signature proves that a set was made here.
//
// Names in the store:
//
//	sets/ID.json              what belongs to a set; written last, so it exists only for complete ones
//	data/ID/...               databases, configuration and secrets of this set
//	lists/SHA256.gz           the files of one bucket; sets with the same files share it
//	files/BUCKET/ID           one file
//	destructions.json         what was destroyed lately, see Note
package backup

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"filippo.io/age"
)

// ErrNotFound means that there is nothing with this name.
var ErrNotFound = errors.New("backup: nothing there")

// Store is a place for files with names. Bucket implements it.
type Store interface {
	// Put stores the content completely or not at all. The size is -1 if it is not known.
	Put(ctx context.Context, name string, content io.Reader, size int64) error
	Open(ctx context.Context, name string) (io.ReadCloser, error)
	Each(ctx context.Context, prefix string, visit func(name string, size int64) error) error
	Remove(ctx context.Context, name string) error
}

// Piece is something in the store.
type Piece struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"` // as it is stored, so it can be checked without the key
	Size   int64  `json:"size"`   // as it is stored
}

// Files are the files of one bucket.
type Files struct {
	Bucket string `json:"bucket"`
	Count  int64  `json:"count"`
	Bytes  int64  `json:"bytes"`
	List   Piece  `json:"list"`
}

// Set says what belongs to one backup. It contains no secret and no name but the short names of tenants.
type Set struct {
	ID        string           `json:"id"` // when it began, such as 20261226T081500Z
	Ended     time.Time        `json:"ended"`
	Schema    int64            `json:"schema"` // version of the database
	Databases map[string]Piece `json:"databases"`
	Volumes   map[string]Piece `json:"volumes"` // configuration and metadata of each OpenCloud, by tenant
	Files     []Files          `json:"files"`
	Secrets   Piece            `json:"secrets"`
}

const idFormat = "20060102T150405Z"

// Begun says when the set was begun. Nothing that is younger is in its databases.
func (s Set) Begun() time.Time {
	t, _ := time.Parse(idFormat, s.ID) // checked when it was read
	return t
}

// file is one line of a list.
type file struct {
	Key string `json:"key"` // in its own bucket
	// Size of the file itself. Files are never changed, so key and size are enough to know it again.
	Size   int64 `json:"size"`
	Stored Piece `json:"stored"`
}

// signed is what is stored for everything that decides what a restore does.
type signed struct {
	Content   json.RawMessage `json:"content"`
	Signature []byte          `json:"signature"`
}

// The name is part of what is signed, so that nothing can be put in the place of something else.
func toSign(name string, content []byte) []byte {
	return append([]byte("dms backup 1\x00"+name+"\x00"), content...)
}

func putSigned(ctx context.Context, store Store, key ed25519.PrivateKey, name string, content any) error {
	b, err := json.Marshal(content)
	if err != nil {
		return err
	}
	out, err := json.Marshal(signed{b, ed25519.Sign(key, toSign(name, b))})
	if err != nil {
		return err
	}
	return store.Put(ctx, name, bytes.NewReader(out), int64(len(out)))
}

func openSigned(ctx context.Context, store Store, key ed25519.PublicKey, name string, content any) error {
	r, err := store.Open(ctx, name)
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	b, err := io.ReadAll(io.LimitReader(r, 256<<20))
	if err != nil {
		return err
	}
	var s signed
	if json.Unmarshal(b, &s) != nil || !ed25519.Verify(key, toSign(name, s.Content), s.Signature) {
		return fmt.Errorf("%s was not made by this platform, or somebody has changed it", name)
	}
	return json.Unmarshal(s.Content, content)
}

// Sets returns the IDs of all complete sets, the oldest first.
func Sets(ctx context.Context, store Store) (ids []string, err error) {
	err = store.Each(ctx, "sets/", func(name string, _ int64) error {
		id := strings.TrimSuffix(strings.TrimPrefix(name, "sets/"), ".json")
		if _, err := time.Parse(idFormat, id); err != nil {
			return fmt.Errorf("%s is not the name of a set", name)
		}
		ids = append(ids, id)
		return nil
	})
	slices.Sort(ids)
	return ids, err
}

// OpenSet reads a set, or the newest one if id is empty.
func OpenSet(ctx context.Context, store Store, key ed25519.PublicKey, id string) (s Set, err error) {
	if id == "" {
		ids, err := Sets(ctx, store)
		if err != nil {
			return s, err
		}
		if len(ids) == 0 {
			return s, ErrNotFound
		}
		id = ids[len(ids)-1]
	}
	if err := openSigned(ctx, store, key, "sets/"+id+".json", &s); err != nil {
		return s, err
	}
	if _, err := time.Parse(idFormat, s.ID); err != nil || s.ID != id {
		return s, fmt.Errorf("the set %s is damaged", id)
	}
	return s, nil
}

// sum counts and hashes what passes through it.
type sum struct {
	w io.Writer
	h interface {
		io.Writer
		Sum([]byte) []byte
	}
	n int64
}

func newSum(w io.Writer) *sum { return &sum{w: w, h: sha256.New()} }

func (s *sum) Write(p []byte) (int, error) {
	n, err := s.w.Write(p)
	_, _ = s.h.Write(p[:n])
	s.n += int64(n)
	return n, err
}

func (s *sum) piece(name string) Piece { return Piece{name, hex.EncodeToString(s.h.Sum(nil)), s.n} }

const chunk = 64 << 10 // of the format of age

// seal encrypts what write produces and stores it. size is that of the content, or -1.
func seal(ctx context.Context, store Store, to age.Recipient, name string, size int64, write func(io.Writer) error) (Piece, error) {
	in, out := io.Pipe()
	total := newSum(out)
	// The beginning has the same length every time, so the complete size is known before.
	if size >= 0 {
		var start bytes.Buffer
		if _, err := age.Encrypt(&start, to); err != nil {
			return Piece{}, err
		}
		size += int64(start.Len()) + 16*max(1, (size+chunk-1)/chunk)
	}
	done := make(chan error, 1)
	go func() {
		w, err := age.Encrypt(total, to)
		if err == nil {
			err = write(w)
		}
		if err == nil {
			err = w.Close()
		}
		_ = out.CloseWithError(err) // nil: complete
		done <- err
	}()
	err := store.Put(ctx, name, in, size)
	_ = in.CloseWithError(errors.New("the backup store took only a part")) // ends the writer if it still runs
	if wrote := <-done; wrote != nil && (err == nil || !errors.Is(wrote, io.ErrClosedPipe)) {
		err = errors.Join(wrote, err)
	}
	if err != nil {
		return Piece{}, fmt.Errorf("%s: %w", name, err)
	}
	return total.piece(name), nil
}

// open decrypts a piece and hands it to read. It fails if anything was changed. What read
// got before that may be wrong, so it must not be used then.
func open(ctx context.Context, store Store, key age.Identity, p Piece, read func(io.Reader) error) error {
	return check(ctx, store, p, func(r io.Reader) error {
		content, err := age.Decrypt(r, key)
		if err != nil {
			return err
		}
		if err := read(content); err != nil {
			return err
		}
		_, err = io.Copy(io.Discard, content)
		return err
	})
}

// check reads a piece as it is stored and compares it with what it was.
func check(ctx context.Context, store Store, p Piece, read func(io.Reader) error) error {
	r, err := store.Open(ctx, p.Name)
	if err != nil {
		return fmt.Errorf("%s: %w", p.Name, err)
	}
	defer func() { _ = r.Close() }()
	total := newSum(io.Discard)
	in := io.TeeReader(r, total)
	if err := read(in); err != nil {
		return fmt.Errorf("%s: %w", p.Name, err)
	}
	if _, err := io.Copy(io.Discard, in); err != nil {
		return fmt.Errorf("%s: %w", p.Name, err)
	}
	if total.piece(p.Name) != p {
		return fmt.Errorf("%s is damaged", p.Name)
	}
	return nil
}

// putList stores the list of a bucket under its own hash.
func putList(ctx context.Context, store Store, files []file) (Piece, error) {
	slices.SortFunc(files, func(a, b file) int { return strings.Compare(a.Key, b.Key) })
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	out := json.NewEncoder(z)
	for _, f := range files {
		if err := out.Encode(f); err != nil {
			return Piece{}, err
		}
	}
	if err := z.Close(); err != nil {
		return Piece{}, err
	}
	h := sha256.Sum256(b.Bytes())
	p := Piece{SHA256: hex.EncodeToString(h[:]), Size: int64(b.Len())}
	p.Name = "lists/" + p.SHA256 + ".gz"
	return p, store.Put(ctx, p.Name, &b, p.Size)
}

func openList(ctx context.Context, store Store, p Piece, visit func(file) error) error {
	return check(ctx, store, p, func(r io.Reader) error {
		z, err := gzip.NewReader(bufio.NewReader(r))
		if err != nil {
			return err
		}
		in := json.NewDecoder(z)
		for {
			var f file
			if err := in.Decode(&f); errors.Is(err, io.EOF) {
				return nil
			} else if err != nil {
				return err
			}
			if err := visit(f); err != nil {
				return err
			}
		}
	})
}
