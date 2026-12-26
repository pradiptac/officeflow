package files_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/clamav"
	"github.com/pradiptac/officeflow/services/dms/internal/files"
	"github.com/pradiptac/officeflow/services/dms/internal/identity"
	"github.com/pradiptac/officeflow/services/dms/internal/keycloak/keycloaktest"
	"github.com/pradiptac/officeflow/services/dms/internal/opencloud/opencloudtest"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/testdb"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

// area is a staging area in memory.
type area struct {
	mu      sync.Mutex
	content map[string]string
	fail    error
	during  func() // runs once, in the middle of a transfer
}

func (a *area) Put(_ context.Context, key string, r io.Reader, size int64) error {
	if during := a.during; during != nil {
		a.during = nil
		during()
	}
	b, err := io.ReadAll(r)
	a.mu.Lock()
	defer a.mu.Unlock()
	if err = errors.Join(err, a.fail); err != nil {
		return err
	}
	if int64(len(b)) != size {
		return fmt.Errorf("%d bytes instead of %d", len(b), size)
	}
	a.content[key] = string(b)
	return nil
}

func (a *area) Open(_ context.Context, key string) (io.ReadCloser, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	content, ok := a.content[key]
	if !ok {
		return nil, errors.New("nothing there")
	}
	return io.NopCloser(strings.NewReader(content)), a.fail
}

func (a *area) Remove(_ context.Context, key string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.fail == nil {
		delete(a.content, key)
	}
	return a.fail
}

func (a *area) Each(_ context.Context, _ string, visit func(string, time.Time) error) error {
	a.mu.Lock()
	keys := slices.Collect(maps.Keys(a.content))
	a.mu.Unlock()
	for _, key := range keys {
		if err := visit(key, time.Now().Add(-time.Hour)); err != nil {
			return err
		}
	}
	return nil
}

type scanner func(content string) (clamav.Verdict, error)

func (s scanner) Scan(_ context.Context, r io.Reader) (clamav.Verdict, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return clamav.Verdict{}, err
	}
	return s(string(b))
}

type system struct {
	t         *testing.T
	db        testdb.DB
	kc        *keycloaktest.Server
	oc        *opencloudtest.Server
	staging   *area
	scan      scanner
	service   *files.Service
	platforms *files.Platforms
	stored    files.Stored
	api       http.Handler
	log       *slog.Logger
}

const maxSize = 1 << 20

var quick = files.Times{Lease: time.Minute, Attempt: time.Minute, Readable: 300 * time.Millisecond, Idle: 10 * time.Millisecond, FirstWait: time.Minute}

func start(t *testing.T) *system {
	s := &system{t: t, db: testdb.Migrated(t), kc: keycloaktest.New(t), oc: opencloudtest.New(t, "operator"), staging: &area{content: map[string]string{}},
		stored: func(context.Context, pgx.Tx, uuid.UUID, uuid.UUID, uuid.UUID) error { return nil },
		log:    slog.New(slog.NewTextHandler(t.Output(), &slog.HandlerOptions{Level: slog.LevelInfo}))}
	s.scan = func(content string) (clamav.Verdict, error) {
		switch {
		case strings.Contains(content, "virus"):
			return clamav.Verdict{Malware: "Test.Virus"}, nil
		case strings.Contains(content, "too deep"):
			return clamav.Verdict{Unchecked: "Heuristics.Limits.Exceeded"}, nil
		case strings.Contains(content, "password"):
			return clamav.Verdict{Locked: true}, nil
		}
		return clamav.Verdict{}, nil
	}
	keys, err := secret.New(strings.Repeat("s", 32))
	if err != nil {
		t.Fatal(err)
	}
	base, _ := url.Parse("https://dms.example")
	db := s.db.App(t, 8)
	users := identity.New(db, tenancy.NewDirectory(db, base), base, s.kc.RealmsURL(), keys, s.log)
	s.platforms = files.NewPlatforms(s.kc.RealmsURL(), keys)
	s.service = files.New(db, s.staging, s.platforms, maxSize, s.log)
	s.api = httpapi.NewHandler(s.log, users.Guard, append(append(users.Routes(), s.service.Routes()...), httpapi.Route{
		// Package documents decides who may load a file. Here everybody of the tenant may.
		Pattern: "GET /api/v1/files/{id}/content", Handler: func(w http.ResponseWriter, r *http.Request) error {
			id, err := httpapi.PathID(r, "id")
			if err != nil {
				return err
			}
			return s.service.Send(w, r, id, "Vertrag „neu“ ä.pdf", "")
		}}))
	return s
}

