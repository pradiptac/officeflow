package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"filippo.io/age"
)

// memory is a Store. fail makes storing a name fail.
type memory struct {
	sync.Mutex
	files map[string][]byte
	fail  func(name string) bool
	puts  int
}

func newMemory() *memory { return &memory{files: map[string][]byte{}} }

func (m *memory) Put(_ context.Context, name string, content io.Reader, size int64) error {
	b, err := io.ReadAll(content)
	if err != nil {
		return err
	}
	if size >= 0 && int64(len(b)) != size {
		return fmt.Errorf("%d bytes were announced, but %d came", size, len(b))
	}
	m.Lock()
	defer m.Unlock()
	if m.fail != nil && m.fail(name) {
		return errors.New("the disk is full")
	}
	m.files[name] = b
	m.puts++
	return nil
}

func (m *memory) Open(_ context.Context, name string) (io.ReadCloser, error) {
	m.Lock()
	defer m.Unlock()
	b, ok := m.files[name]
	if !ok {
		return nil, ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func (m *memory) Each(_ context.Context, prefix string, visit func(string, int64) error) error {
	for _, name := range m.names(prefix) {
		m.Lock()
		size := int64(len(m.files[name]))
		m.Unlock()
		if err := visit(name, size); err != nil {
			return err
		}
	}
	return nil
}

func (m *memory) Remove(_ context.Context, name string) error {
	m.Lock()
	defer m.Unlock()
	delete(m.files, name)
	return nil
}

func (m *memory) names(prefix string) (names []string) {
	m.Lock()
	defer m.Unlock()
	for name := range m.files {
		if strings.HasPrefix(name, prefix) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// platform is a small one with one tenant.
type platform struct {
	t              *testing.T
	backup         Backup
	restore        Restore
	store          *memory
	staging, files *memory
	dir            string
	now            time.Time
}

func start(t *testing.T) *platform {
	t.Helper()
	keys, err := NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	signing, err := ParseSigning(keys.Signing)
	if err != nil {
		t.Fatal(err)
	}
	verify, err := ParseVerify(keys.Verify)
	if err != nil {
		t.Fatal(err)
	}
	recipient, err := age.ParseHybridRecipient(keys.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := age.ParseHybridIdentity(keys.Identity)
	if err != nil {
		t.Fatal(err)
	}
	p := &platform{t: t, store: newMemory(), staging: newMemory(), files: newMemory(), dir: t.TempDir(), now: time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC)}
	p.backup = Backup{Store: p.store, Recipient: recipient, Signing: signing, Days: 10, Now: func() time.Time { return p.now }}
	p.restore = Restore{Store: p.store, Identity: identity, Verify: verify}
	for _, name := range []string{"config", "data"} {
		if err := os.Mkdir(filepath.Join(p.dir, name), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	p.write("config/opencloud.yaml", "secret of OpenCloud")
	p.staging.files["waiting"] = []byte("an upload")
	p.staging.files["pages/1"] = []byte("a picture")
	return p
}

func (p *platform) write(name, content string) {
	p.t.Helper()
	if err := os.WriteFile(filepath.Join(p.dir, name), []byte(content), 0o600); err != nil {
		p.t.Fatal(err)
	}
}

func (p *platform) content() Content {
	return Content{Schema: 24, Secrets: []byte("PASSWORD=secret"),
		Dump: func(_ context.Context, name string, w io.Writer) error {
			_, err := io.WriteString(w, "dump of "+name)
			return err
		},
		Waiting: Source{Bucket: "staging", Store: p.staging, Skip: "pages/"},
		Tenants: []Source{{Bucket: "tenant-acme", Store: p.files, Tenant: "acme", Dir: p.dir}}}
}

func (p *platform) run() Result {
	p.t.Helper()
	r, err := p.backup.Run(p.t.Context(), p.content())
	if err != nil {
		p.t.Fatal(err)
	}
	return r
}

func (p *platform) intact() {
	p.t.Helper()
	r, err := Check(p.t.Context(), p.store, p.restore.Verify, true)
	if err != nil || len(r.Wrong) > 0 || r.Checked != r.Pieces {
		p.t.Fatalf("the backups are not complete: %+v, %v", r, err)
	}
}

func TestBackupAndRestore(t *testing.T) {
	p, ctx := start(t), t.Context()
	sizes := []int{0, 1, chunk - 1, chunk, chunk + 1, 3 * chunk, 1<<20 + 7}
	for i, n := range sizes {
		p.files.files[fmt.Sprintf("a/b/%d", i)] = bytes.Repeat([]byte{byte(i + 1)}, n)
	}
	p.write("data/node.mpk", "metadata")
	if err := os.Mkdir(filepath.Join(p.dir, "data", "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../node.mpk", filepath.Join(p.dir, "data", "empty", "link")); err != nil {
		t.Fatal(err)
	}
	r := p.run()
	if r.NewFiles != int64(len(sizes))+1 {
		t.Errorf("%d new files", r.NewFiles)
	}
	p.intact()
	for name, b := range p.store.files {
		if bytes.Contains(b, []byte("=secret")) || bytes.Contains(b, []byte("secret of")) || bytes.Contains(b, []byte("dump of")) || bytes.Contains(b, []byte("an upload")) {
			t.Errorf("%s can be read", name)
		}
	}

	s, err := OpenSet(ctx, p.store, p.restore.Verify, "")
	if err != nil || s.ID != "20261201T020000Z" || s.Schema != 24 {
		t.Fatal(s, err)
	}
	if secrets, err := p.restore.Secrets(ctx, s); err != nil || string(secrets) != "PASSWORD=secret" {
		t.Error(string(secrets), err)
	}
	for _, name := range []string{"dms", "keycloak"} {
		var got []byte
		if err := p.restore.Database(ctx, s, name, func(in io.Reader) (err error) { got, err = io.ReadAll(in); return err }); err != nil || string(got) != "dump of "+name {
			t.Error(string(got), err)
		}
	}
	to := newMemory()
	if n, err := p.restore.Files(ctx, s, "tenant-acme", to); err != nil || int(n) != len(sizes) {
		t.Fatal(n, err)
	}
	for name, want := range p.files.files {
		if got, ok := to.files[name]; !ok || !bytes.Equal(got, want) {
			t.Errorf("%s has %d bytes instead of %d", name, len(got), len(want))
		}
	}
	// Once more after an interruption: only what is missing.
	delete(to.files, "a/b/3")
	to.puts = 0
	if _, err := p.restore.Files(ctx, s, "tenant-acme", to); err != nil || to.puts != 1 {
		t.Error(to.puts, err)
	}
	to = newMemory()
	if _, err := p.restore.Files(ctx, s, "staging", to); err != nil || len(to.files) != 1 || string(to.files["waiting"]) != "an upload" {
		t.Error(to.files, err)
	}

	dir := t.TempDir()
	for _, name := range []string{"config", "data"} { // where the volumes begin
		if err := os.Mkdir(filepath.Join(dir, name), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.restore.Volume(ctx, s, "acme", dir); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "config/opencloud.yaml")); err != nil || string(b) != "secret of OpenCloud" { //nolint:gosec // a directory of this test
		t.Error(string(b), err)
	}
	if to, err := os.Readlink(filepath.Join(dir, "data/empty/link")); err != nil || to != "../node.mpk" {
		t.Error(to, err)
	}
	if info, err := os.Stat(filepath.Join(dir, "config/opencloud.yaml")); err != nil || info.Mode().Perm() != 0o600 {
		t.Error(info, err)
	}
	if err := p.restore.Volume(ctx, s, "acme", dir); err == nil {
		t.Error("a restore has overwritten something")
	}
}

func TestOnlyNewFilesAreStored(t *testing.T) {
	p := start(t)
	p.files.files["old"] = []byte("old")
	p.run()
	p.now = p.now.Add(time.Hour)
	p.files.files["new"] = []byte("new one")
	delete(p.staging.files, "waiting")
	if r := p.run(); r.NewFiles != 1 || r.Set.Files[1].Count != 2 || r.Set.Files[1].Bytes != 10 {
		t.Errorf("%+v", r)
	}
	p.intact()
	// Somebody has removed a file from the store. The next backup is complete again.
	for _, name := range p.store.names("files/tenant-acme/") {
		_ = p.store.Remove(t.Context(), name)
	}
	if r, err := Check(t.Context(), p.store, p.restore.Verify, false); err != nil || len(r.Wrong) != 2 {
		t.Error(r, err)
	}
	p.now = p.now.Add(time.Hour)
	if r := p.run(); r.NewFiles != 2 {
		t.Errorf("%+v", r)
	}
	if n, err := p.restore.Files(t.Context(), p.last(), "tenant-acme", newMemory()); err != nil || n != 2 {
		t.Error(n, err)
	}
}

func (p *platform) last() Set {
	p.t.Helper()
	s, err := OpenSet(p.t.Context(), p.store, p.restore.Verify, "")
	if err != nil {
		p.t.Fatal(err)
	}
	return s
}

func TestUploadsInFlightAreInTheBackup(t *testing.T) {
	p := start(t)
	c := p.content()
	c.Dump = func(_ context.Context, name string, w io.Writer) error {
		if name == "keycloak" { // the database dms knows both of them as waiting
			p.staging.files["another"] = []byte("came between")
			delete(p.staging.files, "waiting")
			p.files.files["stored"] = []byte("an upload")
		}
		_, err := io.WriteString(w, "dump")
		return err
	}
	if _, err := p.backup.Run(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	to := newMemory()
	if _, err := p.restore.Files(t.Context(), p.last(), "staging", to); err != nil || len(to.files) != 2 {
		t.Error(to.files, err)
	}
	if _, err := p.restore.Files(t.Context(), p.last(), "tenant-acme", to); err != nil || string(to.files["stored"]) != "an upload" {
		t.Error(to.files, err)
	}
}

func TestFailedBackupChangesNothing(t *testing.T) {
	broken := map[string]func(*platform, *Content){
		"no space for a file": func(p *platform, _ *Content) {
			p.store.fail = func(n string) bool { return strings.HasPrefix(n, "files/tenant") }
		},
		"no space for a database": func(p *platform, _ *Content) {
			p.store.fail = func(n string) bool { return strings.HasSuffix(n, "-dms") }
		},
		"no space for the set": func(p *platform, _ *Content) {
			p.store.fail = func(n string) bool { return strings.HasPrefix(n, "sets/") }
		},
		"the database is gone": func(_ *platform, c *Content) {
			c.Dump = func(_ context.Context, _ string, w io.Writer) error {
				_, _ = io.WriteString(w, "half of")
				return errors.New("connection lost")
			}
		},
		"a volume is missing": func(_ *platform, c *Content) { c.Tenants[0].Dir = "/nowhere" },
	}
	for name, breaks := range broken {
		t.Run(name, func(t *testing.T) {
			p := start(t)
			p.files.files["one"] = []byte("one")
			p.run()
			p.now = p.now.Add(20 * 24 * time.Hour) // the first one is too old now
			p.files.files["two"] = []byte("two")
			c := p.content()
			breaks(p, &c)
			if _, err := p.backup.Run(t.Context(), c); err == nil {
				t.Fatal("the backup says that it is complete")
			}
			if sets := p.store.names("sets/"); len(sets) != 1 {
				t.Error(sets)
			}
			p.intact()
			// What was left over is removed by the next one.
			p.store.fail = nil
			p.now = p.now.Add(time.Hour)
			p.run()
			p.intact()
			if left := p.store.names(""); len(left) != 10 {
				t.Errorf("%d things are left: %v", len(left), left)
			}
		})
	}
}

func TestOldBackupsAreRemoved(t *testing.T) {
	p := start(t)
	p.files.files["destroyed"] = []byte("until 5 December")
	p.files.files["stays"] = []byte("stays")
	destroyed := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	var gone time.Time
	for range 4 * 24 { // every six hours
		if !p.now.Before(destroyed) {
			delete(p.files.files, "destroyed")
		}
		p.run()
		if n := len(p.store.names("files/tenant-acme/")); n == 1 && gone.IsZero() {
			gone = p.now
		}
		p.now = p.now.Add(6 * time.Hour)
	}
	if gone.IsZero() || gone.Sub(destroyed) > 10*24*time.Hour || gone.Sub(destroyed) < 8*24*time.Hour {
		t.Errorf("destroyed on %s and gone on %s, with a limit of 10 days", destroyed, gone)
	}
	p.intact()
	// Of the last two days all, before that one of each day.
	if n := len(p.store.names("sets/")); n < 15 || n > 17 {
		t.Errorf("%d sets: %v", n, p.store.names("sets/"))
	}
}

func TestChangedBackupsAreNoticed(t *testing.T) {
	p, ctx := start(t), t.Context()
	p.files.files["one"] = []byte("one")
	first := p.run().Set
	p.now = p.now.Add(time.Hour)
	p.files.files["two"] = []byte("two")
	s := p.run().Set
	bad := func(name string, change func([]byte) []byte) {
		t.Helper()
		before := slices.Clone(p.store.files[name])
		p.store.files[name] = change(before)
		if r, err := Check(ctx, p.store, p.restore.Verify, true); err != nil || !slices.Contains(r.Wrong, name) {
			t.Errorf("%s: %+v, %v", name, r, err)
		}
		p.store.files[name] = before
	}
	flip := func(b []byte) []byte { b = slices.Clone(b); b[len(b)/2] ^= 1; return b }
	for _, name := range p.store.names("") {
		bad(name, flip)
		bad(name, func(b []byte) []byte { return b[:len(b)-1] })
	}
	// An older set in the place of the new one.
	bad("sets/"+s.ID+".json", func([]byte) []byte { return p.store.files["sets/"+first.ID+".json"] })

	// Nothing of a damaged database gets to PostgreSQL, although its beginning is right.
	name := s.Databases["dms"].Name
	p.store.files[name] = p.store.files[name][:len(p.store.files[name])-1]
	if err := p.restore.Database(ctx, s, "dms", func(io.Reader) error { t.Error("a damaged database was used"); return nil }); err == nil {
		t.Error("a damaged database was restored")
	}
	// Somebody else can encrypt for the same key, but not sign.
	other := start(t)
	other.backup.Recipient, other.backup.Store = p.backup.Recipient, p.store
	if err := putSigned(ctx, p.store, other.backup.Signing, "sets/20270101T000000Z.json", s); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenSet(ctx, p.store, p.restore.Verify, ""); err == nil {
		t.Error("a set of somebody else was accepted")
	}
}

func TestClockThatGoesBack(t *testing.T) {
	p := start(t)
	p.run()
	p.now = p.now.Add(-time.Hour)
	if _, err := p.backup.Run(t.Context(), p.content()); err == nil {
		t.Error("a backup was made that is older than the last one")
	}
}

func TestDestructions(t *testing.T) {
	p := start(t)
	if err := p.backup.Note(t.Context(), []string{"Contract with Miller"}); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(p.store.files[destructions], []byte("Miller")) {
		t.Error("the list can be read")
	}
	var got []string
	if err := p.restore.Destructions(t.Context(), &got); err != nil || len(got) != 1 || got[0] != "Contract with Miller" {
		t.Error(got, err)
	}
}

func TestFilesThatChangeWhileTheyArePacked(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "grows")
	if err := os.WriteFile(name, bytes.Repeat([]byte("x"), 1<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	done, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for i := 0; ; i++ {
			select {
			case <-done:
				return
			default:
				_ = os.Truncate(name, int64(i%3)<<19)
			}
		}
	}()
	for range 50 {
		var b bytes.Buffer
		if err := pack(dir, &b); err != nil {
			t.Fatal(err)
		}
		if err := unpack(&b, t.TempDir()); err != nil {
			t.Fatal(err)
		}
	}
	close(done)
	<-stopped
}
