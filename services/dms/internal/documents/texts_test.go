package documents_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/files"
	"github.com/pradiptac/officeflow/services/dms/internal/texts"
)

// reader imitates Tika. Usually the text of a file is its content.
type reader struct {
	*httptest.Server
	mu     sync.Mutex
	answer func(content, languages string) (int, string) // status and body, or 0 for the usual
	asked  []string
}

func newReader(t *testing.T) *reader {
	r := &reader{}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/version" {
			return
		}
		f, _, err := req.FormFile("file")
		if err != nil {
			w.WriteHeader(500)
			return
		}
		b, _ := io.ReadAll(f)
		content := string(b)
		r.mu.Lock()
		r.asked = append(r.asked, content)
		answer := r.answer
		r.mu.Unlock()
		status, body := 0, ""
		if answer != nil {
			status, body = answer(content, req.FormValue("config"))
		}
		if status == 0 {
			status, body = 200, tika(content, "")
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(r.Close)
	return r
}

func tika(content, more string) string {
	c, _ := json.Marshal(content)
	return `[{"tk:content": ` + string(c) + more + `}]`
}

func (r *reader) say(answer func(content, languages string) (int, string)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.answer = answer
}

func (s *system) texts(r *reader, times texts.Times) *texts.Worker {
	return texts.NewWorker(s.db.As(s.t, "dms_worker", 4), files.NewPlatforms(s.realms, s.keys), texts.NewReader(r.URL), times, slog.New(slog.DiscardHandler))
}

var quick = texts.Times{Lease: time.Minute, Attempt: 10 * time.Second, Idle: 5 * time.Millisecond, Away: 20 * time.Millisecond, Again: time.Minute}

// all reads until there is nothing to do.
func all(t *testing.T, w *texts.Worker) {
	t.Helper()
	for {
		if tenant, err := w.Next(t.Context(), uuid.UUID{}); err != nil {
			t.Fatal(err)
		} else if (tenant == uuid.UUID{}) {
			return
		}
	}
}

// snippets returns the places in the only result.
func (p person) snippets(words string) string {
	p.t.Helper()
	var out []string
	results, _ := p.results("?q=" + words)
	for _, r := range results {
		for _, s := range r["snippets"].([]any) {
			line := s.(obj)["in"].(string) + ":"
			for _, piece := range s.(obj)["pieces"].([]any) {
				if text := piece.(obj)["text"].(string); piece.(obj)["hit"] == true {
					line += "[" + text + "]"
				} else {
					line += text
				}
			}
			out = append(out, line)
		}
	}
	return strings.Join(out, "|")
}

// file adds an upload whose name says nothing about its content.
func (p person) file(content string) string {
	id := uuid.NewV7().String()
	p.store(id, content)
	p.db.Exec(p.t, `INSERT INTO uploads (id, tenant_id, user_id, idempotency_key, name, size, state, file_id) VALUES ($1, $2, $3, $1::uuid::text, 'file.pdf', 1, 'stored', $1)`, id, p.tenant.id.String(), p.id.String())
	return id
}

func (s *system) state(file string) string {
	return s.one(`SELECT concat_ws(' ', state, nullif(problem, ''), attempts, CASE WHEN incomplete THEN 'incomplete' END, CASE WHEN lease IS NOT NULL THEN 'leased' END) FROM file_texts WHERE file_id = $1`, file)
}

func (s *system) one(query string, args ...any) (out string) {
	s.t.Helper()
	if err := s.db.Owner.QueryRow(query, args...).Scan(&out); err != nil {
		s.t.Error(query, err)
	}
	return out
}