func (s *system) worker(times files.Times) *files.Worker {
	return files.NewWorker(s.db.As(s.t, "dms_worker", 6), s.staging, scanner(func(c string) (clamav.Verdict, error) { return s.scan(c) }), s.platforms, s.stored, times, s.log)
}

type person struct {
	*system
	tenant uuid.UUID
	slug   string
	id     uuid.UUID
}

// tenant adds a customer with storage and somebody who may upload.
func (s *system) tenant(slug string) person {
	id := s.db.AddTenant(s.t, slug)
	s.db.Exec(s.t, `INSERT INTO file_platforms (id, tenant_id, endpoint, space_id) VALUES ($1, $1, $2, $3)`, id.String(), s.oc.URL, "space$"+slug)
	s.db.Exec(s.t, `INSERT INTO roles (id, tenant_id, name) VALUES ($1, $1, 'Author')`, id.String())
	s.db.Exec(s.t, `INSERT INTO role_permissions (tenant_id, role_id, permission) VALUES ($1, $1, 'documents.create')`, id.String())
	p := (&person{system: s, tenant: id, slug: slug}).colleague("author")
	s.db.Exec(s.t, `INSERT INTO role_grants (id, tenant_id, role_id, user_id) VALUES ($1, $1, $1, $2)`, id.String(), p.id.String())
	return p
}

// colleague adds somebody without rights; the session token is the user ID.
func (p *person) colleague(name string) person {
	id := uuid.NewV7()
	p.db.Exec(p.t, `INSERT INTO users (id, tenant_id, email, status) VALUES ($1, $2, $3, 'active')`, id.String(), p.tenant.String(), name+"@"+p.slug+".example")
	p.db.Exec(p.t, `INSERT INTO sessions (id, tenant_id, user_id, token_hash, refresh_token, expires_at, next_check_at)
		VALUES ($1, $2, $1, sha256($3::bytea), 'x', now() + interval '1 hour', now() + interval '1 hour')`, id.String(), p.tenant.String(), []byte(id.String()))
	return person{p.system, p.tenant, p.slug, id}
}

func (p person) request(method, path string, body io.Reader, header ...string) *http.Request {
	r := httptest.NewRequestWithContext(p.t.Context(), method, "https://"+p.slug+".dms.example/api/v1"+path, body)
	r.Header.Set("Cookie", "__Host-dms_session="+p.id.String())
	for pair := range slices.Chunk(header, 2) {
		r.Header.Set(pair[0], pair[1])
	}
	return r
}

func (p person) send(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	p.api.ServeHTTP(w, r)
	return w
}

type obj = map[string]any

// want checks the status, or status and code like "409 CODE", and returns the body.
func (p person) want(expected string, r *http.Request) obj {
	p.t.Helper()
	w := p.send(r)
	var out obj
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	got := fmt.Sprint(w.Code)
	if e, ok := out["error"].(obj); ok && strings.Contains(expected, " ") {
		got += " " + e["code"].(string)
	}
	if got != expected {
		p.t.Errorf("%s %s: got %s %s, want %s", r.Method, r.URL.Path, got, w.Body, expected)
	}
	return out
}

func (p person) announce(key, name string, size int) *http.Request {
	body, _ := json.Marshal(obj{"name": name, "size": size})
	return p.request("POST", "/uploads", bytes.NewReader(body), "Content-Type", "application/json", "Idempotency-Key", key)
}

func (p person) content(id, content string) *http.Request {
	return p.request("PUT", "/uploads/"+id+"/content", strings.NewReader(content))
}

// upload does what a browser does and returns the ID of the upload.
func (p person) upload(name, content string) string {
	p.t.Helper()
	id, _ := p.want("201", p.announce(uuid.NewV4().String(), name, len(content)))["id"].(string)
	if state := p.want("202", p.content(id, content))["state"]; state != "checking" {
		p.t.Errorf("state after the transfer: %v", state)
	}
	return id
}

func (p person) look(id string) (state, reason, file string) {
	p.t.Helper()
	u := p.want("200", p.request("GET", "/uploads/"+id, nil))
	file, _ = u["file_id"].(string)
	return u["state"].(string), u["reason"].(string), file
}

func (p person) load(file string, header ...string) *httptest.ResponseRecorder {
	return p.send(p.request("GET", "/files/"+file+"/content", nil, header...))
}

// run lets a worker finish everything that is due.
func (s *system) run(w *files.Worker) (n int) {
	s.t.Helper()
	for {
		found, err := w.Next(s.t.Context(), 2)
		if err != nil {
			s.t.Fatal(err)
		}
		if !found {
			return n
		}
		n++
	}
}

