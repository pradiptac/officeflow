// Package identity logs users in through Keycloak and keeps their sessions.
//
// The browser gets a random session token and nothing else. PostgreSQL stores only
// its hash. The refresh token of Keycloak is stored encrypted; it is used to ask
// regularly whether the login is still valid.
package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/audit"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

const (
	loginTime     = 10 * time.Minute // to enter the password
	sessionTime   = 12 * time.Hour   // then a new login is needed
	checkInterval = 5 * time.Minute  // how long a user disabled in Keycloak can continue
	retryInterval = 30 * time.Second // after Keycloak did not answer
	graceTime     = time.Hour        // sessions continue this long while Keycloak is down
)

// CallbackPath is where Keycloak sends the browser after the login.
const CallbackPath = "/api/v1/auth/callback"

// Principal is the logged-in user of a request.
type Principal struct {
	UserID    uuid.UUID
	SessionID uuid.UUID
	Email     string
	Name      string
}

// Service handles logins and sessions.
type Service struct {
	db      *postgres.DB
	tenants *tenancy.Directory
	base    *url.URL
	keys    *secret.Keys
	realms  *realms
	log     *slog.Logger
}

// New returns the service. realmsURL is the Keycloak address that ends in /realms.
func New(db *postgres.DB, tenants *tenancy.Directory, base *url.URL, realmsURL string, keys *secret.Keys, log *slog.Logger) *Service {
	return &Service{db, tenants, base, keys, newRealms(realmsURL, keys), log}
}

// Routes returns the endpoints of this package.
func (s *Service) Routes() []httpapi.Route {
	return []httpapi.Route{
		{Pattern: "GET /api/v1/auth/login", Access: httpapi.Tenant, Handler: s.login},
		{Pattern: "GET " + CallbackPath, Access: httpapi.Tenant, Handler: s.callback},
		{Pattern: "POST /api/v1/auth/logout", Access: httpapi.Tenant, Handler: s.logout},
		{Pattern: "GET /api/v1/me", Access: httpapi.Session, Handler: s.me},
	}
}

type ctxKey struct{}

// From returns the user of the request. It panics on routes without a session.
func From(ctx context.Context) Principal { return ctx.Value(ctxKey{}).(Principal) }

// Guard finds the tenant and the user before a handler runs.
func (s *Service) Guard(access httpapi.Access, next httpapi.Handler) httpapi.Handler {
	if access == httpapi.Public {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request) error {
		tenant, err := s.tenants.ForRequest(r)
		if err != nil {
			return err
		}
		ctx := tenancy.With(r.Context(), tenant)
		if access != httpapi.Tenant { // every other value needs a session
			user, err := s.authenticate(ctx, tenant, r)
			if err != nil {
				return err
			}
			ctx = context.WithValue(ctx, ctxKey{}, user)
		}
		return next(w, r.WithContext(ctx))
	}
}

var (
	errNotLoggedIn = &httpapi.Problem{Status: http.StatusUnauthorized, Code: "NOT_LOGGED_IN", Message: "Please sign in."}
	errUnavailable = &httpapi.Problem{Status: http.StatusServiceUnavailable, Code: "IDENTITY_UNAVAILABLE", Message: "Sign-in is not available right now. Please try again in a few minutes."}
)

