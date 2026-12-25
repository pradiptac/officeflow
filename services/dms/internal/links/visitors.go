package links

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/documents"
	"github.com/pradiptac/officeflow/services/dms/internal/notifications"
	"github.com/pradiptac/officeflow/services/dms/internal/pages"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

const (
	visitTime   = time.Hour
	mostVisits  = 1000 // of one link in an hour
	codeTime    = 10 * time.Minute
	codeDigits  = 6
	mostGuesses = 5   // for one code
	mostEach    = 5   // codes for one address in an hour
	mostCodes   = 100 // for one link in an hour, also for wrong addresses
	mostWrong   = 10  // passwords for one link in wrongTime
	wrongTime   = 15 * time.Minute
	quietTime   = time.Minute // at most one entry in the audit log about a link that does not work
)

// Visitors learn only that a link does not work, not why, nor whether there ever was one.
var (
	errNoLink    = problem(http.StatusNotFound, "LINK_NOT_USABLE", "This link does not work any more. Ask the person who sent it to you for a new one.")
	errPassword  = problem(http.StatusForbidden, "WRONG_PASSWORD", "This password is not right.")
	errCode      = problem(http.StatusForbidden, "WRONG_CODE", "This code is not right, or it has expired.")
	errTooOften  = problem(http.StatusTooManyRequests, "TOO_MANY_ATTEMPTS", "There were too many attempts. Try again later.")
	errNoVisit   = problem(http.StatusUnauthorized, "VISIT_ENDED", "Please open the link again.")
	errOnlyLook  = problem(http.StatusForbidden, "DOWNLOAD_NOT_ALLOWED", "This document is only shared with you for reading here.")
	errNoPreview = problem(http.StatusUnsupportedMediaType, "NO_PREVIEW", "This type of file can only be downloaded.")
)

func (s *Service) outside(r *http.Request, f func(call) error) error {
	ctx := r.Context()
	tenant := tenancy.From(ctx).ID
	return s.db.InTenant(ctx, tenant, func(tx pgx.Tx) error { return f(call{ctx, tx, tenant, uuid.Nil()}) })
}

// one returns a link that works, and its document. For another one it returns answer, and
// the caller has to end the transaction without an error, so that the log keeps its entry.
func (c call) one(condition string, value any) (l Link, d documents.Document, answer, err error) {
	err = c.QueryRow(c, `SELECT `+linkColumns+` FROM `+linkJoins+` WHERE l.tenant_id = $1 AND `+condition, c.tenant, value).Scan(l.fields()...)
	if errors.Is(err, pgx.ErrNoRows) {
		return l, d, errNoLink, nil
	}
	if err != nil {
		return l, d, nil, err
	}
	s, err := c.settings()
	if err != nil {
		return l, d, nil, err
	}
	why, d, err := c.check(l, s)
	if err != nil || why == "" {
		return l, d, nil, err
	}
	return l, d, errNoLink, c.denied(l, why)
}

// denied writes down that a link was not usable, but not a thousand times.
func (c call) denied(l Link, why string) error {
	tag, err := c.Exec(c, `UPDATE external_links SET denied_at = now() WHERE tenant_id = $1 AND id = $2 AND (denied_at IS NULL OR denied_at < now() - $3::interval)`, c.tenant, l.ID, quietTime)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return c.audit("external_link.opened", l.document, true, map[string]any{"link_id": l.ID, "reason": why})
}

type opening struct {
	Token     string     `json:"token"`
	Password  string     `json:"password"`
	Challenge *uuid.UUID `json:"challenge"` // from sendCode
	Code      string     `json:"code"`
}

// opened is the answer to a link that works. Without the password or code it says only what is missing.
type opened struct {
	Needs        string  `json:"needs"` // password, email or empty
	Organization string  `json:"organization"`
	Visit        *Opened `json:"visit"`
}