func (s *system) due() { s.db.Exec(s.t, `UPDATE uploads SET next_attempt_at = now()`) }

func TestUploadAndDownload(t *testing.T) {
	s := start(t)
	p, w := s.tenant("acme"), s.worker(quick)
	pdf := "%PDF-1.7\n" + strings.Repeat("content ", 10_000)
	for name, content := range map[string]string{"Vertrag „neu“ ä.pdf": pdf, "empty.txt": "", "one.bin": "x"} {
		id := p.upload(name, content)
		if state, _, file := p.look(id); state != "checking" || file != "" {
			t.Errorf("%s was finished before it was checked: %s", name, state)
		}
		s.run(w)
		state, _, file := p.look(id)
		if state != "stored" {
			t.Fatalf("%s: %s", name, state)
		}
		got := p.load(file)
		if got.Code != 200 || got.Body.String() != content {
			t.Errorf("%s: %d, %d bytes", name, got.Code, got.Body.Len())
		}
		h := got.Header()
		if h.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(h.Get("Content-Disposition"), "attachment; filename") ||
			!strings.Contains(h.Get("Content-Security-Policy"), "sandbox") || h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("a browser could show the file as a page: %v", h)
		}
		if again := p.load(file, "If-None-Match", h.Get("ETag")); again.Code != 304 || again.Body.Len() != 0 {
			t.Errorf("unchanged file was sent again: %d", again.Code)
		}
	}
	id := p.upload("again.pdf", pdf)
	s.run(w)
	_, _, file := p.look(id)
	for header, want := range map[string]string{"bytes=5-7": pdf[5:8], "bytes=-3": pdf[len(pdf)-3:], "bytes=79000-": pdf[79000:]} {
		if part := p.load(file, "Range", header); part.Code != 206 || part.Body.String() != want {
			t.Errorf("%s: %d, %d bytes", header, part.Code, part.Body.Len())
		}
	}
	if len(s.staging.content) != 0 {
		t.Errorf("%d files stay in staging", len(s.staging.content))
	}
	for query, want := range map[string]int{
		`SELECT count(*) FROM files WHERE media_type = 'application/pdf'`:                        2,
		`SELECT count(*) FROM storage_attempts WHERE outcome = 'used'`:                           4,
		`SELECT count(*) FROM audit_logs WHERE action = 'file.stored' AND actor_kind = 'system'`: 4,
	} {
		if n := s.db.Count(t, query); n != want {
			t.Errorf("%s: %d, want %d", query, n, want)
		}
	}
}

func TestRepeatedRequestsMakeOneUpload(t *testing.T) {
	s := start(t)
	p := s.tenant("acme")
	first := p.want("201", p.announce("key-1", "a.txt", 5))["id"].(string)
	if again := p.want("200", p.announce("key-1", "a.txt", 5))["id"]; again != first {
		t.Errorf("a second upload: %v", again)
	}
	p.want("409 IDEMPOTENCY_KEY_REUSED", p.announce("key-1", "b.txt", 5))
	p.want("409 IDEMPOTENCY_KEY_REUSED", p.announce("key-1", "a.txt", 6))
	p.want("202", p.content(first, "hello"))
	p.want("200", p.content(first, "OTHER")) // ignored
	s.run(s.worker(quick))
	p.want("200", p.content(first, "OTHER"))
	_, _, file := p.look(first)
	if got := p.load(file).Body.String(); got != "hello" {
		t.Errorf("got %q", got)
	}
	if n := s.db.Count(t, `SELECT count(*) FROM files`); n != 1 {
		t.Errorf("%d files", n)
	}
	// The same key belongs to one person only.
	other := s.tenant("other")
	if id := other.want("201", other.announce("key-1", "a.txt", 5))["id"]; id == first {
		t.Error("two people share an upload")
	}

	// A second transfer overtakes the first one: it wins as a whole.
	slow := p.want("201", p.announce("key-3", "race", 5))["id"].(string)
	s.staging.during = func() { p.want("202", p.content(slow, "first")) }
	p.want("202", p.content(slow, "later"))
	s.run(s.worker(quick))
	if _, _, file := p.look(slow); p.load(file).Body.String() != "first" || len(s.staging.content) != 0 {
		t.Errorf("the slower transfer replaced a complete one: %v", s.staging.content)
	}

	// Many at the same time.
	id := p.want("201", p.announce("key-2", "race", 5))["id"].(string)
	var wg sync.WaitGroup
	for _, content := range []string{"aaaaa", "bbbbb", "ccccc", "ddddd"} {
		wg.Go(func() { p.send(p.content(id, content)) })
	}
	wg.Wait()
	if len(s.staging.content) != 1 {
		t.Errorf("%d copies in staging", len(s.staging.content))
	}
	s.run(s.worker(quick))
	if state, _, _ := p.look(id); state != "stored" {
		t.Errorf("state %s", state)
	}
}