func (s *Service) authenticate(ctx context.Context, tenant tenancy.Tenant, r *http.Request) (Principal, error) {
	cookie, err := r.Cookie(s.cookieName(sessionCookie))
	if err != nil {
		return Principal{}, errNotLoggedIn
	}
	var p Principal
	var stale bool
	var refresh []byte // set if this request has to ask Keycloak
	err = s.db.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		var due bool
		err := tx.QueryRow(ctx, `
			SELECT s.id, u.id, u.email, u.display_name, s.verified_at < now() - $3::interval, s.next_check_at <= now()
			FROM sessions s JOIN users u ON u.tenant_id = s.tenant_id AND u.id = s.user_id
			WHERE s.tenant_id = $1 AND s.token_hash = $2 AND s.expires_at > now() AND u.status = 'active'`,
			tenant.ID, hash(cookie.Value), graceTime).Scan(&p.SessionID, &p.UserID, &p.Email, &p.Name, &stale, &due)
		if err != nil || !due {
			return err
		}
		// Only one of several parallel requests gets the row; the others continue.
		err = tx.QueryRow(ctx, `
			UPDATE sessions SET next_check_at = now() + $3::interval
			WHERE tenant_id = $1 AND id = $2 AND next_check_at <= now() RETURNING refresh_token`,
			tenant.ID, p.SessionID, retryInterval).Scan(&refresh)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Principal{}, errNotLoggedIn
	}
	if err != nil {
		return Principal{}, err
	}
	if refresh != nil {
		switch err := s.verify(ctx, tenant, p, refresh); {
		case err == nil:
			stale = false
		case errors.Is(err, errRefused):
			return Principal{}, errNotLoggedIn
		case errors.Is(err, errUnreachable):
			s.log.WarnContext(ctx, "cannot verify a session", "tenant", tenant.Slug, "error", err)
		default:
			return Principal{}, err
		}
	}
	if stale {
		return Principal{}, errUnavailable
	}
	return p, nil
}

// verify asks Keycloak whether the login is still valid, and ends the session if not.
func (s *Service) verify(ctx context.Context, tenant tenancy.Tenant, p Principal, sealed []byte) error {
	ctx = context.WithoutCancel(ctx) // finish even if the browser goes away; every step has a time limit
	token, err := s.keys.Open(sealed, refreshPurpose(p.SessionID))
	next := ""
	if err != nil {
		err = errRefused // the secret of the DMS was changed
	} else {
		var realm *realm
		if realm, err = s.realms.get(ctx, tenant.Slug); err == nil {
			next, err = realm.refresh(ctx, string(token))
		}
	}
	if err != nil && !errors.Is(err, errRefused) {
		return err
	}
	refused := err
	err = s.db.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		if refused != nil {
			return s.endSession(ctx, tx, tenant, p, audit.System, "user.session_ended")
		}
		_, err := tx.Exec(ctx, `
			UPDATE sessions SET refresh_token = $3, verified_at = now(), next_check_at = now() + $4::interval
			WHERE tenant_id = $1 AND id = $2`, tenant.ID, p.SessionID, s.keys.Seal([]byte(next), refreshPurpose(p.SessionID)), checkInterval)
		return err
	})
	return errors.Join(refused, err)
}

func (s *Service) endSession(ctx context.Context, tx pgx.Tx, tenant tenancy.Tenant, p Principal, by audit.Actor, action string) error {
	tag, err := tx.Exec(ctx, `DELETE FROM sessions WHERE tenant_id = $1 AND id = $2`, tenant.ID, p.SessionID)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return audit.Write(ctx, tx, audit.Event{Tenant: tenant.ID, Actor: by, Action: action, ResourceType: "user", ResourceID: p.UserID.String()})
}

// loginState travels in an encrypted cookie while the user is at Keycloak. It ties
// the answer to the browser that started the login.
type loginState struct {
	State    string    `json:"s"`
	Nonce    string    `json:"n"`
	Verifier string    `json:"v"`
	ReturnTo string    `json:"r"`
	Expires  time.Time `json:"e"`
}