// Opened is what visitors see.
type Opened struct {
	ID          uuid.UUID `json:"id"`
	Title       string    `json:"title"`
	From        string    `json:"from"` // who made the link; empty if only the email address is known
	ExpiresAt   time.Time `json:"expires_at"`
	CanDownload bool      `json:"can_download"` // false: only the pages as pictures
	File        File      `json:"file"`
}

// File is the version that the link gives.
type File struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	Preview   string    `json:"preview"`
	Pages     bool      `json:"pages"` // whether there can be pictures of its pages
	CreatedAt time.Time `json:"created_at"`

	id        uuid.UUID
	mediaType string
	number    int
}

func (c call) file(l Link, d documents.Document) (f File, err error) {
	f.number = d.Version.Number
	if l.Version != nil {
		f.number = *l.Version
	}
	err = c.QueryRow(c, `SELECT v.file_id, v.name, f.size, f.media_type, v.created_at FROM document_versions v JOIN files f ON f.tenant_id = v.tenant_id AND f.id = v.file_id
		WHERE v.tenant_id = $1 AND v.document_id = $2 AND v.number = $3`, c.tenant, d.ID, f.number).Scan(&f.id, &f.Name, &f.Size, &f.mediaType, &f.CreatedAt)
	f.Preview, _ = documents.Preview(f.mediaType)
	f.Pages = pages.Drawable(f.mediaType)
	return f, err
}

func (c call) shown(visit uuid.UUID, l Link, d documents.Document) (*Opened, error) {
	f, err := c.file(l, d)
	if err != nil {
		return nil, err
	}
	out := &Opened{ID: visit, Title: d.Title, ExpiresAt: l.ExpiresAt, CanDownload: l.CanDownload, File: f}
	return out, c.QueryRow(c, `SELECT display_name FROM users WHERE tenant_id = $1 AND id = $2`, c.tenant, l.CreatedBy.ID).Scan(&out.From)
}

// open checks a link, and the password or the code, and begins a visit.
func (s *Service) open(w http.ResponseWriter, r *http.Request) error {
	var in opening
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	out := opened{Organization: tenancy.From(r.Context()).Name}
	var answer error
	var email string
	var stored []byte
	err := s.outside(r, func(c call) error { //nolint:contextcheck // call carries the context
		l, _, no, err := c.one(`l.token_hash = $2`, hash(in.Token))
		if err != nil || no != nil {
			answer = no
			return err
		}
		if l.MaxLoads != nil && l.Loads >= *l.MaxLoads {
			answer = errNoLink
			return c.denied(l, "used_up")
		}
		switch {
		case l.password != nil && in.Password == "":
			out.Needs = "password"
		case l.password != nil:
			stored = l.password
			answer, err = c.attempt(l)
		case len(l.Emails) > 0 && (in.Challenge == nil || in.Code == ""):
			out.Needs = "email"
		case len(l.Emails) > 0:
			email, answer, err = s.confirmed(c, l, *in.Challenge, in.Code)
		}
		return err
	})
	if err != nil || answer != nil {
		return errors.Join(err, answer)
	}
	if out.Needs != "" {
		httpapi.WriteJSON(w, http.StatusOK, out)
		return nil
	}
	if stored != nil { // it takes a while, so not inside a transaction
		ok, err := rightPassword(stored, in.Password)
		if err != nil {
			return err
		}
		if !ok { // it was counted before
			if err := s.outside(r, func(c call) error { //nolint:contextcheck // call carries the context
				l, _, no, err := c.one(`l.token_hash = $2`, hash(in.Token))
				if err != nil || no != nil {
					return err
				}
				return c.denied(l, "wrong_password")
			}); err != nil {
				return err
			}
			return errPassword
		}
	}
	token := newToken()
	err = s.outside(r, func(c call) error { //nolint:contextcheck // call carries the context
		l, d, no, err := c.one(`l.token_hash = $2`, hash(in.Token)) // it may have been revoked just now
		if err != nil || no != nil {
			answer = no
			return err
		}
		if stored != nil { // this attempt was none of the wrong ones
			if _, err := c.Exec(c, `UPDATE external_links SET failures = greatest(failures - 1, 0) WHERE tenant_id = $1 AND id = $2`, c.tenant, l.ID); err != nil {
				return err
			}
		}
		var many bool
		if err := c.QueryRow(c, `SELECT count(*) >= $3 FROM external_link_visits WHERE tenant_id = $1 AND link_id = $2 AND created_at > now() - interval '1 hour'`, c.tenant, l.ID, mostVisits).Scan(&many); err != nil {
			return err
		}
		if many {
			answer = errTooOften
			return nil
		}
		id := uuid.NewV7()
		if _, err := c.Exec(c, `INSERT INTO external_link_visits (id, tenant_id, link_id, token_hash, email, expires_at) VALUES ($1, $2, $3, $4, $5, now() + $6::interval)`,
			id, c.tenant, l.ID, hash(token), email, visitTime); err != nil {
			return err
		}
		if out.Visit, err = c.shown(id, l, d); err != nil {
			return err
		}
		return c.audit("external_link.opened", l.document, false, map[string]any{"link_id": l.ID, "visit_id": id, "email": email})
	})
	if err != nil || answer != nil {
		return errors.Join(err, answer)
	}
	//nolint:gosec // not Secure only on http://localhost, see config
	http.SetCookie(w, &http.Cookie{Name: s.cookieName(), Value: token, Path: visitPath(out.Visit.ID), HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: s.base.Scheme == "https", MaxAge: int(visitTime.Seconds())})
	httpapi.WriteJSON(w, http.StatusOK, out)
	return nil
}