type broken struct{ io.Reader }

func (b broken) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF // what the server reports when a client goes away
	}
	return n, err
}

func TestInterruptedTransferCanBeRepeated(t *testing.T) {
	s := start(t)
	p := s.tenant("acme")
	id := p.want("201", p.announce("k", "a.txt", 11))["id"].(string)
	half := p.request("PUT", "/uploads/"+id+"/content", broken{strings.NewReader("hello")})
	half.ContentLength = 11
	p.want("400 UPLOAD_INTERRUPTED", half)
	s.staging.fail = errors.New("no space")
	p.want("503 STORAGE_UNAVAILABLE", p.content(id, "hello world"))
	s.staging.fail = nil
	if state, _, _ := p.look(id); state != "waiting" || len(s.staging.content) != 0 {
		t.Fatalf("state %s, staging %v", state, s.staging.content)
	}
	p.want("202", p.content(id, "hello world"))
	s.run(s.worker(quick))
	if state, _, _ := p.look(id); state != "stored" {
		t.Errorf("state %s", state)
	}
}

func TestRefusedUploads(t *testing.T) {
	s := start(t)
	p := s.tenant("acme")
	p.want("413 FILE_TOO_LARGE", p.announce("k", "a", maxSize+1))
	p.want("400", p.announce("k", "a", -1))
	p.want("400", p.announce("", "a", 1))
	p.want("400", p.announce("with space", "a", 1))
	p.want("400", p.announce(strings.Repeat("k", 101), "a", 1))
	for _, name := range []string{"", "  ", "..", "a/b", `a\b`, "a\nb", "a\x00", strings.Repeat("x", 256), "a\u202egpj.exe"} {
		p.want("400", p.announce("k", name, 1))
	}
	id := p.want("201", p.announce("k", "a", 5))["id"].(string)
	p.want("400 SIZE_MISMATCH", p.content(id, "1234"))
	p.want("400 SIZE_MISMATCH", p.content(id, "123456"))
	unknown := p.content(id, "12345")
	unknown.ContentLength = -1
	p.want("411", unknown)

	reader := p.colleague("reader")
	reader.want("403", reader.announce("k", "a", 1))
	s.db.Exec(t, `INSERT INTO uploads (id, tenant_id, user_id, idempotency_key, name, size) SELECT gen_random_uuid(), $1, $2, 'x' || n, 'x', 1 FROM generate_series(1, 99) n`, p.tenant.String(), p.id.String())
	p.want("429 TOO_MANY_UPLOADS", p.announce("k2", "a", 1))
	p.want("200", p.announce("k", "a", 5)) // an earlier one is still found

	s.db.Exec(t, `UPDATE uploads SET created_at = now() - interval '25 hours'`)
	s.worker(quick).Clean(t.Context())
	p.want("410 UPLOAD_EXPIRED", p.content(id, "12345"))
	p.want("201", p.announce("k2", "a", 1))

	empty := s.tenant("empty")
	s.db.Exec(t, `DELETE FROM file_platforms WHERE tenant_id = $1`, empty.tenant.String())
	empty.want("503 FILES_NOT_READY", empty.announce("k", "a", 1))
	if n := s.run(s.worker(quick)); n != 0 {
		t.Errorf("the worker found %d uploads", n)
	}
}

// Whoever may edit a document can also upload a new version of it.
func TestWhoMayUpload(t *testing.T) {
	s := start(t)
	p := s.tenant("acme")
	owner, manager := p.colleague("owner"), p.colleague("manager")
	department := uuid.NewV7().String()
	s.db.Exec(t, `INSERT INTO departments (id, tenant_id, name) VALUES ($1, $2, 'Sales')`, department, p.tenant.String())
	upload := p.want("201", p.announce("k", "a", 1))["id"].(string)
	p.want("202", p.content(upload, "a"))
	s.run(s.worker(quick))
	owner.want("403", owner.announce("k", "a", 1))
	s.db.Exec(t, `WITH d AS (INSERT INTO documents (id, tenant_id, number, title, classification, owner_id, created_by, department_id) VALUES ($1, $2, '1', 't', 'internal', $3, $3, $4))
		INSERT INTO document_versions (tenant_id, document_id, number, file_id, name, created_by) SELECT $2, $1, 1, file_id, 'n', $3 FROM uploads WHERE id = $5`,
		uuid.NewV7().String(), p.tenant.String(), owner.id.String(), department, upload)
	owner.want("201", owner.announce("k", "a", 1))
	manager.want("403", manager.announce("k", "a", 1))
	s.db.Exec(t, `UPDATE documents SET deleted_at = now(), deleted_by = owner_id`)
	owner.want("403", owner.announce("k2", "a", 1))
	s.db.Exec(t, `INSERT INTO department_members (tenant_id, department_id, user_id, manager) VALUES ($1, $2, $3, true)`, p.tenant.String(), department, manager.id.String())
	manager.want("201", manager.announce("k", "a", 1))
}