func (l loginState) challenge() string {
	sum := sha256.Sum256([]byte(l.Verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (s *Service) login(w http.ResponseWriter, r *http.Request) error {
	tenant := tenancy.From(r.Context())
	realm, err := s.realms.get(r.Context(), tenant.Slug)
	if err != nil {
		s.log.WarnContext(r.Context(), "login is not possible", "tenant", tenant.Slug, "error", err)
		s.toSignIn(w, r, "unavailable")
		return nil
	}
	l := loginState{rand.Text(), rand.Text(), rand.Text() + rand.Text(), localPath(r.URL.Query().Get("return_to")), time.Now().Add(loginTime)}
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	s.setCookie(w, loginCookie, base64.RawURLEncoding.EncodeToString(s.keys.Seal(b, loginPurpose(tenant))), loginTime)
	redirect(w, r, realm.loginURL(tenancy.URL(s.base, tenant.Slug, CallbackPath), l))
	return nil
}

func (s *Service) callback(w http.ResponseWriter, r *http.Request) error {
	ctx, tenant, q := r.Context(), tenancy.From(r.Context()), r.URL.Query()
	l, ok := s.loginState(r, tenant)
	s.setCookie(w, loginCookie, "", -1)
	if !ok || q.Get("state") != l.State || q.Get("code") == "" {
		s.toSignIn(w, r, "expired")
		return nil
	}
	realm, err := s.realms.get(ctx, tenant.Slug)
	if err != nil {
		s.log.WarnContext(ctx, "login is not possible", "tenant", tenant.Slug, "error", err)
		s.toSignIn(w, r, "unavailable")
		return nil
	}
	id, refresh, err := realm.exchange(ctx, q.Get("code"), tenancy.URL(s.base, tenant.Slug, CallbackPath), l)
	if err != nil {
		s.log.WarnContext(ctx, "login failed", "tenant", tenant.Slug, "error", err)
		reason := "expired"
		if errors.Is(err, errUnreachable) {
			reason = "unavailable"
		}
		s.toSignIn(w, r, reason)
		return nil
	}
	token, err := s.startSession(ctx, tenant, id.Issuer, id.Subject, claimedName(id.Claims), refresh)
	if errors.Is(err, errNoAccount) {
		// Otherwise Keycloak would log the same person in again without asking.
		if err := realm.end(ctx, refresh); err != nil {
			s.log.WarnContext(ctx, "cannot end the Keycloak session", "tenant", tenant.Slug, "error", err)
		}
		s.toSignIn(w, r, "no_account")
		return nil
	}
	if err != nil {
		return err
	}
	if old, err := r.Cookie(s.cookieName(sessionCookie)); err == nil { // the browser forgets it now
		err := s.db.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `DELETE FROM sessions WHERE tenant_id = $1 AND token_hash = $2`, tenant.ID, hash(old.Value))
			return err
		})
		if err != nil {
			return err
		}
	}
	s.setCookie(w, sessionCookie, token, sessionTime)
	redirect(w, r, l.ReturnTo)
	return nil
}

var errNoAccount = errors.New("no active account")

func (s *Service) startSession(ctx context.Context, tenant tenancy.Tenant, issuer, subject, name, refresh string) (string, error) {
	token, session := rand.Text()+rand.Text(), uuid.NewV7()
	denied := false
	err := s.db.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		var user uuid.UUID
		var status string
		err := tx.QueryRow(ctx, `
			SELECT u.id, u.status FROM identity_links l JOIN users u ON u.tenant_id = l.tenant_id AND u.id = l.user_id
			WHERE l.tenant_id = $1 AND l.issuer = $2 AND l.subject = $3 FOR UPDATE OF u`, tenant.ID, issuer, subject).Scan(&user, &status)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err != nil || status == "disabled" {
			denied = true
			return audit.Write(ctx, tx, audit.Event{Tenant: tenant.ID, Actor: audit.System, Action: "user.login", ResourceType: "identity", ResourceID: subject, Denied: true})
		}
		if _, err := tx.Exec(ctx, `
			UPDATE users SET status = 'active', display_name = coalesce(nullif($3, ''), display_name), updated_at = now()
			WHERE tenant_id = $1 AND id = $2 AND (status <> 'active' OR display_name <> coalesce(nullif($3, ''), display_name))`,
			tenant.ID, user, name); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE tenant_id = $1 AND user_id = $2 AND expires_at <= now()`, tenant.ID, user); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO sessions (id, tenant_id, user_id, token_hash, refresh_token, expires_at, next_check_at)
			VALUES ($1, $2, $3, $4, $5, now() + $6::interval, now() + $7::interval)`,
			session, tenant.ID, user, hash(token), s.keys.Seal([]byte(refresh), refreshPurpose(session)), sessionTime, checkInterval); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Event{Tenant: tenant.ID, Actor: audit.User(user), Action: "user.login", ResourceType: "user", ResourceID: user.String()})
	})
	if err != nil {
		return "", fmt.Errorf("start session: %w", err)
	}
	if denied {
		return "", errNoAccount
	}
	return token, nil
}

