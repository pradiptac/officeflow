package documents_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/files"
	"github.com/pradiptac/officeflow/services/dms/internal/pages"
	"github.com/pradiptac/officeflow/services/dms/internal/pages/render"
	"github.com/pradiptac/officeflow/services/dms/internal/pages/render/pdftest"
	"github.com/pradiptac/officeflow/services/dms/internal/staging"
)

// shelf holds pictures of pages in memory.
type shelf struct {
	mu       sync.Mutex
	pictures map[string]string
	put      func(key string) error // or nil
	fail     error
	fresh    string // the key of a picture that was stored just now; the others are older
}

func (s *shelf) Put(_ context.Context, key string, r io.Reader, size int64) error {
	b, _ := io.ReadAll(r)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.put != nil {
		if err := s.put(key); err != nil {
			return err
		}
	}
	if int64(len(b)) != size {
		return errors.New("another size")
	}
	s.pictures[key] = string(b)
	return s.fail
}

func (s *shelf) Open(_ context.Context, key string) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.pictures[key]
	if s.fail != nil {
		return nil, s.fail
	}
	if !ok {
		return nil, staging.ErrNotFound
	}
	return io.NopCloser(strings.NewReader(p)), nil
}

func (s *shelf) Remove(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail == nil {
		delete(s.pictures, key)
	}
	return s.fail
}

func (s *shelf) Each(_ context.Context, prefix string, visit func(string, time.Time) error) error {
	s.mu.Lock()
	keys := slices.Collect(maps.Keys(s.pictures))
	s.mu.Unlock()
	for _, key := range keys {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		stored := time.Now().Add(-2 * time.Hour)
		if key == s.fresh {
			stored = time.Now()
		}
		if err := visit(key, stored); err != nil {
			return err
		}
	}
	return nil
}

var fastPages = render.Times{Lease: time.Minute, Fetch: 20 * time.Second, Page: 20 * time.Second, Idle: 5 * time.Millisecond, Away: 20 * time.Millisecond, Again: time.Minute}

func (s *system) drawer() *render.Worker {
	return render.NewWorker(s.db.As(s.t, "dms_worker", 4), files.NewPlatforms(s.realms, s.keys), s.shelf, fastPages, 1, slog.New(slog.DiscardHandler))
}

// drawAll works until there is nothing to do.
func (s *system) drawAll(w *render.Worker) {
	s.t.Helper()
	for {
		if tenant, err := w.Next(s.t.Context(), uuid.UUID{}); err != nil {
			s.t.Fatal(err)
		} else if (tenant == uuid.UUID{}) {
			return
		}
	}
}

// pdf registers a document with real pages. version adds one to a document.
func (p person) pdf(title string, department *uuid.UUID, classification string, content []byte) string {
	p.t.Helper()
	id, _ := registered(p.want("201", "POST", "/documents", obj{"upload_id": p.file(string(content)), "title": title, "department_id": department, "classification": classification}))
	return id
}

func (p person) version(document string, content []byte) {
	p.t.Helper()
	p.want("201", "POST", "/documents/"+document+"/versions", obj{"upload_id": p.file(string(content))})
}

// pages is the state in short: state ready/pages problem.
func short(out obj) string {
	return strings.TrimSpace(fmt.Sprintf("%v %v/%v %v", out["state"], out["ready"], out["pages"], out["problem"]))
}

func (s *system) fileOf(document string, version int) string {
	return s.one(`SELECT file_id FROM document_versions WHERE document_id = $1 AND number = $2`, document, version)
}

// marked tells whether a picture is the stored page with that name on it.
func (t *tenant) marked(picture, file string, page int, who string) bool {
	t.shelf.mu.Lock()
	stored := t.shelf.pictures[pages.Key(t.id, uuid.MustParse(file), page)]
	t.shelf.mu.Unlock()
	for _, when := range []time.Time{time.Now(), time.Now().Add(-time.Minute)} {
		if want, err := pages.Mark([]byte(stored), who, when); err == nil && string(want) == picture {
			return true
		}
	}
	return false
}