func TestOwnUploadsThatAreNoFileYet(t *testing.T) {
	s := start(t)
	p, other := s.tenant("acme"), s.tenant("other")
	for i, content := range []string{"good", "virus", "too deep"} {
		p.want("202", p.content(p.want("201", p.announce(fmt.Sprint(i), content, len(content)))["id"].(string), content))
	}
	s.run(s.worker(quick))
	p.want("201", p.announce("w", "waiting", 1))
	names := func(p person) (all string) {
		for _, u := range p.want("200", p.request("GET", "/uploads", nil))["uploads"].([]any) {
			all += fmt.Sprintf("%s %s, ", u.(obj)["name"], u.(obj)["state"])
		}
		return all
	}
	if got := names(p); got != "waiting waiting, too deep failed, virus infected, " {
		t.Error(got)
	}
	if got := names(p.colleague("b")) + names(other); got != "" {
		t.Errorf("others see %s", got)
	}
	s.db.Exec(t, `UPDATE uploads SET created_at = now() - interval '8 days'`)
	if got := names(p); got != "" {
		t.Error(got)
	}
}

// Every endpoint, called with IDs of somebody else.
func TestNobodyReachesFilesOfOthers(t *testing.T) {
	s := start(t)
	owner, stranger := s.tenant("acme"), s.tenant("other")
	colleague := owner.colleague("colleague")
	// The colleague may upload too, so only the ownership can stop them.
	s.db.Exec(t, `INSERT INTO role_grants (id, tenant_id, role_id, user_id) VALUES ($1, $2, $2, $1)`, colleague.id.String(), owner.tenant.String())
	open := owner.want("201", owner.announce("k", "open.txt", 6))["id"].(string)
	done := owner.upload("secret.txt", "secret")
	s.run(s.worker(quick))
	_, _, file := owner.look(done)

	for _, route := range s.service.Routes() {
		method, pattern, _ := strings.Cut(strings.Replace(route.Pattern, "/api/v1", "", 1), " ")
		for _, id := range []string{open, done, file} {
			path := strings.ReplaceAll(pattern, "{id}", id)
			for who, p := range map[string]person{"colleague": colleague, "stranger": stranger} {
				if w := p.send(p.request(method, path, strings.NewReader("secret"), "Content-Type", "application/json")); strings.Contains(pattern, "{") && w.Code != 404 {
					t.Errorf("%s: %s %s: %d %s", who, method, pattern, w.Code, w.Body)
				}
			}
			for who, p := range map[string]person{"nobody": {s, owner.tenant, owner.slug, uuid.NewV4()}, "stranger here": {s, owner.tenant, owner.slug, stranger.id}} {
				if w := p.send(p.request(method, path, nil)); w.Code != 401 {
					t.Errorf("%s: %s %s: %d", who, method, pattern, w.Code)
				}
			}
		}
	}
	if state, _, _ := owner.look(open); state != "waiting" {
		t.Errorf("somebody else changed the upload: %s", state)
	}
}

func TestMalwareNeverReachesStorage(t *testing.T) {
	s := start(t)
	p, w := s.tenant("acme"), s.worker(quick)
	bad, deep, locked := p.upload("bad.exe", "a virus"), p.upload("deep.zip", "too deep"), p.upload("locked.zip", "needs a password")
	s.run(w)
	if state, reason, file := p.look(bad); state != "infected" || reason != "Test.Virus" || file != "" {
		t.Errorf("malware: %s %s %s", state, reason, file)
	}
	if state, reason, file := p.look(deep); state != "failed" || reason != "CANNOT_BE_CHECKED" || file != "" {
		t.Errorf("unchecked: %s %s %s", state, reason, file)
	}
	if state, reason, file := p.look(locked); state != "failed" || reason != "HAS_PASSWORD" || file != "" {
		t.Errorf("with a password: %s %s %s", state, reason, file)
	}
	if len(s.oc.Files)+len(s.oc.Trash) != 0 {
		t.Errorf("it reached the storage: %v %v", s.oc.Files, s.oc.Trash)
	}
	// The infected file stays locked for 30 days, the others are gone.
	w.Clean(t.Context())
	if len(s.staging.content) != 1 {
		t.Errorf("staging: %v", s.staging.content)
	}
	s.db.Exec(t, `UPDATE uploads SET updated_at = now() - interval '31 days'`)
	w.Clean(t.Context())
	if len(s.staging.content) != 0 || s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action = 'upload.quarantine_ended'`) != 1 {
		t.Errorf("after 31 days: %v", s.staging.content)
	}
	if n := s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action IN ('upload.infected', 'upload.unchecked')`); n != 3 {
		t.Errorf("%d audit entries", n)
	}
}