// logout works without a valid session too, so that leaving is always possible.
func (s *Service) logout(w http.ResponseWriter, r *http.Request) error {
	ctx, tenant := r.Context(), tenancy.From(r.Context())
	if cookie, err := r.Cookie(s.cookieName(sessionCookie)); err == nil {
		var p Principal
		var sealed []byte
		err := s.db.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
			err := tx.QueryRow(ctx, `SELECT id, user_id, refresh_token FROM sessions WHERE tenant_id = $1 AND token_hash = $2 FOR UPDATE`,
				tenant.ID, hash(cookie.Value)).Scan(&p.SessionID, &p.UserID, &sealed)
			if err != nil {
				return err
			}
			return s.endSession(ctx, tx, tenant, p, audit.User(p.UserID), "user.logout")
		})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err == nil {
			s.endAtKeycloak(ctx, tenant, p, sealed)
		}
	}
	s.setCookie(w, sessionCookie, "", -1)
	redirect(w, r, "/")
	return nil
}

func (s *Service) endAtKeycloak(ctx context.Context, tenant tenancy.Tenant, p Principal, sealed []byte) {
	token, err := s.keys.Open(sealed, refreshPurpose(p.SessionID))
	if err == nil {
		var realm *realm
		if realm, err = s.realms.get(ctx, tenant.Slug); err == nil {
			err = realm.end(ctx, string(token))
		}
	}
	if err != nil && !errors.Is(err, errRefused) { // refused: it had already ended
		s.log.WarnContext(ctx, "cannot end the Keycloak session", "tenant", tenant.Slug, "error", err)
	}
}

func (s *Service) me(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	p, t := From(ctx), tenancy.From(ctx)
	permissions := []string{}
	err := s.db.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		for _, permission := range access.Permissions {
			ok, err := access.Can(ctx, tx, t.ID, p.UserID, permission, nil)
			if err != nil {
				return err
			}
			if ok {
				permissions = append(permissions, permission)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"user":   map[string]string{"id": p.UserID.String(), "email": p.Email, "name": p.Name},
		"tenant": map[string]string{"slug": t.Slug, "name": t.Name},
		// For the website, to show only what works. Every request is checked again.
		"permissions": permissions,
	})
	return nil
}

func (s *Service) loginState(r *http.Request, tenant tenancy.Tenant) (l loginState, ok bool) {
	cookie, err := r.Cookie(s.cookieName(loginCookie))
	if err != nil {
		return l, false
	}
	sealed, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil {
		return l, false
	}
	b, err := s.keys.Open(sealed, loginPurpose(tenant))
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
func (s *Service) cookieName(name string) string {
	if s.base.Scheme == "https" {
		return "__Host-" + name
	}
	return name
}

func (s *Service) setCookie(w http.ResponseWriter, name, value string, life time.Duration) {
	//nolint:gosec // not Secure only on http://localhost, see config
	c := &http.Cookie{Name: s.cookieName(name), Value: value, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: s.base.Scheme == "https", MaxAge: int(life.Seconds())}
	if life < 0 {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func (s *Service) toSignIn(w http.ResponseWriter, r *http.Request, reason string) {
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

func hash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func refreshPurpose(session uuid.UUID) string { return "refresh token of session " + session.String() }
func loginPurpose(t tenancy.Tenant) string    { return "login to tenant " + t.ID.String() }