func TestReadingWithoutDownload(t *testing.T) {
	s := start(t)
	a, other := s.tenant("acme"), s.tenant("other")
	owner, ben, stranger := a.person("Olga"), a.person("Ben"), a.person("Sam")
	a.grant(a.role("documents.create"), owner, nil, "allow")
	id := owner.pdf("Offer", nil, "confidential", pdftest.Document(pdftest.Red, pdftest.Green, pdftest.Blue))
	owner.version(id, pdftest.Document(pdftest.Green))
	path := "/documents/" + id
	first, second := path+"/versions/1/pages", path+"/versions/2/pages"
	ben.want("404", "GET", first, nil)
	owner.want("400", "POST", path+"/shares", obj{"user_id": ben.id, "can_edit": true, "can_download": false})
	owner.want("204", "POST", path+"/shares", obj{"user_id": ben.id, "can_download": false})
	if share := owner.want("200", "GET", path+"/shares", nil)["shares"].([]any)[0].(obj); share["can_download"] != false || share["can_edit"] != false {
		t.Errorf("share: %v", share)
	}

	for p, want := range map[person]bool{owner: true, ben: false} {
		d := p.want("200", "GET", path, nil)
		if d["can_download"] != want || d["version"].(obj)["pages"] != true {
			t.Errorf("%v", d)
		}
	}
	if list := ben.want("200", "GET", "/documents", nil)["documents"].([]any); len(list) != 1 || list[0].(obj)["can_download"] != false {
		t.Errorf("list: %v", list)
	}
	for _, way := range []string{"/content", "/versions/1/content", "/versions/2/content", "/versions/1/preview", "/versions/2/preview"} {
		ben.want("403 DOWNLOAD_NOT_ALLOWED", "GET", path+way, nil)
		owner.want("200", "GET", path+way, nil)
	}

	ben.want("409 PAGE_NOT_READY", "GET", first+"/1", nil)
	if got := short(ben.want("200", "GET", first, nil)); got != "waiting 0/<nil>" {
		t.Error(got)
	}
	ben.want("409 PAGE_NOT_READY", "GET", first+"/1", nil)
	w := s.drawer()
	s.drawAll(w)
	if got := short(ben.want("200", "GET", first, nil)); got != "ready 3/3" {
		t.Error(got)
	}
	file := s.fileOf(id, 1)
	for page := range 3 {
		r := ben.send("GET", fmt.Sprintf("%s/%d", first, page+1), nil)
		if h := r.Header(); r.Code != 200 || h.Get("Content-Type") != "image/jpeg" || h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%d %v", r.Code, h)
		}
		if !a.marked(r.Body.String(), file, page+1, "Ben@acme.example") {
			t.Errorf("page %d does not have the name of Ben on it", page+1)
		}
	}
	for _, page := range []string{"0", "4", "-1", "x", "1x", "99999999999999999999"} {
		ben.want("404", "GET", first+"/"+page, nil)
	}
	ben.want("404", "GET", path+"/versions/3/pages", nil)
	ben.want("409 PAGE_NOT_READY", "GET", second+"/1", nil) // the other version is another file

	// One entry for all pages, and a new one after an hour, for another version and another person.
	read := func() string {
		return s.one(`SELECT coalesce(string_agg(split_part(u.email, '@', 1) || ' ' || (l.details->>'version'), ', ' ORDER BY l.id), '') FROM audit_logs l JOIN users u ON u.id = l.actor_user_id
			WHERE l.action = 'document.read' AND l.resource_id = $1 AND l.outcome = 'success'`, id)
	}
	if got := read(); got != "Ben 1" {
		t.Errorf("audit: %s", got)
	}
	ben.want("200", "GET", second, nil)
	s.drawAll(w)
	ben.want("200", "GET", second+"/1", nil)
	owner.want("200", "GET", first+"/1", nil)
	s.db.Exec(t, `UPDATE file_page_views SET noted_at = now() - interval '61 minutes' WHERE viewer = $1 AND file_id = $2`, ben.id.String(), file)
	ben.want("200", "GET", first+"/2", nil)
	ben.want("200", "GET", first+"/3", nil)
	if got := read(); got != "Ben 1, Ben 2, Olga 1, Ben 1" {
		t.Errorf("audit: %s", got)
	}

	stranger.want("404", "GET", first, nil)
	stranger.want("404", "GET", first+"/1", nil)
	other.admin.want("404", "GET", first, nil)
	other.admin.want("404", "GET", first+"/1", nil)
	owner.want("204", "DELETE", path, nil)
	owner.want("409 DOCUMENT_IN_TRASH", "GET", first, nil)
	owner.want("409 DOCUMENT_IN_TRASH", "GET", first+"/1", nil)
	ben.want("404", "GET", first+"/1", nil)
	owner.want("204", "POST", path+"/restore", nil)
	ben.want("200", "GET", first+"/1", nil)
	owner.want("204", "DELETE", path+"/shares/"+owner.want("200", "GET", path+"/shares", nil)["shares"].([]any)[0].(obj)["id"].(string), nil)
	ben.want("404", "GET", first+"/1", nil)
}