func TestNoFalseSuccess(t *testing.T) {
	is := func(method string, status int) func(*http.Request) int {
		return func(r *http.Request) int {
			if r.Method == method && !strings.Contains(r.URL.Path, "graph") {
				return status
			}
			return 0
		}
	}
	for name, breakIt := range map[string]func(*system) (repair func()){
		"scanner down": func(s *system) func() {
			works := s.scan
			s.scan = func(string) (clamav.Verdict, error) { return clamav.Verdict{}, errors.New("no connection") }
			return func() { s.scan = works }
		},
		"file crashes the worker": func(s *system) func() {
			works := s.scan
			s.scan = func(string) (clamav.Verdict, error) { panic("bug") }
			return func() { s.scan = works }
		},
		"staging damaged": func(s *system) func() {
			for key, content := range s.staging.content {
				s.staging.content[key] = "somethinq" // same size
				return func() { s.staging.content[key] = content }
			}
			return nil
		},
		"login refused":   func(s *system) func() { s.kc.Fail = "/token"; return func() { s.kc.Fail = "" } },
		"folder refused":  func(s *system) func() { s.oc.Fail = is("MKCOL", 500); return func() { s.oc.Fail = nil } },
		"upload refused":  func(s *system) func() { s.oc.Fail = is("PUT", 507); return func() { s.oc.Fail = nil } },
		"answer lost":     func(s *system) func() { s.oc.Lose = is("PUT", 502); return func() { s.oc.Lose = nil } },
		"never readable":  func(s *system) func() { s.oc.Fail = is("GET", 425); return func() { s.oc.Fail = nil } },
		"reading fails":   func(s *system) func() { s.oc.Fail = is("GET", 500); return func() { s.oc.Fail = nil } },
		"file disappears": func(s *system) func() { s.oc.Fail = is("GET", 404); return func() { s.oc.Fail = nil } },
		"content replaced": func(s *system) func() {
			s.oc.Fail = func(*http.Request) int {
				for id := range s.oc.Files {
					s.oc.Files[id] = "somethinq"
				}
				return 0
			}
			return func() { s.oc.Fail = nil }
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := start(t)
			p, w := s.tenant("acme"), s.worker(quick)
			id := p.upload("a.txt", "something")
			repair := breakIt(s)
			for range 2 {
				s.due()
				if n := s.run(w); n != 1 {
					t.Fatalf("%d tries", n)
				}
				if state, _, file := p.look(id); state != "checking" || file != "" {
					t.Fatalf("state %s, file %s", state, file)
				}
			}
			if n := s.db.Count(t, `SELECT count(*) FROM files`); n != 0 || len(s.staging.content) != 1 {
				t.Fatalf("%d files, %d in staging", n, len(s.staging.content))
			}
			if name == "staging damaged" && len(s.oc.Files) != 0 {
				t.Error("a damaged file was sent to the storage")
			}
			repair()
			s.due()
			s.run(w)
			state, _, file := p.look(id)
			if state != "stored" {
				t.Fatalf("after the repair: %s", state)
			}
			if got := p.load(file).Body.String(); got != "something" {
				t.Errorf("content %q", got)
			}
			// What the failed tries left behind goes to the trash, the good file stays.
			w.Clean(t.Context())
			if len(s.oc.Files) != 1 || s.db.Count(t, `SELECT count(*) FROM storage_attempts WHERE outcome IN ('open', 'removing')`) != 0 {
				t.Errorf("leftovers: %v", s.oc.Files)
			}
			if got := p.load(file).Body.String(); got != "something" {
				t.Errorf("content after cleaning %q", got)
			}
		})
	}
}