func TestTextOfVersions(t *testing.T) {
	s := start(t)
	a, b := s.tenant("acme"), s.tenant("other")
	clerk := a.person("clerk")
	r := newReader(t)
	w := s.texts(r, quick)
	add := func(p person, title, content string) (id, file string) {
		file = p.file(content)
		id, _ = registered(p.want("201", "POST", "/documents", obj{"upload_id": file, "title": title, "classification": "internal"}))
		return id, file
	}
	id, first := add(a.admin, "Contract", "The garden shall be watered daily.")
	add(b.admin, "Contract", "The garden belongs to somebody else.")
	s.index()
	if a.admin.q("garden") != "" || a.admin.q("contract") != "Contract" {
		t.Error("before the text is read")
	}
	all(t, w)
	s.index()
	if got := a.admin.snippets("garden+watered"); got != "content:The [garden] shall be [watered] daily." {
		t.Error(got)
	}
	if got := b.admin.snippets("garden"); got != "content:The [garden] belongs to somebody else." {
		t.Error(got)
	}
	if clerk.q("garden") != "" {
		t.Error("the text helps somebody without access to find it")
	}
	if a.admin.q("gard") != "Contract" || a.admin.q("contract watered") != "Contract" {
		t.Error("beginnings of words, or words of the title and the text together, do not find it")
	}

	// A new version shows nothing of the old text, not even before its own is read or in the index.
	second := a.admin.file("Now we have a forest.")
	a.admin.want("201", "POST", "/documents/"+id+"/versions", obj{"upload_id": second})
	if got := a.admin.snippets("garden"); got != "" {
		t.Error("the old text is shown before the index knows the new version:", got)
	}
	s.index()
	if a.admin.q("garden") != "" || a.admin.q("forest") != "" {
		t.Error("the old text is found, or the new one before it was read")
	}
	all(t, w)
	s.index()
	if a.admin.snippets("forest") != "content:Now we have a [forest]." || a.admin.q("garden") != "" {
		t.Error("the new text is not the one that is found")
	}
	if got := s.one(`SELECT text FROM file_texts WHERE file_id = $1`, first); got != "The garden shall be watered daily." {
		t.Error("the text of the first version changed:", got)
	}

	// Reading an old version again does not disturb the search.
	s.db.Exec(t, `UPDATE file_texts SET state = 'waiting' WHERE file_id = $1`, first)
	before := s.db.Count(t, `SELECT sum(wanted) FROM search_entries`)
	r.say(func(content, _ string) (int, string) { return 200, tika(content+" Again.", "") })
	all(t, w)
	if s.db.Count(t, `SELECT sum(wanted) FROM search_entries`) != before || !strings.HasSuffix(s.one(`SELECT text FROM file_texts WHERE file_id = $1`, first), "Again.") {
		t.Error("an old version was written to the index")
	}

	// Things that were said in the title count more than in a text.
	r.say(nil)
	add(a.admin, "Notes", "tulips tulips tulips tulips tulips tulips")
	add(a.admin, "Tulips", "nothing else")
	all(t, w)
	s.index()
	if got := a.admin.q("tulips"); got != "Tulips, Notes" {
		t.Error(got)
	}
	// Long texts are found to the end, and the snippet is short even without sentences or spaces.
	add(a.admin, "Long", strings.Repeat("and so on ", 90_000)+"until the pelican")
	add(a.admin, "Strange", "flamingo"+strings.Repeat("x", 5000))
	all(t, w)
	s.index()
	if got := a.admin.snippets("pelican"); !strings.HasSuffix(got, "until the [pelican]") || len(got) > 400 {
		t.Errorf("%.500s", got)
	}
	if got := a.admin.snippets("flamingo"); a.admin.q("flamingo") != "Strange" || len(got) > 1100 {
		t.Errorf("%s, %d characters", a.admin.q("flamingo"), len(got))
	}
}

