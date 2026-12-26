// Package login lets people log in through Keycloak. The accounts and sessions belong to its
// users: identity for the people of tenants, operators for those who run the platform.
package login

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
)

const loginTime = 10 * time.Minute // to enter the password

// How often a running session is confirmed at Keycloak.
const (
	CheckInterval = 5 * time.Minute  // how long an account disabled in Keycloak can continue
	RetryInterval = 30 * time.Second // after Keycloak did not answer
	GraceTime     = time.Hour        // sessions continue this long while Keycloak is down
)

// CallbackPath is where Keycloak sends the browser after the login.
const CallbackPath = "/api/v1/auth/callback"

// ErrNoAccount says that Keycloak knows this person, but the DMS does not let them in.
var ErrNoAccount = errors.New("no active account")

// Place is where somebody logs in. Name must be unique; it ties a started login to the place.
type Place struct {
	Realm string
	Name  string
	URL   func(path string) string
}

// Identity is what Keycloak says about somebody who has just logged in.
type Identity struct{ Issuer, Subject, Name, Refresh string }

// Client does the part of logins that is the same everywhere.
type Client struct {
	secure bool
	keys   *secret.Keys
	realms *realms
	log    *slog.Logger
}

// New returns a client. realmsURL is the Keycloak address that ends in /realms. secure says
// that the website uses HTTPS.
func New(realmsURL string, keys *secret.Keys, secure bool, log *slog.Logger) *Client {
	return &Client{secure, keys, newRealms(realmsURL, keys), log}
}

// state travels in an encrypted cookie while the person is at Keycloak. It ties
// the answer to the browser that started the login.
type state struct {
	State    string    `json:"s"`
	Nonce    string    `json:"n"`
	Verifier string    `json:"v"`
	ReturnTo string    `json:"r"`
	Expires  time.Time `json:"e"`
}