func TestGivesUpAfterAWeekAndKeepsLeftoversOnTheList(t *testing.T) {
	s := start(t)
	p, w := s.tenant("acme"), s.worker(quick)
	id := p.upload("a.txt", "something")
	s.oc.Fail = func(r *http.Request) int {
		if r.Method == "GET" || r.Method == "DELETE" { // stuck for good
			return 425
		}
		return 0
	}
	s.db.Exec(t, `UPDATE uploads SET received_at = now() - interval '8 days'`)
	s.run(w)
	if state, reason, _ := p.look(id); state != "failed" || reason != "STORAGE_UNAVAILABLE" {
		t.Errorf("%s %s", state, reason)
	}
	w.Clean(t.Context())
	if len(s.staging.content) != 0 {
		t.Error("the failed upload stays in staging")
	}
	if n := s.db.Count(t, `SELECT count(*) FROM storage_attempts WHERE outcome = 'removing' AND tries = 1 AND next_try_at > now()`); n != 1 {
		t.Error("the stuck file is not on the list")
	}
}

// OpenCloud needs a moment until a new file can be read. That is no failure.
func TestWaitsUntilTheFileIsReadable(t *testing.T) {
	s := start(t)
	p, asked := s.tenant("acme"), 0
	id := p.upload("a.txt", "something")
	s.oc.Fail = func(r *http.Request) int {
		if r.Method == "GET" {
			if asked++; asked < 3 {
				return 425
			}
		}
		return 0
	}
	s.run(s.worker(quick))
	if state, _, _ := p.look(id); state != "stored" || s.db.Count(t, `SELECT count(*) FROM storage_attempts`) != 1 {
		t.Errorf("state %s after %d questions", state, asked)
	}
}

// A worker loses its claim, for example because its computer was asleep, and continues later.
func TestUploadsOfASuspendedTenantAreNotLost(t *testing.T) {
	s := start(t)
	ada := s.tenant("acme")
	id := ada.upload("a.txt", "sent just before the suspension")
	s.db.Exec(t, `UPDATE tenants SET status = 'suspended'`)
	s.run(s.worker(quick))
	if got := s.db.Count(t, `SELECT count(*) FROM uploads WHERE id = $1 AND state = 'stored' AND file_id IS NOT NULL`, id); got != 1 {
		t.Error("the upload was not stored")
	}
}

func TestTwoWorkersNeverRegisterTheSameUpload(t *testing.T) {
	s := start(t)
	p := s.tenant("acme")
	id := p.upload("a.txt", "something")
	slow, fast, first := s.worker(quick), s.worker(quick), true
	s.scan = func(string) (clamav.Verdict, error) {
		if first {
			first = false
			s.db.Exec(t, `UPDATE uploads SET lease_until = now() - interval '1 second'`)
			before := maps.Clone(s.staging.content)
			if n := s.run(fast); n != 1 {
				t.Errorf("the second worker found %d uploads", n)
			}
			s.staging.content = before // the slow one still finds everything it needs
		}
		return clamav.Verdict{}, nil
	}
	s.run(slow)
	state, _, file := p.look(id)
	if n := s.db.Count(t, `SELECT count(*) FROM files`); state != "stored" || n != 1 {
		t.Fatalf("%s, %d files", state, n)
	}
	slow.Clean(t.Context())
	if got := p.load(file).Body.String(); got != "something" || len(s.oc.Files) != 1 {
		t.Errorf("%q, %d files in storage", got, len(s.oc.Files))
	}
}

// The cleaner gives a file up while a slow worker is about to register it.
func TestFileIsEitherRegisteredOrRemoved(t *testing.T) {
	s := start(t)
	p, w := s.tenant("acme"), s.worker(quick)
	id := p.upload("a.txt", "something")
	given := false
	s.oc.Fail = func(r *http.Request) int {
		if r.Method == "GET" && !given {
			given = true
			s.db.Exec(t, `UPDATE storage_attempts SET outcome = 'removing'`)
		}
		return 0
	}
	s.run(w)
	if state, _, file := p.look(id); state != "checking" || file != "" || s.db.Count(t, `SELECT count(*) FROM files`) != 0 {
		t.Fatalf("a file that will be removed was registered: %s", state)
	}
	w.Clean(t.Context())
	s.due()
	s.run(w)
	w.Clean(t.Context())
	_, _, file := p.look(id)
	if got := p.load(file).Body.String(); got != "something" || len(s.oc.Files) != 1 {
		t.Errorf("%q, %d files in storage", got, len(s.oc.Files))
	}
}