// Somebody who has another way to a document is not limited by a share for reading.
func TestWhoMayDownload(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	finance := a.department("Finance", "FIN", nil)
	owner := a.person("Olga")
	a.grant(a.role("documents.create"), owner, nil, "allow")
	reader := a.role("documents.view")
	id := owner.pdf("Offer", finance, "internal", pdftest.Document(pdftest.Red))
	path := "/documents/" + id
	only := func(with obj) {
		t.Helper()
		with["can_download"] = false
		owner.want("204", "POST", path+"/shares", with)
	}
	for name, test := range map[string]struct {
		more func(p person)
		want string // download, look or nothing
	}{
		"only the share":           {func(person) {}, "look"},
		"a member":                 {func(p person) { a.join(p, finance, false) }, "download"},
		"a role":                   {func(p person) { a.grant(reader, p, nil, "allow") }, "download"},
		"a role in the department": {func(p person) { a.grant(reader, p, finance, "allow") }, "download"},
		"a role that denies":       {func(p person) { a.grant(reader, p, finance, "deny") }, "nothing"},
		"a share of a group":       {func(p person) { owner.want("204", "POST", path+"/shares", obj{"group_id": a.group(p)}) }, "download"},
		"the same of a group":      {func(p person) { only(obj{"group_id": a.group(p)}) }, "look"},
		"a share of a group for editing": {func(p person) {
			owner.want("204", "POST", path+"/shares", obj{"group_id": a.group(p), "can_edit": true})
		}, "download"},
		"an ended share of a group": {func(p person) {
			group := a.group(p)
			owner.want("204", "POST", path+"/shares", obj{"group_id": group})
			s.db.Exec(t, `UPDATE document_shares SET expires_at = now() - interval '1 second' WHERE group_id = $1`, group)
		}, "look"},
		"shared again with download": {func(p person) { owner.want("204", "POST", path+"/shares", obj{"user_id": p.id}) }, "download"},
		"a role to edit":             {func(p person) { a.grant(a.role("documents.edit"), p, nil, "allow") }, "download"},
		"a role to manage":           {func(p person) { a.grant(a.role("documents.manage"), p, nil, "allow") }, "download"},
	} {
		p := a.person(strings.ReplaceAll(name, " ", "-"))
		only(obj{"user_id": p.id})
		test.more(p)
		switch test.want {
		case "nothing":
			p.want("404", "GET", path, nil)
			p.want("404", "GET", path+"/versions/1/pages", nil)
			continue
		case "look":
			p.want("403 DOWNLOAD_NOT_ALLOWED", "GET", path+"/content", nil)
		case "download":
			p.want("200", "GET", path+"/content", nil)
		}
		if d := p.want("200", "GET", path, nil); d["can_download"] != (test.want == "download") {
			t.Errorf("%s: %v", name, d["can_download"])
		}
		p.want("200", "GET", path+"/versions/1/pages", nil)
	}
	owner.want("400", "POST", path+"/shares", obj{"user_id": a.admin.id, "can_edit": true, "can_download": false})
	if share := s.one(`SELECT details->>'can_download' FROM audit_logs WHERE action = 'document.shared' ORDER BY id LIMIT 1`); share != "false" {
		t.Errorf("audit: %s", share)
	}
}