func TestReadingDuringFailures(t *testing.T) {
	s := start(t)
	a, b := s.tenant("acme"), s.tenant("other")
	r := newReader(t)
	w := s.texts(r, quick)
	add := func(p person, content string) string {
		file := p.file(content)
		p.want("201", "POST", "/documents", obj{"upload_id": file, "title": content, "classification": "internal"})
		return file
	}
	next := func(last uuid.UUID, want uuid.UUID) {
		t.Helper()
		if got, err := w.Next(t.Context(), last); err != nil || got != want {
			t.Error(got, err)
		}
	}
	is := func(file, want string) {
		t.Helper()
		if got := s.state(file); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	none := uuid.UUID{}
	now := func() { s.db.Exec(t, `UPDATE file_texts SET next_try_at = now()`) }

	// The tenants take turns, and each one's newest file is first.
	one, two, three := add(a.admin, "one"), add(a.admin, "two"), add(b.admin, "three")
	next(b.id, a.id)
	is(two, "read 0")
	is(one, "waiting 0")
	next(a.id, b.id)
	is(three, "read 0")
	s.db.Exec(t, `UPDATE tenants SET status = 'suspended' WHERE slug = 'acme'`)
	next(none, none)
	s.db.Exec(t, `UPDATE tenants SET status = 'active' WHERE slug = 'acme'`)
	next(none, a.id)
	next(none, none)

	// A file that stops the reader is tried three times, ever later, and does not block others.
	r.say(func(content, _ string) (int, string) {
		if content == "bomb" {
			return 503, `{"status": "OOM"}`
		}
		return 0, ""
	})
	fine, bomb := add(a.admin, "fine"), add(a.admin, "bomb")
	next(none, a.id)
	is(bomb, "waiting 1")
	next(none, a.id)
	is(fine, "read 0")
	next(none, none)
	if s.db.Count(t, `SELECT count(*) FROM file_texts WHERE file_id = $1 AND next_try_at BETWEEN now() + interval '50 seconds' AND now() + interval '1 minute'`, bomb) != 1 {
		t.Error("the second attempt is not after a minute")
	}
	now()
	next(none, a.id)
	is(bomb, "waiting 2")
	if s.db.Count(t, `SELECT count(*) FROM file_texts WHERE file_id = $1 AND next_try_at BETWEEN now() + interval '9 minutes' AND now() + interval '10 minutes'`, bomb) != 1 {
		t.Error("the third attempt is not after ten minutes")
	}
	now()
	next(none, a.id)
	is(bomb, "failed READER_STOPPED 3")
	now()
	next(none, none)

	// Final answers need one attempt; what was found before stays.
	r.say(func(content, _ string) (int, string) {
		switch content {
		case "locked":
			return 200, `[{"tk:exception:container-exception": "org.apache.tika.exception.EncryptedDocumentException"}]`
		case "torn":
			return 200, tika("the first page", `, "tk:exception:container-exception": "org.apache.tika.exception.TikaException"`)
		case "slow":
			return 200, tika("the first page", `, "tk:exception:container-exception": "org.apache.tika.exception.TikaTimeoutException"`)
		case "slower":
			return 200, tika("", `, "tk:exception:container-exception": "org.apache.tika.exception.TikaTimeoutException"`)
		case "photo":
			return 200, tika("", "")
		}
		return 0, ""
	})
	for content, want := range map[string]string{"locked": "failed HAS_PASSWORD 0", "torn": "failed CANNOT_BE_READ 0", "slow": "read 0 incomplete", "slower": "waiting 1", "photo": "nothing 0"} {
		file := add(a.admin, content)
		next(none, a.id)
		is(file, want)
		var told []string // to people who see the document
		for _, d := range a.admin.want("200", "GET", "/documents?limit=1", nil)["documents"].([]any) {
			text := d.(obj)["version"].(obj)["text"].(obj)
			told = append(told, fmt.Sprint(text["state"], text["problem"], text["incomplete"]))
		}
		if want := map[string]string{"locked": "failedHAS_PASSWORDfalse", "torn": "failedCANNOT_BE_READfalse", "slow": "readtrue", "slower": "waitingfalse", "photo": "nothingfalse"}[content]; !slices.Equal(told, []string{want}) {
			t.Errorf("%s: people see %v", content, told)
		}
		if text := s.one(`SELECT text FROM file_texts WHERE file_id = $1`, file); (text != "") != (content == "torn" || content == "slow") {
			t.Errorf("%s: %q", content, text)
		}
	}
	s.db.Exec(t, `UPDATE file_texts SET state = 'read', finished_at = now() WHERE state = 'waiting'`)

	// Other kinds and huge files are not sent to the reader.
	r.asked = nil
	for _, change := range []string{`media_type = 'video/mp4'`, `size = 209715201`, `size = 0`} {
		file := add(a.admin, "other")
		s.db.Exec(t, `UPDATE files SET `+change+` WHERE id = $1`, file)
		next(none, a.id)
		is(file, "nothing 0")
	}
	if len(r.asked) != 0 {
		t.Error("they were sent")
	}

	// What is not the fault of the file is no attempt: the reader is busy or away, or the file does not arrive as it was stored.
	file := add(a.admin, "patient")
	r.say(func(string, string) (int, string) { return 429, "" })
	if _, err := w.Next(t.Context(), none); err == nil {
		t.Error("the worker does not wait for a busy reader")
	}
	is(file, "waiting 0")
	r.say(nil)
	s.oc.Fail = func(r *http.Request) int {
		if r.Method == http.MethodGet {
			return 503
		}
		return 0
	}
	next(none, a.id)
	is(file, "waiting 0")
	next(none, none) // later
	s.oc.Fail = nil
	for _, other := range []string{"another", "patien", "impatient"} {
		s.oc.Files["space$acme!"+file] = other
		now()
		next(none, a.id)
		is(file, "waiting 0")
	}
	if s.db.Count(t, `SELECT count(*) FROM file_texts WHERE text LIKE 'patien%' OR text IN ('another', 'impatient')`) != 0 {
		t.Error("a changed file was accepted")
	}
	s.oc.Files["space$acme!"+file] = "patient"
	now()
	next(none, a.id)
	is(file, "read 0")

	// A worker that disappeared again and again with this file: it is given up.
	file = add(a.admin, "deadly")
	s.db.Exec(t, `UPDATE file_texts SET attempts = 3, lease = gen_random_uuid(), lease_until = now() + interval '1 minute' WHERE file_id = $1`, file)
	next(none, none)
	s.db.Exec(t, `UPDATE file_texts SET lease_until = now() WHERE file_id = $1`, file)
	next(none, a.id)
	is(file, "failed READER_STOPPED 4")

	r.Close()
	file = add(a.admin, "away")
	if _, err := w.Next(t.Context(), none); err == nil {
		t.Error("the worker does not notice that the reader is away")
	}
	is(file, "waiting 0")
}

func TestReadingStopsAndIsTakenOver(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	r := newReader(t)
	file := a.admin.file("slow")
	a.admin.want("201", "POST", "/documents", obj{"upload_id": file, "title": "x", "classification": "internal"})
	started, goOn := make(chan bool, 9), make(chan bool)
	r.say(func(string, string) (int, string) { started <- true; <-goOn; return 0, "" })
	run := func(times texts.Times) (stop func(), done chan bool) {
		ctx, cancel := context.WithCancel(t.Context())
		done = make(chan bool)
		go func() { defer close(done); s.texts(r, times).Run(ctx, 1) }()
		return cancel, done
	}

	stop, done := run(quick)
	<-started
	if got := s.state(file); got != "waiting 1 leased" {
		t.Error(got)
	}
	stop()
	<-done
	if got := s.state(file); got != "waiting 0" {
		t.Error("the file is not given back at the end:", got)
	}

	// While it works, nobody else gets the file, even after the first lease.
	short := quick
	short.Lease = 400 * time.Millisecond
	stop, done = run(short)
	<-started
	time.Sleep(time.Second)
	if tenant, err := s.texts(r, quick).Next(t.Context(), uuid.UUID{}); err != nil || (tenant != uuid.UUID{}) {
		t.Error("a second worker got the file", err)
	}
	// If somebody else has it nevertheless, the first one saves nothing.
	s.db.Exec(t, `UPDATE file_texts SET lease = gen_random_uuid(), lease_until = now() + interval '1 hour'`)
	time.Sleep(300 * time.Millisecond)
	close(goOn)
	time.Sleep(100 * time.Millisecond)
	stop()
	<-done
	if got := s.state(file); got != "waiting 1 leased" {
		t.Error(got)
	}
}

func TestLanguagesOfTexts(t *testing.T) {
	s := start(t)
	a, b := s.tenant("acme"), s.tenant("other")
	r := newReader(t)
	w := s.texts(r, quick)
	var meanwhile func()
	r.say(func(content, config string) (int, string) {
		if meanwhile != nil {
			meanwhile()
			meanwhile = nil
		}
		if content == "scan" {
			return 200, tika("scan "+config, `, "tk:parsed-by-full-set": "org.apache.tika.parser.ocr.TesseractOCRParser"`)
		}
		return 0, ""
	})
	add := func(p person, content string) string {
		file := p.file(content)
		p.want("201", "POST", "/documents", obj{"upload_id": file, "title": content, "classification": "internal"})
		return file
	}
	scan, plain, other := add(a.admin, "scan"), add(a.admin, "plain"), add(b.admin, "scan")
	all(t, w)
	in := func(file string) string {
		return s.one(`SELECT coalesce(substring(text FROM '"language":"([^"]*)"'), '') || ' ' || state FROM file_texts WHERE file_id = $1`, file)
	}
	if in(scan) != "eng read" || in(plain) != " read" {
		t.Error(in(scan), in(plain))
	}
	choose := func(expected string, languages ...string) obj {
		t.Helper()
		return a.admin.want(expected, "PUT", "/document-settings", obj{"company_code": "ACME", "number_format": "{sequence}", "time_zone": "UTC", "financial_year_start": 1, "text_languages": languages})
	}
	got := a.admin.want("200", "GET", "/document-settings", nil)
	if fmt.Sprint(got["text_languages"]) != "[eng]" || len(got["languages"].([]any)) != len(texts.Languages) {
		t.Error(got)
	}
	choose("200", "eng")
	if in(scan) != "eng read" {
		t.Error("nothing changed, but it is read again")
	}
	if got := choose("200", "deu", "eng"); fmt.Sprint(got["text_languages"]) != "[deu eng]" {
		t.Error(got)
	}
	if in(scan) != "eng waiting" || in(plain) != " read" || in(other) != "eng read" {
		t.Error("only the scans of this tenant are read again:", in(scan), in(plain), in(other))
	}
	s.index()
	if a.admin.q("tesseract") != "scan" {
		t.Error("the old text does not count until the new one is there")
	}
	all(t, w)
	if in(scan) != "deu+eng read" {
		t.Error(in(scan))
	}
	// The languages change while a file is read.
	meanwhile = func() { choose("200", "fra") }
	late := add(a.admin, "scan")
	all(t, w)
	if in(late) != "fra read" || in(scan) != "fra read" {
		t.Error(in(late), in(scan))
	}
	for _, wrong := range [][]string{nil, {"xxx"}, {"eng", "eng"}, {"eng+deu"}, {"eng", "deu", "fra", "ita", "spa"}} {
		choose("400", wrong...)
	}
	b.admin.want("200", "PUT", "/document-settings", obj{"company_code": "B", "number_format": "{sequence}", "time_zone": "UTC", "financial_year_start": 1, "text_languages": []string{"ita"}})
	if in(other) != "eng waiting" || in(scan) != "fra read" {
		t.Error("the first settings of a tenant do not count, or those of another one do")
	}
	if n := s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action = 'document_settings.changed' AND details->'text_languages' = '["fra"]'`); n != 1 {
		t.Error("the change is not in the audit log")
	}
}
