package documents_test

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/links"
	"github.com/pradiptac/officeflow/services/dms/internal/notifications"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/mailer/mailtest"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
)

// visitor is a browser without an account.
type visitor struct {
	*tenant
	token  string
	id     string // of the visit
	cookie string
}

func (v *visitor) send(method, path string, body any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	r := httptest.NewRequestWithContext(v.t.Context(), method, "https://"+v.slug+".dms.example/api/v1/external-links"+path, bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	if v.cookie != "" {
		r.Header.Set("Cookie", "__Secure-dms_visit="+v.cookie)
	}
	w := httptest.NewRecorder()
	v.api.ServeHTTP(w, r)
	return w
}

// answer is the status, and the code of a problem or what the link needs.
func answer(w *httptest.ResponseRecorder) (string, obj) {
	var out obj
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	got := fmt.Sprint(w.Code)
	if e, ok := out["error"].(obj); ok {
		got += " " + e["code"].(string)
	} else if needs, _ := out["needs"].(string); needs != "" {
		got += " " + needs
	}
	return got, out
}

func (v *visitor) open(with obj) string {
	v.t.Helper()
	body := obj{"token": v.token}
	for k, x := range with {
		body[k] = x
	}
	w := v.send("POST", "/open", body)
	got, out := answer(w)
	if visit, ok := out["visit"].(obj); ok {
		c := w.Result().Cookies() //nolint:bodyclose // of a recorder
		v.id = visit["id"].(string)
		if len(c) != 1 || !c[0].HttpOnly || !c[0].Secure || c[0].SameSite != http.SameSiteStrictMode || c[0].Path != "/api/v1/external-links/visits/"+v.id || c[0].Domain != "" {
			v.t.Errorf("cookie: %v", c)
		}
		v.cookie = c[0].Value
	}
	return got
}

// load returns the content, or status and code.
func (v *visitor) load(how string) string {
	v.t.Helper()
	w := v.send("GET", "/visits/"+v.id+how, nil)
	if w.Code != 200 {
		got, _ := answer(w)
		return got
	}
	return w.Body.String()
}

func in(d time.Duration) string { return time.Now().Add(d).UTC().Format(time.RFC3339) }

// link makes one that works for a day and returns a visitor who has it.
func (p person) link(document string, with obj) (id string, v *visitor) {
	p.t.Helper()
	body := obj{"expires_at": in(24 * time.Hour)}
	for k, x := range with {
		body[k] = x
	}
	out := p.want("201", "POST", "/documents/"+document+"/external-links", body)
	address, _ := out["url"].(string)
	u, _ := url.Parse(address)
	if u.Host != p.slug+".dms.example" || u.Path != "/link" || len(u.Fragment) < 52 {
		p.t.Fatalf("address: %q", address)
	}
	return out["id"].(string), &visitor{tenant: p.tenant, token: u.Fragment}
}

func (p person) links(document string) (out []obj) {
	p.t.Helper()
	for _, l := range p.want("200", "GET", "/documents/"+document+"/external-links", nil)["links"].([]any) {
		out = append(out, l.(obj))
	}
	return out
}

func TestExternalLinks(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	owner := a.person("Olga")
	a.grant(a.role("documents.create", "documents.share_outside"), owner, nil, "allow")
	id, number := owner.document("Offer", nil, "internal")
	path := "/documents/" + id + "/external-links"

	for _, wrong := range []obj{
		{}, {"expires_at": in(-time.Minute)}, {"expires_at": in(32 * 24 * time.Hour)}, {"expires_at": in(time.Hour), "password": "short"},
		{"expires_at": in(time.Hour), "password": strings.Repeat("x", 201)}, {"expires_at": in(time.Hour), "password": "long enough", "emails": []string{"a@b.example"}},
		{"expires_at": in(time.Hour), "emails": []string{"nobody"}}, {"expires_at": in(time.Hour), "emails": strings.Split(strings.Repeat("a@b.example ", 21), " ")[:21]},
		{"expires_at": in(time.Hour), "max_loads": 0}, {"expires_at": in(time.Hour), "max_loads": 10001}, {"expires_at": in(time.Hour), "name": "a\x07b"},
	} {
		owner.want("400", "POST", path, wrong)
	}

	link, v := owner.link(id, obj{"name": "Contoso"})
	if s.db.Count(t, `SELECT count(*) FROM external_links WHERE encode(token_hash, 'escape') = $1 OR name = $1`, v.token) != 0 {
		t.Error("the token is in the database")
	}
	w := v.send("POST", "/open", obj{"token": v.token})
	// Visitors see what they need, and nothing that is only for the organization.
	for _, hidden := range []string{id, number, "Contoso", "@acme.example", owner.id.String(), "sha256", "space$"} {
		if strings.Contains(w.Body.String(), hidden) {
			t.Errorf("visitors see %q: %s", hidden, w.Body)
		}
	}
	_, out := answer(w)
	visit := out["visit"].(obj)
	if f := visit["file"].(obj); out["organization"] == "" || visit["title"] != "Offer" || visit["from"] != "Olga" || f["name"] != "Offer.pdf" || f["preview"] != "pdf" || f["size"] != 9.0 {
		t.Errorf("%v", out)
	}
	if got := v.open(nil); got != "200" {
		t.Fatal(got)
	}
	if got := v.load("/content"); got != "Offer.pdf" {
		t.Errorf("content: %s", got)
	}
	if p := v.send("GET", "/visits/"+v.id+"/preview", nil); p.Code != 200 || p.Header().Get("Content-Type") != "application/pdf" || !strings.HasPrefix(p.Header().Get("Content-Disposition"), "inline") {
		t.Errorf("preview: %d %v", p.Code, p.Header())
	}
	// A visit belongs to one browser, and a session of the DMS does not replace it.
	stranger := visitor{tenant: a, id: v.id}
	for _, cookie := range []string{"", "x", v.token} {
		stranger.cookie = cookie
		for _, how := range []string{"", "/content", "/preview"} {
			if got := stranger.load(how); got != "401 VISIT_ENDED" {
				t.Errorf("cookie %q%s: %s", cookie, how, got)
			}
		}
	}
	a.admin.want("401", "GET", "/external-links/visits/"+v.id, nil)

	// The link gives the version that it was made for, and only on request always the newest.
	_, newest := owner.link(id, obj{"newest": true})
	owner.want("201", "POST", "/documents/"+id+"/versions", obj{"upload_id": owner.upload("v2.pdf", "stored")})
	newest.open(nil)
	if first, second := v.load("/content"), newest.load("/content"); first != "Offer.pdf" || second != "v2.pdf" {
		t.Errorf("versions: %q, %q", first, second)
	}

	l := owner.links(id)
	if len(l) != 2 || l[0]["version"] != nil || l[1]["version"] != 1.0 || l[1]["id"] != link || l[1]["name"] != "Contoso" || l[1]["visits"] != 2.0 || l[1]["loads"] != 1.0 || l[1]["problem"] != "" {
		t.Errorf("links: %v", l)
	}
	log := owner.want("200", "GET", path+"/"+link+"/visits?limit=1", nil)
	if e := log["visits"].([]any)[0].(obj); e["id"] != v.id || e["views"] != 1.0 || e["downloads"] != 2.0 || log["next_cursor"] == nil {
		t.Errorf("log: %v", log)
	}
	if got := owner.titles("?shared=outside"); got != "Offer" {
		t.Errorf("shared outside: %s", got)
	}

	// Revoking counts at once, also for a visit that has already begun.
	owner.want("204", "DELETE", path+"/"+link, nil)
	owner.want("404", "DELETE", path+"/"+link, nil)
	for _, how := range []string{"", "/content", "/preview"} {
		if got := v.load(how); got != "404 LINK_NOT_USABLE" {
			t.Errorf("revoked%s: %s", how, got)
		}
	}
	for range 3 {
		if got := v.open(nil); got != "404 LINK_NOT_USABLE" {
			t.Errorf("revoked: %s", got)
		}
	}
	if n := s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action = 'external_link.opened' AND outcome = 'denied' AND details ->> 'reason' = 'revoked'`); n != 1 {
		t.Errorf("%d entries about a revoked link within a minute", n)
	}
	unknown := visitor{tenant: a, token: strings.Repeat("A", 52)}
	if got := unknown.open(nil); got != "404 LINK_NOT_USABLE" {
		t.Errorf("unknown: %s", got)
	}
	for action, want := range map[string]int{"created": 2, "revoked": 1, "downloaded": 3, "viewed": 1} {
		if n := s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action = $1 AND outcome = 'success' AND resource_id = $2 AND details ? 'link_id'
			AND actor_kind = CASE WHEN $1 IN ('external_link.created', 'external_link.revoked') THEN 'user' ELSE 'visitor' END`, "external_link."+action, id); n != want {
			t.Errorf("%s: %d entries, want %d", action, n, want)
		}
	}
	if s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE strpos(details::text, $1) > 0`, v.token) != 0 {
		t.Error("the token is in the audit log")
	}
}

// Everything that ends a link ends it at once, also during a visit.
func TestWhenLinksStop(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	owner, sales, legal := a.person("owner"), a.department("Sales", "", nil), a.department("Legal", "", nil)
	role := a.role("documents.create", "documents.share_outside")
	a.grant(role, owner, sales, "allow")
	a.join(owner, sales, false) // so they still see the document after giving it away
	id, _ := owner.document("Offer", sales, "internal")
	link, v := owner.link(id, nil)
	v.open(nil)
	problem := func() string { return a.admin.links(id)[0]["problem"].(string) }
	set := func(sql string) func() {
		return func() {
			s.db.Exec(t, strings.NewReplacer("$owner", "'"+owner.id.String()+"'", "$doc", "'"+id+"'", "$link", "'"+link+"'", "$sales", "'"+sales.String()+"'", "$legal", "'"+legal.String()+"'", "$tenant", "'"+a.id.String()+"'").Replace(sql))
		}
	}
	for _, c := range []struct {
		problem    string
		spoil, fix func()
	}{
		{"expired", set(`UPDATE external_links SET expires_at = now() WHERE id = $link`), set(`UPDATE external_links SET expires_at = now() + interval '1 day' WHERE id = $link`)},
		{"off", func() {
			a.admin.want("200", "PUT", "/external-link-settings", obj{"enabled": false, "max_days": 30, "protected": false})
		}, func() {
			a.admin.want("200", "PUT", "/external-link-settings", obj{"enabled": true, "max_days": 30, "protected": false})
		}},
		{"creator", set(`UPDATE users SET status = 'disabled' WHERE id = $owner`), set(`UPDATE users SET status = 'active' WHERE id = $owner`)},
		{"creator", set(`UPDATE role_grants SET expires_at = now() WHERE user_id = $owner`), set(`UPDATE role_grants SET expires_at = NULL WHERE user_id = $owner`)},
		{"creator", set(`UPDATE documents SET owner_id = (SELECT id FROM users WHERE id <> $owner LIMIT 1) WHERE id = $doc`), set(`UPDATE documents SET owner_id = $owner WHERE id = $doc`)},
		{"creator", set(`UPDATE documents SET department_id = $legal WHERE id = $doc`), set(`UPDATE documents SET department_id = $sales WHERE id = $doc`)},
		{"trash", func() { owner.want("204", "DELETE", "/documents/"+id, nil) }, func() { owner.want("204", "POST", "/documents/"+id+"/restore", nil) }},
		{"confidential", set(`UPDATE documents SET classification = 'confidential' WHERE id = $doc`), set(`UPDATE documents SET classification = 'internal' WHERE id = $doc`)},
	} {
		c.spoil()
		if got := problem(); got != c.problem {
			t.Errorf("problem: %q, want %q", got, c.problem)
		}
		fresh := visitor{tenant: a, token: v.token}
		if one, two, three := fresh.open(nil), v.load(""), v.load("/content"); one != "404 LINK_NOT_USABLE" || two != one || three != one {
			t.Errorf("%s: %s, %s, %s", c.problem, one, two, three)
		}
		c.fix()
		if one, two := fresh.open(nil), v.load("/content"); problem() != "" || one != "200" || two != "Offer.pdf" {
			t.Errorf("after %s: %s, %s", c.problem, one, two)
		}
	}
	s.db.Exec(t, `UPDATE external_link_visits SET expires_at = now() WHERE id = $1`, v.id)
	if got := v.load("/content"); got != "401 VISIT_ENDED" {
		t.Errorf("after an hour: %s", got)
	}
	s.db.Exec(t, `UPDATE tenants SET status = 'suspended' WHERE id = $1`, a.id.String())
	if got := v.open(nil); got != "404 TENANT_NOT_FOUND" {
		t.Errorf("suspended: %s", got)
	}
}

func TestPasswordsOfLinks(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	id, _ := a.admin.document("Offer", nil, "internal")
	_, v := a.admin.link(id, obj{"password": "blue horse ü"})
	if s.db.Count(t, `SELECT count(*) FROM external_links WHERE position('blue' IN encode(password, 'escape')) > 0`) != 0 {
		t.Error("the password is in the database")
	}
	refused := measure.Look().RefusedLinks
	w := v.send("POST", "/open", obj{"token": v.token})
	if got, out := answer(w); got != "200 password" || out["visit"] != nil || strings.Contains(w.Body.String(), "Offer") || len(w.Result().Cookies()) != 0 { //nolint:bodyclose // of a recorder
		t.Errorf("without the password: %s", w.Body)
	}
	if got := v.open(obj{"password": "blue horse"}); got != "403 WRONG_PASSWORD" {
		t.Error(got)
	}
	for range 3 { // the right one does not use up the tries
		if got := v.open(obj{"password": "blue horse ü"}); got != "200" {
			t.Error(got)
		}
	}
	// Ten wrong ones in a quarter of an hour, also if they come together; then nothing helps.
	codes := many(16, func(int) int {
		return v.send("POST", "/open", obj{"token": v.token, "password": "wrong password"}).Code
	})
	if codes[403] != 9 || codes[429] != 7 {
		t.Errorf("many at once: %v", codes)
	}
	if got := v.open(obj{"password": "blue horse ü"}); got != "429 TOO_MANY_ATTEMPTS" {
		t.Error(got)
	}
	if got := measure.Look().RefusedLinks - refused; got < 18 { // operators learn that somebody guesses; other tests add some
		t.Errorf("%d refused tries were counted", got)
	}
	if got := v.load("/content"); got != "Offer.pdf" { // whoever is in stays in
		t.Error(got)
	}
	s.db.Exec(t, `UPDATE external_links SET failures_since = now() - interval '16 minutes'`)
	if got := v.open(obj{"password": "blue horse ü"}); got != "200" {
		t.Error(got)
	}
}

var sixDigits = regexp.MustCompile(`\b\d{6}\b`)

func TestCodesForVisitors(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	id, _ := a.admin.document("Secret plan", nil, "confidential")
	server := mailtest.New(t)
	a.admin.want("400", "POST", "/documents/"+id+"/external-links", obj{"expires_at": in(time.Hour)})
	a.admin.want("400", "POST", "/documents/"+id+"/external-links", obj{"expires_at": in(time.Hour), "password": "long enough"})
	_, v := a.admin.link(id, obj{"emails": []string{"Ben@customer.example", "eve@customer.example", "ben@customer.example"}})
	_, other := a.admin.link(id, obj{"emails": []string{"ben@customer.example"}})
	if got := v.open(nil); got != "200 email" {
		t.Error(got)
	}
	ask := func(v *visitor, email string) string {
		t.Helper()
		w := v.send("POST", "/codes", obj{"token": v.token, "email": email})
		got, out := answer(w)
		if got != "202" || len(out) != 1 {
			t.Fatalf("%s: %s", email, w.Body)
		}
		return out["challenge"].(string)
	}
	mail := func(address string) string {
		t.Helper()
		if err := s.mail(server); err != nil {
			t.Fatal(err)
		}
		var code string
		for _, m := range server.Taken() {
			if strings.Contains(m.Text+m.Subject, "Secret") {
				t.Errorf("the email names the document: %s", m.Text)
			}
			if m.To != address {
				t.Errorf("an email to %s", m.To)
			}
			code = sixDigits.FindString(m.Text)
		}
		return code
	}
	// The answer does not tell who is on the list. Only the email does.
	none := ask(v, "mallory@evil.example")
	if mail("") != "" {
		t.Error("a code for a stranger")
	}
	// Not even the right code helps if it was sent to nobody.
	sealed, _ := hex.DecodeString(s.one(`SELECT encode(code, 'hex') FROM external_link_codes`))
	if lucky, err := s.keys.Open(sealed, notifications.CodePurpose(uuid.MustParse(none))); err != nil || v.open(obj{"challenge": none, "code": string(lucky)}) != "403 WRONG_CODE" {
		t.Errorf("a lucky guess, %v", err)
	}
	challenge := ask(v, " BEN@customer.example ")
	code := mail("ben@customer.example")
	if s.db.Count(t, `SELECT count(*) FROM external_link_codes WHERE position($1 IN encode(code, 'escape')) > 0`, code) != 0 {
		t.Error("the code is in the database")
	}
	wrong := "000000"
	if code == wrong {
		wrong = "000001"
	}
	for name, with := range map[string]obj{"wrong": {"challenge": challenge, "code": wrong}, "of another one": {"challenge": ask(v, "eve@customer.example"), "code": code}, "unknown": {"challenge": uuid.NewV4(), "code": code}} {
		if got := v.open(with); got != "403 WRONG_CODE" {
			t.Errorf("%s: %s", name, got)
		}
	}
	if got := other.open(obj{"challenge": challenge, "code": code}); got != "403 WRONG_CODE" {
		t.Errorf("another link: %s", got)
	}
	if got := v.open(obj{"challenge": challenge, "code": " " + code + " "}); got != "200" {
		t.Errorf("the right code: %s", got)
	}
	if got := v.open(obj{"challenge": challenge, "code": code}); got != "403 WRONG_CODE" {
		t.Errorf("a second time: %s", got)
	}
	if got := s.one(`SELECT email FROM external_link_visits`); got != "ben@customer.example" {
		t.Errorf("visit of %q", got)
	}
	_ = s.mail(server)
	server.Taken()

	// Five guesses, also at once; then the right one does not help either.
	challenge = ask(v, "ben@customer.example")
	code = mail("ben@customer.example")
	if codes := many(12, func(i int) int {
		return v.send("POST", "/open", obj{"token": v.token, "challenge": challenge, "code": fmt.Sprintf("x%05d", i)}).Code
	}); codes[403] != 12 {
		t.Errorf("guesses: %v", codes)
	}
	if n := s.db.Count(t, `SELECT guesses FROM external_link_codes WHERE id = $1`, challenge); n != 5 {
		t.Errorf("%d guesses counted", n)
	}
	if got := v.open(obj{"challenge": challenge, "code": code}); got != "403 WRONG_CODE" {
		t.Errorf("after five guesses: %s", got)
	}

	// An old code does not work, and one that waited too long is not sent.
	challenge = ask(v, "ben@customer.example")
	code = mail("ben@customer.example")
	s.db.Exec(t, `UPDATE external_link_codes SET expires_at = now() WHERE id = $1`, challenge)
	if got := v.open(obj{"challenge": challenge, "code": code}); got != "403 WRONG_CODE" {
		t.Errorf("after ten minutes: %s", got)
	}
	server.Off()
	late := ask(v, "ben@customer.example")
	if err := s.mail(server); err == nil {
		t.Error("the mail server is off")
	}
	s.db.Exec(t, `UPDATE external_link_codes SET expires_at = now() WHERE id = $1`, late)
	server.On()
	if mail("") != "" {
		t.Error("a code that nobody can use any more")
	}

	// Five for one address in an hour. The answer stays the same.
	challenge = ask(v, "ben@customer.example")
	mail("ben@customer.example")
	ask(v, "ben@customer.example")
	if mail("") != "" {
		t.Error("a sixth code")
	}
	ask(other, "ben@customer.example")
	mail("ben@customer.example")
	s.db.Exec(t, `INSERT INTO external_link_codes (id, tenant_id, link_id, address, code, expires_at, state, ended_at) SELECT gen_random_uuid(), tenant_id, link_id, '', 'x', now(), 'dropped', now()
		FROM external_link_codes, generate_series(1, 100) WHERE id = $1`, challenge)
	if got, _ := answer(v.send("POST", "/codes", obj{"token": v.token, "email": "x"})); got != "429 TOO_MANY_ATTEMPTS" {
		t.Errorf("a hundred codes: %s", got)
	}
	s.db.Exec(t, `UPDATE external_link_codes SET created_at = now() - interval '2 days'`)
	ask(other, "ben@customer.example")
	if n := s.db.Count(t, `SELECT count(*) FROM external_link_codes`); n != 1 {
		t.Errorf("%d old codes stay", n)
	}
}

// Many at once never get more than the limit, and one visitor counts once.
func TestHowOftenAFileIsLoaded(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	id, _ := a.admin.document("Offer", nil, "internal")
	_, v := a.admin.link(id, obj{"max_loads": 3})
	visitors := make([]*visitor, 8)
	for i := range visitors {
		visitors[i] = &visitor{tenant: a, token: v.token}
		if got := visitors[i].open(nil); got != "200" {
			t.Fatal(got)
		}
	}
	codes := many(32, func(i int) int {
		how := []string{"/content", "/preview"}[i/8%2]
		return visitors[i%8].send("GET", "/visits/"+visitors[i%8].id+how, nil).Code
	})
	if codes[200] != 12 || codes[404] != 20 {
		t.Errorf("answers: %v", codes)
	}
	if got := v.open(nil); got != "404 LINK_NOT_USABLE" || a.admin.links(id)[0]["problem"] != "used_up" {
		t.Errorf("used up: %s", got)
	}
}

func TestWhoMayMakeLinks(t *testing.T) {
	s := start(t)
	a, b := s.tenant("acme"), s.tenant("other")
	sales := a.department("Sales", "", nil)
	owner, manager, viewer, denied := a.person("owner"), a.person("manager"), a.person("viewer"), a.person("denied")
	create, outside := a.role("documents.create"), a.role("documents.share_outside")
	a.grant(create, owner, nil, "allow")
	a.join(manager, sales, true)
	a.grant(outside, viewer, nil, "allow")
	a.grant(a.id, denied, nil, "allow")
	a.grant(outside, denied, sales, "deny")
	id, _ := owner.document("Offer", nil, "internal")
	s.db.Exec(t, `UPDATE documents SET department_id = $1 WHERE id = $2`, sales.String(), id)
	a.admin.want("204", "POST", "/documents/"+id+"/shares", obj{"user_id": viewer.id, "can_edit": true})
	path, body := "/documents/"+id+"/external-links", obj{"expires_at": in(time.Hour)}
	link, _ := a.admin.link(id, nil)
	for _, c := range []struct {
		who                  person
		read, create, revoke string
	}{
		// Owners and managers of departments see and revoke links, but making one needs a role.
		{owner, "200", "403", "204"}, {manager, "200", "403", "204"}, {denied, "200", "403", "204"},
		// The role alone is not enough: the document must be theirs to manage.
		{viewer, "403", "403", "403"}, {a.person("nobody"), "404", "404", "404"}, {b.admin, "404", "404", "404"},
	} {
		c.who.want(c.read, "GET", path, nil)
		c.who.want(c.read, "GET", path+"/"+link+"/visits", nil)
		c.who.want(c.create, "POST", path, body)
		c.who.want(c.revoke, "DELETE", path+"/"+link, nil)
		s.db.Exec(t, `UPDATE external_links SET revoked_at = NULL, revoked_by = NULL`)
		if c.read == "200" && c.who.want("200", "GET", path, nil)["can_create"] != false {
			t.Error("the website would offer it")
		}
	}
	a.grant(outside, owner, nil, "allow")
	owner.want("201", "POST", path, body)
	for who, want := range map[person]string{owner: "Offer", viewer: "", manager: "Offer", a.admin: "Offer"} {
		if got := who.titles("?shared=outside"); got != want {
			t.Errorf("shared outside: %q, want %q", got, want)
		}
	}

	// A link of another document is not reached through this one.
	second, _ := a.admin.document("Second", nil, "internal")
	a.admin.want("404", "DELETE", "/documents/"+second+"/external-links/"+link, nil)
	a.admin.want("404", "GET", "/documents/"+second+"/external-links/"+link+"/visits", nil)
	// Nor from another organization.
	_, v := a.admin.link(id, nil)
	v.open(nil)
	foreign := visitor{tenant: b, token: v.token, id: v.id, cookie: v.cookie}
	if one, two := foreign.open(nil), foreign.load("/content"); one != "404 LINK_NOT_USABLE" || two != "401 VISIT_ENDED" {
		t.Errorf("at another organization: %s, %s", one, two)
	}
	for _, r := range (&links.Service{}).Routes() {
		method, p, _ := strings.Cut(strings.NewReplacer("/api/v1", "", "{id}", id, "{link}", link).Replace(r.Pattern), " ")
		if r.Access == 0 {
			person{a, uuid.NewV4()}.want("401", method, p, nil)
		}
	}

	owner.want("403", "GET", "/external-link-settings", nil)
	owner.want("403", "PUT", "/external-link-settings", obj{"enabled": true, "max_days": 1, "protected": false})
	for _, days := range []int{0, 366} {
		a.admin.want("400", "PUT", "/external-link-settings", obj{"enabled": true, "max_days": days, "protected": false})
	}
	a.admin.want("200", "PUT", "/external-link-settings", obj{"enabled": true, "max_days": 1, "protected": true})
	if got := a.admin.want("200", "GET", "/external-link-settings", nil); got["max_days"] != 1.0 || got["protected"] != true {
		t.Errorf("settings: %v", got)
	}
	owner.want("400", "POST", path, body)
	owner.want("400", "POST", path, obj{"expires_at": in(49 * time.Hour), "password": "long enough"})
	owner.want("201", "POST", path, obj{"expires_at": in(time.Hour), "password": "long enough"})
	a.admin.want("200", "PUT", "/external-link-settings", obj{"enabled": false, "max_days": 1, "protected": false})
	owner.want("409 LINKS_OFF", "POST", path, body)
	a.admin.want("200", "PUT", "/external-link-settings", obj{"enabled": true, "max_days": 1, "protected": false})

	s.db.Exec(t, `INSERT INTO external_links (id, tenant_id, document_id, token_hash, expires_at, created_by) SELECT gen_random_uuid(), $1, $2, sha256(n::text::bytea), now() + interval '1 day', $3
		FROM generate_series(1, 49 - (SELECT count(*) FROM external_links WHERE revoked_at IS NULL AND document_id = $2)) n`, a.id.String(), id, a.admin.id.String())
	for range 8 {
		if codes := many(24, func(int) int { return a.admin.send("POST", path, body).Code }); codes[201] != 1 || codes[409] != 23 {
			t.Errorf("many links: %v", codes)
		}
		s.db.Exec(t, `UPDATE external_links SET revoked_at = now(), revoked_by = created_by WHERE id = (SELECT max(id::text)::uuid FROM external_links WHERE revoked_at IS NULL AND document_id = $1)`, id)
	}
	a.admin.want("204", "DELETE", "/documents/"+second, nil)
	a.admin.want("409 DOCUMENT_IN_TRASH", "POST", "/documents/"+second+"/external-links", body)
}