func TestDrawingPages(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	owner := a.person("Olga")
	a.grant(a.role("documents.create"), owner, nil, "allow")
	w := s.drawer()
	three := pdftest.Document(pdftest.Red, pdftest.Green, pdftest.Blue)
	ask := func(id string) string {
		t.Helper()
		return short(owner.want("200", "GET", "/documents/"+id+"/versions/1/pages", nil))
	}
	drawn := func(id string) string { t.Helper(); _ = ask(id); s.drawAll(w); return ask(id) }
	due := func() {
		s.db.Exec(t, `UPDATE file_pages SET next_try_at = now(), lease_until = now() - interval '1 second'`)
	}
	row := func(id string) string {
		return s.one(`SELECT concat_ws(' ', state, ready, attempts, CASE WHEN lease IS NOT NULL THEN 'leased' END) FROM file_pages WHERE file_id = $1`, s.fileOf(id, 1))
	}

	t.Run("goes on where it stopped", func(t *testing.T) {
		id := owner.pdf("Stops", nil, "internal", three)
		_ = ask(id)
		var stored []string
		s.shelf.put = func(key string) error {
			stored = append(stored, key[len(key)-1:])
			if len(stored) == 2 {
				return errors.New("no space")
			}
			return nil
		}
		if _, err := w.Next(t.Context(), uuid.UUID{}); err == nil {
			t.Error("a full storage is no problem of the file, so the worker must wait")
		}
		if got := row(id); got != "waiting 1 0" {
			t.Error(got)
		}
		if got := ask(id); got != "waiting 1/3" {
			t.Error(got)
		}
		owner.want("200", "GET", "/documents/"+id+"/versions/1/pages/1", nil) // while others are not there
		owner.want("409 PAGE_NOT_READY", "GET", "/documents/"+id+"/versions/1/pages/2", nil)
		due()
		s.drawAll(w)
		s.shelf.put = nil
		if got := ask(id); got != "ready 3/3" || strings.Join(stored, "") != "1223" {
			t.Errorf("%s, stored %v", got, stored)
		}
	})
	t.Run("many pages", func(t *testing.T) {
		id := owner.pdf("Book", nil, "internal", pdftest.Document(slices.Repeat([]string{""}, 1003)...))
		_ = ask(id)
		s.db.Exec(t, `UPDATE file_pages SET pages = 1003, ready = 999 WHERE file_id = $1`, s.fileOf(id, 1))
		s.drawAll(w)
		out := owner.want("200", "GET", "/documents/"+id+"/versions/1/pages", nil)
		if short(out) != "ready 1000/1003" || out["incomplete"] != true {
			t.Errorf("%v", out)
		}
		owner.want("404", "GET", "/documents/"+id+"/versions/1/pages/1001", nil)
	})
	t.Run("files that cannot be drawn", func(t *testing.T) {
		broken := owner.pdf("Broken", nil, "internal", []byte("no PDF"))
		if got := drawn(broken); got != "failed 0/<nil> CANNOT_BE_READ" {
			t.Error(got)
		}
		large := owner.pdf("Large", nil, "internal", []byte("large"))
		s.db.Exec(t, `UPDATE files SET size = 100 * 1024 * 1024 + 1 WHERE id = $1`, s.fileOf(large, 1))
		if got := drawn(large); got != "failed 0/<nil> TOO_LARGE" {
			t.Error(got)
		}
		text := owner.pdf("Text", nil, "internal", []byte("text"))
		s.db.Exec(t, `UPDATE files SET media_type = 'text/plain; charset=utf-8' WHERE id = $1`, s.fileOf(text, 1))
		for _, more := range []string{"", "/1"} {
			owner.want("415 NO_PAGES", "GET", "/documents/"+text+"/versions/1/pages"+more, nil)
		}
		if owner.want("200", "GET", "/documents/"+text, nil)["version"].(obj)["pages"] != false {
			t.Error("a text has no pages")
		}
	})
	t.Run("a file that stops the drawing", func(t *testing.T) {
		times := fastPages
		times.Page = 200 * time.Millisecond
		short := render.NewWorker(s.db.As(t, "dms_worker", 2), files.NewPlatforms(s.realms, s.keys), s.shelf, times, 1, slog.New(slog.DiscardHandler))
		id := owner.pdf("Bomb", nil, "internal", pdftest.Bomb())
		_ = ask(id)
		for _, want := range []string{"waiting 0 1", "waiting 0 2", "failed 0 3"} {
			due()
			if _, err := short.Next(t.Context(), uuid.UUID{}); err != nil {
				t.Error(err)
			}
			if got := row(id); got != want {
				t.Errorf("%s instead of %s", got, want)
			}
		}
		if got := ask(id); got != "failed 0/1 DRAWING_STOPPED" {
			t.Error(got)
		}
		s.db.Exec(t, `UPDATE file_pages SET finished_at = now() - interval '61 minutes'`)
		if got := ask(id); got != "waiting 0/1" {
			t.Errorf("after an hour: %s", got)
		}
		s.db.Exec(t, `UPDATE file_pages SET attempts = 3`) // the worker itself went down three times
		s.drawAll(w)
		if got := row(id); got != "failed 0 4" {
			t.Error(got)
		}
	})
	t.Run("a file that does not arrive", func(t *testing.T) {
		id := owner.pdf("Changed", nil, "internal", three)
		key := "space$acme!" + s.fileOf(id, 1)
		s.oc.Files[key] = strings.Replace(string(three), "1 0 0 rg", "0 0 0 rg", 1)
		if got := drawn(id); got != "waiting 0/<nil>" || row(id) != "waiting 0 0" {
			t.Errorf("%s, %s", got, row(id))
		}
		s.oc.Files[key] = string(three)
		due()
		if got := drawn(id); got != "ready 3/3" {
			t.Error(got)
		}
	})
	t.Run("pictures that are gone", func(t *testing.T) {
		id := owner.pdf("Gone", nil, "internal", three)
		_ = drawn(id)
		page := "/documents/" + id + "/versions/1/pages/2"
		s.shelf.fail = errors.New("away")
		owner.want("503 FILE_UNAVAILABLE", "GET", page, nil)
		s.shelf.fail = nil
		if got := row(id); got != "ready 3 0" {
			t.Error(got)
		}
		_ = s.shelf.Remove(t.Context(), pages.Key(a.id, uuid.MustParse(s.fileOf(id, 1)), 2))
		owner.want("409 PAGE_NOT_READY", "GET", page, nil)
		if got := row(id); got != "waiting 0 0" {
			t.Error(got)
		}
		s.drawAll(w)
		owner.want("200", "GET", page, nil)
	})
	t.Run("two workers", func(t *testing.T) {
		first, second := owner.pdf("First", nil, "internal", three), owner.pdf("Second", nil, "internal", three)
		_, _ = ask(first), ask(second)
		s.db.Exec(t, `UPDATE file_pages SET attempts = 1, lease = gen_random_uuid(), lease_until = now() + interval '1 minute' WHERE file_id = $1`, s.fileOf(first, 1))
		s.drawAll(w)
		if a, b := row(first), row(second); a != "waiting 0 1 leased" || b != "ready 3 0" {
			t.Errorf("%s, %s", a, b)
		}
		s.db.Exec(t, `UPDATE file_pages SET lease_until = now() WHERE file_id = $1`, s.fileOf(first, 1)) // the other one is gone
		s.drawAll(w)
		if got := row(first); got != "ready 3 0" {
			t.Error(got)
		}
	})
	t.Run("another worker has taken over", func(t *testing.T) {
		id := owner.pdf("Lost", nil, "internal", three)
		_ = ask(id)
		s.shelf.put = func(string) error {
			s.db.Exec(t, `UPDATE file_pages SET lease = gen_random_uuid() WHERE file_id = $1`, s.fileOf(id, 1))
			return nil
		}
		if _, err := w.Next(t.Context(), uuid.UUID{}); err != nil {
			t.Error(err)
		}
		s.shelf.put = nil
		if got := row(id); got != "waiting 0 1 leased" {
			t.Error(got)
		}
		due()
		if got := drawn(id); got != "ready 3/3" {
			t.Error(got)
		}
	})
	t.Run("the program ends", func(t *testing.T) {
		id := owner.pdf("Ends", nil, "internal", three)
		_ = ask(id)
		ctx, cancel := context.WithCancel(t.Context())
		s.shelf.put = func(string) error { cancel(); return context.Canceled }
		done := make(chan struct{})
		go func() { defer close(done); s.drawer().Run(ctx) }()
		<-done
		s.shelf.put = nil
		if got := row(id); got != "waiting 0 0" {
			t.Error(got)
		}
		s.drawAll(w)
	})
}

