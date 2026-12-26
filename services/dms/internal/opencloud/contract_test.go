//go:build contract

// These tests run against the real OpenCloud of the development tenants dev and demo:
// make contract. After a change of the OpenCloud version they show whether it still
// behaves as the DMS expects.
package opencloud_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/keycloak"
	"github.com/pradiptac/officeflow/services/dms/internal/opencloud"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/config"
)

type platform struct {
	endpoint, space string
	tokens          *keycloak.Tokens
	daily, operator *opencloud.Client
	destroyer       *opencloud.Client
}

func connect(t *testing.T, tenant string) platform {
	t.Helper()
	cfg, err := config.LoadTenantctl()
	if err != nil {
		t.Fatal(err)
	}
	db, err := pgx.Connect(t.Context(), cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close(context.Background()) }()
	var p platform
	if err := db.QueryRow(t.Context(), `SELECT endpoint, space_id FROM file_platforms JOIN tenants t ON t.id = tenant_id WHERE slug = $1`, tenant).Scan(&p.endpoint, &p.space); err != nil {
		t.Fatal(err)
	}
	if err := keycloak.Direct(cfg.RealmsURL, cfg.KeycloakURL); err != nil {
		t.Fatal(err)
	}
	password, err := keycloak.NewAdmin(cfg.RealmsURL, cfg.KeycloakClient, cfg.KeycloakSecret).ClientPassword(t.Context(), tenant, keycloak.SpacesClient)
	if err != nil {
		t.Fatal(err)
	}
	p.tokens = keycloak.NewSignedTokens(cfg.RealmsURL, tenant, keycloak.FilesClient, cfg.FileKeys)
	p.daily = opencloud.New(p.endpoint, p.tokens)
	p.destroyer = opencloud.New(p.endpoint, keycloak.NewSignedTokens(cfg.RealmsURL, tenant, keycloak.DestroyClient, cfg.DestroyKeys))
	p.operator = opencloud.New(p.endpoint, keycloak.NewPasswordTokens(cfg.RealmsURL, tenant, keycloak.SpacesClient, password))
	return p
}

func (p platform) put(t *testing.T, content []byte) string {
	t.Helper()
	id, err := p.daily.Put(t.Context(), p.space, "contract-test", rand.Text(), bytes.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = p.daily.Trash(context.Background(), id)
		_ = p.operator.Purge(context.Background(), id)
	})
	return id
}

// read waits until the content has reached the storage.
func (p platform) read(t *testing.T, id string) []byte {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		content, err := p.daily.Open(t.Context(), id, 0)
		if errors.Is(err, opencloud.ErrNotReady) && time.Now().Before(end) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = content.Close() }()
		got, err := io.ReadAll(content)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
}