func (l state) challenge() string {
	sum := sha256.Sum256([]byte(l.Verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Begin sends the browser to the login page of the place.
func (c *Client) Begin(w http.ResponseWriter, r *http.Request, p Place) error {
	realm, err := c.realms.get(r.Context(), p.Realm)
	if err != nil {
		c.log.WarnContext(r.Context(), "login is not possible", "realm", p.Realm, "error", err)
		toSignIn(w, r, "unavailable")
		return nil
	}
	l := state{rand.Text(), rand.Text(), rand.Text() + rand.Text(), localPath(r.URL.Query().Get("return_to")), time.Now().Add(loginTime)}
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	c.setCookie(w, loginCookie, base64.RawURLEncoding.EncodeToString(c.keys.Seal(b, loginPurpose(p))), loginTime)
	redirect(w, r, realm.loginURL(p.URL(CallbackPath), l))
	return nil
}

// Finish handles the answer of the login page. start saves the session and returns its token,
// or ErrNoAccount.
func (c *Client) Finish(w http.ResponseWriter, r *http.Request, p Place, life time.Duration, start func(Identity) (token string, err error)) error {
	ctx, q := r.Context(), r.URL.Query()
	l, ok := c.state(r, p)
	c.setCookie(w, loginCookie, "", -1)
	if !ok || q.Get("state") != l.State || q.Get("code") == "" {
		toSignIn(w, r, "expired")
		return nil
	}
	realm, err := c.realms.get(ctx, p.Realm)
	if err != nil {
		c.log.WarnContext(ctx, "login is not possible", "realm", p.Realm, "error", err)
		toSignIn(w, r, "unavailable")
		return nil
	}
	id, refresh, err := realm.exchange(ctx, q.Get("code"), p.URL(CallbackPath), l)
	if err != nil {
		c.log.WarnContext(ctx, "login failed", "realm", p.Realm, "error", err)
		reason := "expired"
		if errors.Is(err, ErrUnreachable) {
			reason = "unavailable"
		}
		toSignIn(w, r, reason)
		return nil
	}
	token, err := start(Identity{id.Issuer, id.Subject, claimedName(id.Claims), refresh})
	if errors.Is(err, ErrNoAccount) {
		// Otherwise Keycloak would log the same person in again without asking.
		if err := realm.end(ctx, refresh); err != nil {
			c.log.WarnContext(ctx, "cannot end the Keycloak session", "realm", p.Realm, "error", err)
		}
		toSignIn(w, r, "no_account")
		return nil
	}
	if err != nil {
		return err
	}
	c.setCookie(w, sessionCookie, token, life)
	redirect(w, r, l.ReturnTo)
	return nil
}

// Seal encrypts the refresh token of a session.
func (c *Client) Seal(refresh string, session uuid.UUID) []byte {
	return c.keys.Seal([]byte(refresh), refreshPurpose(session))
}

// Confirm asks Keycloak whether a login is still valid, and returns the next refresh token,
// sealed. ErrRefused means no; ErrUnreachable says nothing about the login.
func (c *Client) Confirm(ctx context.Context, p Place, session uuid.UUID, sealed []byte) ([]byte, error) {
	token, err := c.keys.Open(sealed, refreshPurpose(session))
	if err != nil {
		return nil, ErrRefused // the secret of the DMS was changed
	}
	realm, err := c.realms.get(ctx, p.Realm)
	if err != nil {
		return nil, err
	}
	next, err := realm.refresh(ctx, string(token))
	if err != nil {
		return nil, err
	}
	return c.Seal(next, session), nil
}

// End logs somebody out of Keycloak too. Problems are only logged.
func (c *Client) End(ctx context.Context, p Place, session uuid.UUID, sealed []byte) {
	token, err := c.keys.Open(sealed, refreshPurpose(session))
	if err == nil {
		var realm *realm
		if realm, err = c.realms.get(ctx, p.Realm); err == nil {
			err = realm.end(ctx, string(token))
		}
	}
	if err != nil && !errors.Is(err, ErrRefused) { // refused: it had already ended
		c.log.WarnContext(ctx, "cannot end the Keycloak session", "realm", p.Realm, "error", err)
	}
}

// NewToken returns a token for a new session. Only its hash may be stored.
func NewToken() string { return rand.Text() + rand.Text() }

// Hash is what the database knows of a token.
func Hash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// Session returns the hash of the session token that the browser has sent.
func (c *Client) Session(r *http.Request) (hash []byte, ok bool) {
	cookie, err := r.Cookie(c.cookieName(sessionCookie))
	if err != nil {
		return nil, false
	}
	return Hash(cookie.Value), true
}

// Leave removes the session from the browser and shows the start page.
func (c *Client) Leave(w http.ResponseWriter, r *http.Request) {
	c.setCookie(w, sessionCookie, "", -1)
	redirect(w, r, "/")
}

func (c *Client) state(r *http.Request, p Place) (l state, ok bool) {
	cookie, err := r.Cookie(c.cookieName(loginCookie))
	if err != nil {
		return l, false
	}
	sealed, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil {
		return l, false
	}
	b, err := c.keys.Open(sealed, loginPurpose(p))
	if err != nil || json.Unmarshal(b, &l) != nil {
		return l, false
	}
	return l, time.Now().Before(l.Expires)
}

const (
	sessionCookie = "dms_session"
	loginCookie   = "dms_login"
)

// cookieName adds the prefix that makes browsers refuse such a cookie from another host.
func (c *Client) cookieName(name string) string {
	if c.secure {
		return "__Host-" + name
	}
	return name
}

func (c *Client) setCookie(w http.ResponseWriter, name, value string, life time.Duration) {
	//nolint:gosec // not Secure only on http://localhost, see config
	cookie := &http.Cookie{Name: c.cookieName(name), Value: value, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: c.secure, MaxAge: int(life.Seconds())}
	if life < 0 {
		cookie.MaxAge = -1
	}
	http.SetCookie(w, cookie)
}

func toSignIn(w http.ResponseWriter, r *http.Request, reason string) {
	redirect(w, r, "/?sign_in="+reason)
}

func redirect(w http.ResponseWriter, r *http.Request, to string) {
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, to, http.StatusSeeOther) //nolint:gosec // callers pass Keycloak or a local path
}

// localPath keeps a path on this website and turns everything else into the start page.
func localPath(p string) string {
	u, err := url.Parse(p)
	if err != nil || !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.ContainsAny(p, "\\\r\n\t") || u.Host != "" || u.Scheme != "" {
		return "/"
	}
	return p
}

func claimedName(claims func(any) error) string {
	var c struct {
		Name string `json:"name"`
	}
	if claims(&c) != nil || len(c.Name) > 200 {
		return ""
	}
	return strings.TrimSpace(c.Name)
}

func refreshPurpose(session uuid.UUID) string { return "refresh token of session " + session.String() }
func loginPurpose(p Place) string             { return "login to " + p.Name }