func TestWorkersShareTheWork(t *testing.T) {
	s := start(t)
	tenants := []person{s.tenant("a"), s.tenant("b"), s.tenant("c")}
	content := map[string]string{}
	owner := map[string]person{}
	for i := range 30 {
		p := tenants[min(i/10, 2)]
		c := fmt.Sprintf("content %d of %s", i, p.slug)
		id := p.upload("a.txt", c)
		content[id], owner[id] = c, p
	}
	// The first tenant came first, but it does not block the others.
	db := s.db.As(t, "dms_worker", 2)
	seen := map[uuid.UUID]int{}
	for range 7 {
		tenant, _, err := db.ClaimUpload(t.Context(), uuid.NewV4(), time.Minute, 2)
		if err == nil {
			seen[tenant]++
		}
	}
	if len(seen) != 3 || seen[tenants[0].tenant] != 2 {
		t.Errorf("claims by tenant: %v", seen)
	}
	s.db.Exec(t, `UPDATE uploads SET lease = NULL, lease_until = NULL`)

	ctx, stop := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	for range 2 {
		times := quick
		times.FirstWait = 20 * time.Millisecond
		w := s.worker(times) // removes "leftovers" of running tries, which must do no harm
		wg.Go(func() { w.Run(ctx, 4) })
	}
	for end := time.Now().Add(20 * time.Second); s.db.Count(t, `SELECT count(*) FROM uploads WHERE state = 'stored'`) < 30 && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	stop()
	wg.Wait()
	for id, p := range owner {
		state, _, file := p.look(id)
		if state != "stored" || p.load(file).Body.String() != content[id] {
			t.Errorf("%s: %s", id, state)
		}
	}
	if n := s.db.Count(t, `SELECT count(*) FROM storage_attempts WHERE outcome = 'used'`); n != 30 {
		t.Errorf("%d good tries for 30 files", n)
	}
}

func TestStoppedWorkerGivesItsWorkBack(t *testing.T) {
	s := start(t)
	p := s.tenant("acme")
	id := p.upload("a.txt", "something")
	ctx, stop := context.WithCancel(t.Context())
	s.scan = func(string) (clamav.Verdict, error) { stop(); return clamav.Verdict{}, ctx.Err() }
	if found, err := s.worker(quick).Next(ctx, 2); !found || err != nil {
		t.Fatalf("%v %v", found, err)
	}
	s.scan = func(string) (clamav.Verdict, error) { return clamav.Verdict{}, nil }
	if n := s.run(s.worker(quick)); n != 1 {
		t.Errorf("another worker found %d uploads at once", n)
	}
	if state, _, _ := p.look(id); state != "stored" || s.db.Count(t, `SELECT attempts FROM uploads`) != 0 {
		t.Errorf("state %s", state)
	}
}

func TestSweepKeepsWhatIsNeeded(t *testing.T) {
	s := start(t)
	p, w := s.tenant("acme"), s.worker(quick)
	id := p.upload("a.txt", "something")
	orphan := p.tenant.String() + "/" + uuid.NewV7().String() + "/x"
	page := "pages/" + p.tenant.String() + "/" + uuid.NewV7().String() + "/1" // not for this one to judge
	s.staging.content[orphan], s.staging.content["unknown"], s.staging.content[page] = "x", "x", "x"
	if err := w.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, there := s.staging.content[orphan]; there || len(s.staging.content) != 3 {
		t.Errorf("staging: %v", s.staging.content)
	}
	s.run(w)
	if state, _, _ := p.look(id); state != "stored" {
		t.Errorf("state %s", state)
	}
}

// Over a real connection, because a broken download shows only there.
func TestChangedFileNeverArrivesCompletely(t *testing.T) {
	s := start(t)
	p := s.tenant("acme")
	original := strings.Repeat("original ", 50_000)
	id := p.upload("a.txt", original)
	s.run(s.worker(quick))
	_, _, file := p.look(id)
	server := httptest.NewServer(s.api)
	defer server.Close()
	load := func() (int, string, error) {
		r := p.request("GET", "/files/"+file+"/content", nil)
		host := r.Host
		r.URL, _ = url.Parse(server.URL + r.URL.Path)
		r.RequestURI, r.Host = "", host
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b), err
	}
	if code, got, err := load(); code != 200 || got != original || err != nil {
		t.Fatalf("%d, %d bytes, %v", code, len(got), err)
	}
	for ext, content := range s.oc.Files {
		s.oc.Files[ext] = content[:len(content)-1] + "X" // same size
	}
	if _, got, err := load(); err == nil {
		t.Errorf("a changed file arrived: %d bytes", len(got))
	}
	s.oc.Files = map[string]string{}
	if code, _, _ := load(); code != 503 {
		t.Errorf("missing file: %d", code)
	}
}