// Every visit has its own path, so several links can be open at the same time.
func visitPath(id uuid.UUID) string { return "/api/v1/external-links/visits/" + id.String() }

func (s *Service) cookieName() string {
	if s.base.Scheme == "https" {
		return "__Secure-dms_visit"
	}
	return "dms_visit"
}

// attempt counts a try of a password before it is checked, so that many at once do not get
// more tries. The entry in the audit log says that the limit was reached.
func (c call) attempt(l Link) (answer, err error) {
	var failures int
	err = c.QueryRow(c, `UPDATE external_links SET failures = CASE WHEN failures_since < now() - $4::interval THEN 1 ELSE failures + 1 END,
			failures_since = CASE WHEN failures_since < now() - $4::interval THEN now() ELSE failures_since END
		WHERE tenant_id = $1 AND id = $2 AND (failures < $3 OR failures_since < now() - $4::interval) RETURNING failures`, c.tenant, l.ID, mostWrong, wrongTime).Scan(&failures)
	if errors.Is(err, pgx.ErrNoRows) {
		return errTooOften, c.denied(l, "too_many_passwords")
	}
	return nil, err
}

// confirmed checks a code and returns the email address that it went to.
func (s *Service) confirmed(c call, l Link, challenge uuid.UUID, code string) (email string, answer, err error) {
	var sealed []byte
	err = c.QueryRow(c, `UPDATE external_link_codes SET guesses = guesses + 1
		WHERE tenant_id = $1 AND link_id = $2 AND id = $3 AND guesses < $4 AND used_at IS NULL AND expires_at > now() RETURNING address, code`,
		c.tenant, l.ID, challenge, mostGuesses).Scan(&email, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errCode, nil
	}
	if err != nil {
		return "", nil, err
	}
	right, err := s.keys.Open(sealed, notifications.CodePurpose(challenge))
	if err != nil {
		return "", nil, err
	}
	// Without an address nobody can know the code; a lucky guess must not count either.
	if subtle.ConstantTimeCompare(right, []byte(strings.TrimSpace(code))) != 1 || email == "" {
		return "", errCode, c.denied(l, "wrong_code")
	}
	_, err = c.Exec(c, `UPDATE external_link_codes SET used_at = now() WHERE tenant_id = $1 AND id = $2`, c.tenant, challenge)
	return email, nil, err
}