func TestUnusedPagesAreRemoved(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	owner := a.person("Olga")
	a.grant(a.role("documents.create"), owner, nil, "allow")
	w := s.drawer()
	two := pdftest.Document(pdftest.Red, pdftest.Green)
	old, used := owner.pdf("Old", nil, "internal", two), owner.pdf("Used", nil, "internal", two)
	pagesOf := func(id string) string { return "/documents/" + id + "/versions/1/pages" }
	for _, id := range []string{old, used} {
		owner.want("200", "GET", pagesOf(id), nil)
	}
	s.drawAll(w)
	for _, id := range []string{old, used} {
		owner.want("200", "GET", pagesOf(id)+"/1", nil)
	}
	s.db.Exec(t, `UPDATE file_pages SET used_at = now() - interval '8 days'`)
	owner.want("200", "GET", pagesOf(used)+"/2", nil) // looking keeps them, also without asking first
	s.db.Exec(t, `UPDATE file_page_views SET noted_at = now() - interval '25 hours' WHERE file_id = $1`, s.fileOf(old, 1))
	s.shelf.fail = errors.New("away")
	w.Clean(t.Context())
	s.shelf.fail = nil
	// While they are being removed nobody gets them, and nobody learns about it.
	owner.want("409 PAGE_NOT_READY", "GET", pagesOf(old)+"/1", nil)
	if got := short(owner.want("200", "GET", pagesOf(old), nil)); got != "waiting 0/<nil>" {
		t.Error(got)
	}
	w.Clean(t.Context())
	if got := s.one(`SELECT string_agg(file_id::text, ' ') FROM file_pages`); got != s.fileOf(used, 1) || len(s.shelf.pictures) != 2 {
		t.Errorf("%s, %d pictures", got, len(s.shelf.pictures))
	}
	if got := s.one(`SELECT string_agg(file_id::text, ' ') FROM file_page_views`); got != s.fileOf(used, 1) {
		t.Errorf("views: %s", got)
	}
	if got := short(owner.want("200", "GET", pagesOf(old), nil)); got != "waiting 0/<nil>" { // from the beginning
		t.Error(got)
	}
	// Nobody removes them while they are drawn.
	s.db.Exec(t, `UPDATE file_pages SET used_at = now() - interval '8 days', lease = gen_random_uuid(), lease_until = now() + interval '1 minute' WHERE file_id = $1`, s.fileOf(old, 1))
	w.Clean(t.Context())
	if n := s.db.Count(t, `SELECT count(*) FROM file_pages WHERE state = 'removing'`); n != 0 {
		t.Error("removed while a worker draws them")
	}

	lost := pages.Key(a.id, uuid.NewV7(), 1)
	s.shelf.fresh = pages.Key(a.id, uuid.NewV7(), 1)
	for _, key := range []string{lost, s.shelf.fresh, "pages/strange", "pages/x/y/1", a.id.String() + "/upload"} {
		_ = s.shelf.Put(t.Context(), key, strings.NewReader("x"), 1)
	}
	if err := w.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	// A new picture can be of a file whose row is written at this moment.
	if _, there := s.shelf.pictures[lost]; there || s.shelf.pictures[s.shelf.fresh] == "" || len(s.shelf.pictures) != 6 {
		t.Errorf("after sweeping: %v", slices.Collect(maps.Keys(s.shelf.pictures)))
	}
}