func TestContractFilesComeBackUnchanged(t *testing.T) {
	p := connect(t, "dev")
	for name, size := range map[string]int{"empty": 0, "one byte": 1, "small": 10_000, "large": 40 << 20} {
		want := make([]byte, size)
		_, _ = rand.Read(want)
		if got := p.read(t, p.put(t, want)); sha256.Sum256(got) != sha256.Sum256(want) {
			t.Errorf("%s: %d bytes came back as %d different ones", name, len(want), len(got))
		}
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			want := []byte(rand.Text())
			id, err := p.daily.Put(t.Context(), p.space, "contract-"+string(want[:6]), "same name", bytes.NewReader(want), int64(len(want)))
			if err != nil {
				t.Error(err)
				return
			}
			if got := p.read(t, id); !bytes.Equal(got, want) {
				t.Errorf("parallel uploads were mixed: %s, %s", got, want)
			}
			if err := errors.Join(p.daily.Trash(t.Context(), id), p.operator.Purge(t.Context(), id)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}

func TestContractIncompleteUploadLeavesNothing(t *testing.T) {
	p := connect(t, "dev")
	name := rand.Text()
	half := io.MultiReader(strings.NewReader("half"), brokenReader{})
	if id, err := p.daily.Put(t.Context(), p.space, "contract-test", name, half, 8); err == nil {
		t.Fatalf("half a file was stored as %s", id)
	}
	id, err := p.daily.Put(t.Context(), p.space, "contract-test", name, strings.NewReader("complete"), 8)
	if err != nil {
		t.Fatalf("the name is blocked: %v", err)
	}
	if got := p.read(t, id); string(got) != "complete" {
		t.Errorf("got %q", got)
	}
	_ = p.daily.Trash(t.Context(), id)
	_ = p.operator.Purge(t.Context(), id)
}

type brokenReader struct{}

func (brokenReader) Read([]byte) (int, error) { return 0, errors.New("connection lost") }

func TestContractTrashAndPurge(t *testing.T) {
	p := connect(t, "dev")
	id := p.put(t, []byte("secret"))
	p.read(t, id)
	if err := p.daily.Trash(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if _, err := p.daily.Open(t.Context(), id, 0); !errors.Is(err, opencloud.ErrNotFound) {
		t.Errorf("a file in the trash can be opened: %v", err)
	}
	if err := p.daily.Trash(t.Context(), id); !errors.Is(err, opencloud.ErrNotFound) {
		t.Errorf("trashed twice: %v", err)
	}
	if err := p.daily.Purge(t.Context(), id); !opencloud.HasStatus(err, http.StatusForbidden) {
		t.Errorf("the account for the daily work can destroy files: %v", err)
	}
	if err := p.operator.Purge(t.Context(), id); err != nil {
		t.Errorf("the operator cannot destroy files: %v", err)
	}

	// The account that only destroys. It finds copies by the name that they had.
	name := rand.Text()
	id, err := p.daily.Put(t.Context(), p.space, "contract test", name, strings.NewReader("secret"), 6)
	if err != nil {
		t.Fatal(err)
	}
	p.read(t, id)
	if err := p.destroyer.Trash(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	trash, err := p.destroyer.ListTrash(t.Context(), p.space)
	if err != nil || !slices.Contains(trash, opencloud.Trashed{ID: id, Path: "contract test/" + name}) {
		t.Errorf("trash: %+v, %v", trash, err)
	}
	if err := p.destroyer.Purge(t.Context(), id); err != nil {
		t.Errorf("the account for destroying cannot destroy: %v", err)
	}
	if err := p.destroyer.Purge(t.Context(), id); !opencloud.HasStatus(err, http.StatusConflict) {
		t.Errorf("destroyed twice: %v", err)
	}
	if trash, err := p.destroyer.ListTrash(t.Context(), p.space); err != nil || slices.ContainsFunc(trash, func(x opencloud.Trashed) bool { return x.ID == id }) {
		t.Errorf("it is still in the trash: %v", err)
	}
}

func TestContractDailyAccountHasFewRights(t *testing.T) {
	p := connect(t, "dev")
	if id, err := p.daily.EnsureSpace(t.Context(), "contract "+rand.Text()); !opencloud.HasStatus(err, http.StatusForbidden) {
		t.Errorf("it created a space: %s, %v", id, err)
	}
	me, err := p.daily.Me(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if id, err := p.destroyer.EnsureSpace(t.Context(), "contract "+rand.Text()); !opencloud.HasStatus(err, http.StatusForbidden) {
		t.Errorf("the account for destroying created a space: %s, %v", id, err)
	}
	if err := p.daily.AddManager(t.Context(), p.space, me); !opencloud.HasStatus(err, http.StatusForbidden) {
		t.Errorf("it can make itself a manager: %v", err)
	}
	if err := p.daily.AddEditor(t.Context(), p.space, me); !opencloud.HasStatus(err, http.StatusForbidden) {
		t.Errorf("it can give access to others: %v", err)
	}
}

func TestContractTenantsAreSeparate(t *testing.T) {
	a, b := connect(t, "dev"), connect(t, "demo")
	if a.endpoint == b.endpoint || a.space == b.space {
		t.Fatalf("both tenants use %s, %s", a.endpoint, a.space)
	}
	file := a.put(t, []byte("only for dev"))
	a.read(t, file)
	// With its own login, demo asks its own instance for the file of dev.
	if _, err := b.daily.Open(t.Context(), file, 0); !errors.Is(err, opencloud.ErrNotFound) {
		t.Errorf("the file exists for demo: %v", err)
	}
	if _, err := b.daily.Put(t.Context(), a.space, "x", "y", strings.NewReader("z"), 1); err == nil {
		t.Error("demo wrote into the space of dev")
	}
	// The login of demo is worthless at the instance of dev, even for its operator.
	stranger := opencloud.New(a.endpoint, b.tokens)
	if _, err := stranger.Open(t.Context(), file, 0); !opencloud.HasStatus(err, http.StatusUnauthorized) {
		t.Errorf("demo opened a file of dev: %v", err)
	}
	if _, err := stranger.Me(t.Context()); !opencloud.HasStatus(err, http.StatusUnauthorized) {
		t.Errorf("demo logged in at the instance of dev: %v", err)
	}
	for name, tokens := range map[string]opencloud.TokenSource{"invalid": token("x.y.z"), "empty": token(" ")} {
		if _, err := opencloud.New(a.endpoint, tokens).Open(t.Context(), file, 0); !opencloud.HasStatus(err, http.StatusUnauthorized) {
			t.Errorf("%s token: %v", name, err)
		}
	}
}

func TestContractNoWebsite(t *testing.T) {
	resp, err := http.Get(connect(t, "dev").endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if page, _ := io.ReadAll(resp.Body); bytes.Contains(page, []byte("<html")) {
		t.Error("OpenCloud shows its own website")
	}
}

// The daily comparison depends on complete lists with the same IDs and sizes.
func TestContractList(t *testing.T) {
	p, folder := connect(t, "dev"), "contract-list-"+rand.Text()
	want := map[string]opencloud.Entry{}
	for _, size := range []int{0, 1, 5000} {
		name := rand.Text()
		id, err := p.daily.Put(t.Context(), p.space, folder, name, bytes.NewReader(make([]byte, size)), int64(size))
		if err != nil {
			t.Fatal(err)
		}
		want[id] = opencloud.Entry{ID: id, Name: name, Size: int64(size)}
	}
	entries, err := p.daily.List(t.Context(), p.space, folder)
	if err != nil || len(entries) != len(want) {
		t.Fatalf("%+v, %v", entries, err)
	}
	for _, e := range entries {
		if e != want[e.ID] {
			t.Errorf("got %+v, want %+v", e, want[e.ID])
		}
	}
	root, err := p.daily.List(t.Context(), p.space)
	found := false
	for _, e := range root {
		found = found || e.Name == folder && e.Folder
	}
	if err != nil || !found {
		t.Errorf("the folder is not in the list: %+v, %v", root, err)
	}
	if _, err := p.daily.List(t.Context(), p.space, rand.Text()); !errors.Is(err, opencloud.ErrNotFound) {
		t.Errorf("unknown folder: %v", err)
	}
	for id := range want {
		if err := errors.Join(p.daily.Trash(t.Context(), id), p.operator.Purge(t.Context(), id)); err != nil {
			t.Error(err)
		}
	}
	if left, err := p.daily.List(t.Context(), p.space, folder); err != nil || len(left) != 0 {
		t.Errorf("after deleting: %+v, %v", left, err)
	}
	if err := p.daily.TrashByName(t.Context(), p.space, folder); err != nil {
		t.Error(err)
	}
	// Another tenant's account gets no list.
	if _, err := connect(t, "demo").daily.List(t.Context(), p.space); err == nil {
		t.Error("the space of dev can be listed at demo")
	}
}