// sendCode sends a code if the address is on the list. The answer is always the same.
func (s *Service) sendCode(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Token string `json:"token"`
		Email string `json:"email"`
	}
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	n, err := rand.Int(rand.Reader, new(big.Int).Exp(big.NewInt(10), big.NewInt(codeDigits), nil))
	if err != nil {
		return err
	}
	id := uuid.NewV7()
	sealed := s.keys.Seal(fmt.Appendf(nil, "%0*d", codeDigits, n), notifications.CodePurpose(id))
	var answer error
	err = s.outside(r, func(c call) error {
		l, _, no, err := c.one(`l.token_hash = $2`, hash(in.Token))
		if err != nil || no != nil {
			answer = no
			return err
		}
		if len(l.Emails) == 0 {
			return httpapi.Invalid("This link needs no code.")
		}
		// One after the other, so that the limits hold.
		if _, err := c.Exec(c, `SELECT FROM external_links WHERE tenant_id = $1 AND id = $2 FOR UPDATE`, c.tenant, l.ID); err != nil {
			return err
		}
		if _, err := c.Exec(c, `DELETE FROM external_link_codes WHERE tenant_id = $1 AND created_at < now() - interval '1 day'`, c.tenant); err != nil {
			return err
		}
		address := strings.ToLower(strings.TrimSpace(in.Email))
		if !slices.Contains(l.Emails, address) {
			address = ""
		}
		var all, same int
		if err := c.QueryRow(c, `SELECT count(*), count(*) FILTER (WHERE address = $3) FROM external_link_codes
			WHERE tenant_id = $1 AND link_id = $2 AND created_at > now() - interval '1 hour'`, c.tenant, l.ID, address).Scan(&all, &same); err != nil {
			return err
		}
		if all >= mostCodes {
			answer = errTooOften
			return c.denied(l, "too_many_codes")
		}
		if same >= mostEach {
			address = ""
		}
		_, err = c.Exec(c, `INSERT INTO external_link_codes (id, tenant_id, link_id, address, code, expires_at, state, ended_at)
			VALUES ($1, $2, $3, $4, $5, now() + $6::interval, CASE $4 WHEN '' THEN 'dropped' ELSE 'waiting' END, CASE $4 WHEN '' THEN now() END)`,
			id, c.tenant, l.ID, address, sealed, codeTime)
		return err
	})
	if err != nil || answer != nil {
		return errors.Join(err, answer)
	}
	httpapi.WriteJSON(w, http.StatusAccepted, map[string]any{"challenge": id})
	return nil
}

// current returns the visit of the cookie. It locks the visit, so that parallel requests of
// one visitor count once.
func (s *Service) current(c call, r *http.Request) (id uuid.UUID, l Link, d documents.Document, loaded bool, answer, err error) {
	if id, err = httpapi.PathID(r, "visit"); err != nil {
		return id, l, d, false, nil, err
	}
	cookie, err := r.Cookie(s.cookieName())
	if err != nil {
		return id, l, d, false, errNoVisit, nil
	}
	var link uuid.UUID
	err = c.QueryRow(c, `SELECT link_id, views + downloads > 0 FROM external_link_visits WHERE tenant_id = $1 AND id = $2 AND token_hash = $3 AND expires_at > now() FOR UPDATE`,
		c.tenant, id, hash(cookie.Value)).Scan(&link, &loaded)
	if errors.Is(err, pgx.ErrNoRows) {
		return id, l, d, false, errNoVisit, nil
	}
	if err != nil {
		return id, l, d, false, nil, err
	}
	l, d, answer, err = c.one(`l.id = $2`, link)
	return id, l, d, loaded, answer, err
}