func TestLinksForReading(t *testing.T) {
	s := start(t)
	a, other := s.tenant("acme"), s.tenant("other")
	owner := a.person("Olga")
	a.grant(a.role("documents.create", "documents.share_outside"), owner, nil, "allow")
	id := owner.pdf("Offer", nil, "internal", pdftest.Document(pdftest.Red, pdftest.Green))
	link, v := owner.link(id, obj{"can_download": false, "max_loads": 2})
	if l := owner.links(id)[0]; l["can_download"] != false {
		t.Errorf("%v", l)
	}
	if got := v.open(nil); got != "200" {
		t.Fatal(got)
	}
	_, out := answer(v.send("GET", "/visits/"+v.id, nil))
	if out["can_download"] != false || out["file"].(obj)["pages"] != true {
		t.Errorf("%v", out)
	}
	for _, way := range []string{"/content", "/preview"} {
		if got := v.load(way); got != "403 DOWNLOAD_NOT_ALLOWED" {
			t.Errorf("%s: %s", way, got)
		}
	}
	if n := owner.links(id)[0]["loads"]; n != 0.0 {
		t.Errorf("a refused download counts: %v", n)
	}
	ask := func(v *visitor) string {
		t.Helper()
		got, out := answer(v.send("GET", "/visits/"+v.id+"/pages", nil))
		if got != "200" {
			return got
		}
		return short(out)
	}
	if got := v.load("/pages/1"); got != "409 PAGE_NOT_READY" {
		t.Error(got)
	}
	if got := ask(v); got != "waiting 0/<nil>" {
		t.Error(got)
	}
	s.drawAll(s.drawer())
	if got := ask(v); got != "ready 2/2" || owner.links(id)[0]["loads"] != 0.0 {
		t.Errorf("%s, %v", got, owner.links(id)[0])
	}
	code := "Visit " + strings.ToUpper(v.id[len(v.id)-8:])
	for page := 1; page <= 2; page++ {
		if got := v.load(fmt.Sprint("/pages/", page)); !a.marked(got, s.fileOf(id, 1), page, code) {
			t.Errorf("page %d: %.60q", page, got)
		}
	}
	if got := v.load("/pages/3"); got != "404 NOT_FOUND" {
		t.Error(got)
	}
	log := owner.want("200", "GET", "/documents/"+id+"/external-links/"+link+"/visits", nil)["visits"].([]any)[0].(obj)
	if log["views"] != 1.0 || log["downloads"] != 0.0 || "Visit "+log["code"].(string) != code || owner.links(id)[0]["loads"] != 1.0 {
		t.Errorf("%v, %v", log, owner.links(id)[0])
	}
	if got := s.one(`SELECT count(*) || ' ' || max(details->>'visit_id') || ' ' || max(actor_kind) FROM audit_logs WHERE action = 'external_link.read' AND outcome = 'success'`); got != "1 "+v.id+" visitor" {
		t.Errorf("audit: %s", got)
	}

	// Reading on after an hour is a new entry, but still the same visitor.
	s.db.Exec(t, `UPDATE file_page_views SET noted_at = now() - interval '61 minutes'`)
	for range 2 {
		_ = v.load("/pages/1")
	}
	if got := s.one(`SELECT (SELECT count(*) FROM audit_logs WHERE action = 'external_link.read') || ' ' || (SELECT views FROM external_link_visits) || ' ' || (SELECT loads FROM external_links)`); got != "2 2 1" {
		t.Errorf("after an hour: %s", got)
	}

	// Nobody without the visit, and nobody of another organization.
	thief := *v
	thief.cookie = "x"
	abroad := *v
	abroad.tenant = other
	for name, x := range map[string]*visitor{"without the cookie": &thief, "elsewhere": &abroad} {
		if a, b := ask(x), x.load("/pages/1"); a != "401 VISIT_ENDED" || b != "401 VISIT_ENDED" {
			t.Errorf("%s: %s, %s", name, a, b)
		}
	}

	// Two more people opened it, but only one more may read it.
	second, third := &visitor{tenant: a, token: v.token}, &visitor{tenant: a, token: v.token}
	if a, b := second.open(nil), third.open(nil); a != "200" || b != "200" {
		t.Fatal(a, b)
	}
	if got := second.load("/pages/1"); !strings.HasPrefix(got, "\xff\xd8") {
		t.Errorf("%.60q", got)
	}
	for range 2 { // the refused look must not open the door for the next one
		if got := third.load("/pages/1"); got != "404 LINK_NOT_USABLE" {
			t.Errorf("%.60q", got)
		}
	}
	if got := v.load("/pages/2"); !strings.HasPrefix(got, "\xff\xd8") { // who has begun can read on
		t.Errorf("%.60q", got)
	}
	owner.want("204", "DELETE", "/documents/"+id+"/external-links/"+link, nil)
	if a, b := v.load("/pages/2"), ask(v); a != "404 LINK_NOT_USABLE" || b != "404 LINK_NOT_USABLE" {
		t.Errorf("after revoking: %.60q, %s", a, b)
	}

	// With download both ways are open.
	_, v = owner.link(id, nil)
	_ = v.open(nil)
	if _, out := answer(v.send("GET", "/visits/"+v.id, nil)); out["can_download"] != true || !strings.HasPrefix(v.load("/content"), "%PDF") || !strings.HasPrefix(v.load("/pages/1"), "\xff\xd8") {
		t.Errorf("%v", out)
	}

	// A link for reading makes no sense for a file without pages. After a new version it can happen.
	_, v = owner.link(id, obj{"can_download": false, "newest": true})
	_ = v.open(nil)
	owner.version(id, []byte("text"))
	s.db.Exec(t, `UPDATE files SET media_type = 'text/plain' WHERE id = $1`, s.fileOf(id, 2))
	if a, b, c := ask(v), v.load("/pages/1"), v.load("/content"); a != "415 NO_PAGES" || b != "415 NO_PAGES" || c != "403 DOWNLOAD_NOT_ALLOWED" {
		t.Error(a, b, c)
	}
	owner.want("400", "POST", "/documents/"+id+"/external-links", obj{"expires_at": in(time.Hour), "can_download": false})
	if got := s.one(`SELECT string_agg(coalesce(details->>'can_download', '-'), ' ' ORDER BY id) FROM audit_logs WHERE action = 'external_link.created'`); got != "false true false" {
		t.Errorf("audit: %s", got)
	}
}

// The confirmed address stands on the pages.
func TestPagesForAnEmailAddress(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	owner := a.person("Olga")
	a.grant(a.role("documents.create", "documents.share_outside"), owner, nil, "allow")
	id := owner.pdf("Offer", nil, "confidential", pdftest.Document(pdftest.Red))
	_, v := owner.link(id, obj{"can_download": false, "emails": []string{"vera@else.example"}})
	if got := v.open(nil); got != "200 email" {
		t.Fatal(got)
	}
	// The visit as it is after the right code; TestCodesForVisitors checks the codes.
	v.id, v.cookie = uuid.NewV7().String(), "secret"
	s.db.Exec(t, `INSERT INTO external_link_visits (id, tenant_id, link_id, token_hash, email, expires_at) SELECT $1, tenant_id, id, sha256('secret'), 'vera@else.example', now() + interval '1 hour' FROM external_links`, v.id)
	_ = v.load("/pages")
	s.drawAll(s.drawer())
	if got := v.load("/pages/1"); !a.marked(got, s.fileOf(id, 1), 1, "vera@else.example") {
		t.Errorf("%.60q", got)
	}
}