func (s *Service) visit(w http.ResponseWriter, r *http.Request) error {
	var out *Opened
	var answer error
	err := s.outside(r, func(c call) error {
		id, l, d, _, no, err := s.current(c, r)
		if err != nil || no != nil {
			answer = no
			return err
		}
		out, err = c.shown(id, l, d)
		return err
	})
	if err != nil || answer != nil {
		return errors.Join(err, answer)
	}
	httpapi.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (s *Service) download(w http.ResponseWriter, r *http.Request) error {
	return s.load(w, r, "downloads", "external_link.downloaded", func(string) (string, error) { return "", nil })
}

func (s *Service) preview(w http.ResponseWriter, r *http.Request) error {
	return s.load(w, r, "views", "external_link.viewed", func(mediaType string) (string, error) {
		_, show := documents.Preview(mediaType)
		if show == "" {
			return "", errNoPreview
		}
		return show, nil
	})
}

// load sends the file. Whoever looks at it has it, so looking counts like downloading.
func (s *Service) load(w http.ResponseWriter, r *http.Request, column, action string, as func(mediaType string) (string, error)) error {
	var f File
	var show string
	var answer error
	err := s.outside(r, func(c call) error {
		id, l, d, loaded, no, err := s.current(c, r)
		if err != nil || no != nil {
			answer = no
			return err
		}
		if !l.CanDownload {
			return errOnlyLook
		}
		if f, err = c.file(l, d); err != nil {
			return err
		}
		if show, err = as(f.mediaType); err != nil {
			return err
		}
		answer, err = c.count(l, id, f, loaded, column, action)
		return err
	})
	if err != nil || answer != nil {
		return errors.Join(err, answer)
	}
	return s.files.Send(w, r, f.id, f.Name, show)
}

// count notes that a visitor gets the file or its pages. For the limit of the link a visit
// counts once: a broken transfer can be repeated.
func (c call) count(l Link, visit uuid.UUID, f File, loaded bool, column, action string) (answer, err error) {
	if !loaded {
		tag, err := c.Exec(c, `UPDATE external_links SET loads = loads + 1 WHERE tenant_id = $1 AND id = $2 AND (max_loads IS NULL OR loads < max_loads)`, c.tenant, l.ID)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() == 0 {
			return errNoLink, c.denied(l, "used_up")
		}
	}
	if _, err := c.Exec(c, `UPDATE external_link_visits SET `+column+` = `+column+` + 1, last_at = now() WHERE tenant_id = $1 AND id = $2`, c.tenant, visit); err != nil {
		return nil, err
	}
	return nil, c.audit(action, l.document, false, map[string]any{"link_id": l.ID, "visit_id": visit, "version": f.number})
}

// askPages tells how far the pictures of the pages are, and has them drawn.
func (s *Service) askPages(w http.ResponseWriter, r *http.Request) error {
	var out pages.Pages
	var answer error
	err := s.outside(r, func(c call) error {
		_, l, d, _, no, err := s.current(c, r)
		if err != nil || no != nil {
			answer = no
			return err
		}
		f, err := c.file(l, d)
		if err != nil {
			return err
		}
		out, err = pages.Ask(c, c.Tx, c.tenant, f.id, f.mediaType)
		return err
	})
	if err != nil || answer != nil {
		return errors.Join(err, answer)
	}
	httpapi.WriteJSON(w, http.StatusOK, out)
	return nil
}

// page sends the picture of one page. On it stands the confirmed email address of the visitor,
// or a code that leads to the entry in the access log.
func (s *Service) page(w http.ResponseWriter, r *http.Request) error {
	var f File
	var number int
	var who string
	var answer error
	err := s.outside(r, func(c call) error {
		id, l, d, loaded, no, err := s.current(c, r)
		if err != nil || no != nil {
			answer = no
			return err
		}
		if f, err = c.file(l, d); err != nil {
			return err
		}
		var first bool
		if number, first, err = pages.Look(c, c.Tx, c.tenant, id, f.id, f.mediaType, r.PathValue("page")); err != nil {
			return err
		}
		if err := c.QueryRow(c, `SELECT email FROM external_link_visits WHERE tenant_id = $1 AND id = $2`, c.tenant, id).Scan(&who); err != nil {
			return err
		}
		if who == "" {
			who = "Visit " + visitCode(id)
		}
		if first || !loaded {
			answer, err = c.count(l, id, f, loaded, "views", "external_link.read")
		}
		return err
	})
	if err != nil || answer != nil {
		return errors.Join(err, answer)
	}
	return s.pages.Send(w, r, f.id, number, who)
}
