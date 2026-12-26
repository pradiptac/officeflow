// Package identity logs users in through Keycloak and keeps their sessions.
//
// The browser gets a random session token and nothing else. PostgreSQL stores only
// its hash. The refresh token of Keycloak is stored encrypted; it is used to ask
// regularly whether the login is still valid.
package identity

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/audit"
	"github.com/pradiptac/officeflow/services/dms/internal/login"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/limit"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

const sessionTime = 12 * time.Hour // then a new login is needed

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
	login   *login.Client
	log     *slog.Logger
	Limits  *limit.Limiter // nil: everybody can send as much as they like
}

// New returns the service. realmsURL is the Keycloak address that ends in /realms.
func New(db *postgres.DB, tenants *tenancy.Directory, base *url.URL, realmsURL string, keys *secret.Keys, log *slog.Logger) *Service {
	return &Service{db: db, tenants: tenants, base: base, login: login.New(realmsURL, keys, base.Scheme == "https", log), log: log}
}

// Routes returns the endpoints of this package.
func (s *Service) Routes() []httpapi.Route {
	return []httpapi.Route{
		{Pattern: "GET /api/v1/auth/login", Access: httpapi.Tenant, Handler: s.begin},
		{Pattern: "GET " + login.CallbackPath, Access: httpapi.Tenant, Handler: s.callback},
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
		return func(w http.ResponseWriter, r *http.Request) error {
			if err := s.Limits.Stranger(w, r); err != nil {
				return err
			}
			return next(w, r)
		}
	}
	return func(w http.ResponseWriter, r *http.Request) error {
		session, known := s.login.Session(r)
		if access == httpapi.Tenant || !known {
			if err := s.Limits.Stranger(w, r); err != nil {
				return err
			}
		}
		tenant, err := s.tenants.ForRequest(r)
		if err != nil {
			return err
		}
		ctx := tenancy.With(r.Context(), tenant)
		if access != httpapi.Tenant { // every other value needs a session
			if !known {
				return errNotLoggedIn
			}
			if err := s.Limits.Session(w, r, tenant.ID.String(), session); err != nil {
				return err
			}
			user, err := s.authenticate(ctx, tenant, session)
			if errors.Is(err, errNotLoggedIn) {
				s.Limits.Unknown(r)
			}
			if err != nil {
				return err
			}
			if err := s.Limits.Tenant(w, r, tenant.ID); err != nil {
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

func (s *Service) authenticate(ctx context.Context, tenant tenancy.Tenant, token []byte) (Principal, error) {
	var p Principal
	var stale bool
	var refresh []byte // set if this request has to ask Keycloak
	err := s.db.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		var due bool
		err := tx.QueryRow(ctx, `
			SELECT s.id, u.id, u.email, u.display_name, s.verified_at < now() - $3::interval, s.next_check_at <= now()
			FROM sessions s JOIN users u ON u.tenant_id = s.tenant_id AND u.id = s.user_id
			WHERE s.tenant_id = $1 AND s.token_hash = $2 AND s.expires_at > now() AND u.status = 'active'`,
			tenant.ID, token, login.GraceTime).Scan(&p.SessionID, &p.UserID, &p.Email, &p.Name, &stale, &due)
		if err != nil || !due {
			return err
		}
		// Only one of several parallel requests gets the row; the others continue.
		err = tx.QueryRow(ctx, `
			UPDATE sessions SET next_check_at = now() + $3::interval
			WHERE tenant_id = $1 AND id = $2 AND next_check_at <= now() RETURNING refresh_token`,
			tenant.ID, p.SessionID, login.RetryInterval).Scan(&refresh)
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
		case errors.Is(err, login.ErrRefused):
			return Principal{}, errNotLoggedIn
		case errors.Is(err, login.ErrUnreachable):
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
	next, refused := s.login.Confirm(ctx, s.place(tenant), p.SessionID, sealed)
	if refused != nil && !errors.Is(refused, login.ErrRefused) {
		return refused
	}
	err := s.db.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		if refused != nil {
			return s.endSession(ctx, tx, tenant, p, audit.System, "user.session_ended")
		}
		_, err := tx.Exec(ctx, `
			UPDATE sessions SET refresh_token = $3, verified_at = now(), next_check_at = now() + $4::interval
			WHERE tenant_id = $1 AND id = $2`, tenant.ID, p.SessionID, next, login.CheckInterval)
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

func (s *Service) place(t tenancy.Tenant) login.Place {
	return login.Place{Realm: t.Slug, Name: "tenant " + t.ID.String(), URL: func(path string) string { return tenancy.URL(s.base, t.Slug, path) }}
}

func (s *Service) begin(w http.ResponseWriter, r *http.Request) error {
	return s.login.Begin(w, r, s.place(tenancy.From(r.Context())))
}

func (s *Service) callback(w http.ResponseWriter, r *http.Request) error {
	ctx, tenant := r.Context(), tenancy.From(r.Context())
	return s.login.Finish(w, r, s.place(tenant), sessionTime, func(id login.Identity) (string, error) {
		old, _ := s.login.Session(r) // the browser forgets it now
		return s.startSession(ctx, tenant, id, old)
	})
}

func (s *Service) startSession(ctx context.Context, tenant tenancy.Tenant, id login.Identity, old []byte) (string, error) {
	token, session := login.NewToken(), uuid.NewV7()
	denied := false
	err := s.db.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		var user uuid.UUID
		var status string
		err := tx.QueryRow(ctx, `
			SELECT u.id, u.status FROM identity_links l JOIN users u ON u.tenant_id = l.tenant_id AND u.id = l.user_id
			WHERE l.tenant_id = $1 AND l.issuer = $2 AND l.subject = $3 FOR UPDATE OF u`, tenant.ID, id.Issuer, id.Subject).Scan(&user, &status)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err != nil || status == "disabled" {
			denied = true
			return audit.Write(ctx, tx, audit.Event{Tenant: tenant.ID, Actor: audit.System, Action: "user.login", ResourceType: "identity", ResourceID: id.Subject, Denied: true})
		}
		if _, err := tx.Exec(ctx, `
			UPDATE users SET status = 'active', display_name = coalesce(nullif($3, ''), display_name), updated_at = now()
			WHERE tenant_id = $1 AND id = $2 AND (status <> 'active' OR display_name <> coalesce(nullif($3, ''), display_name))`,
			tenant.ID, user, id.Name); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE tenant_id = $1 AND (user_id = $2 AND expires_at <= now() OR token_hash = $3)`, tenant.ID, user, old); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO sessions (id, tenant_id, user_id, token_hash, refresh_token, expires_at, next_check_at)
			VALUES ($1, $2, $3, $4, $5, now() + $6::interval, now() + $7::interval)`,
			session, tenant.ID, user, login.Hash(token), s.login.Seal(id.Refresh, session), sessionTime, login.CheckInterval); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Event{Tenant: tenant.ID, Actor: audit.User(user), Action: "user.login", ResourceType: "user", ResourceID: user.String()})
	})
	if err != nil {
		return "", fmt.Errorf("start session: %w", err)
	}
	if denied {
		return "", login.ErrNoAccount
	}
	return token, nil
}

// logout works without a valid session too, so that leaving is always possible.
func (s *Service) logout(w http.ResponseWriter, r *http.Request) error {
	ctx, tenant := r.Context(), tenancy.From(r.Context())
	if token, ok := s.login.Session(r); ok {
		var p Principal
		var sealed []byte
		err := s.db.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
			err := tx.QueryRow(ctx, `SELECT id, user_id, refresh_token FROM sessions WHERE tenant_id = $1 AND token_hash = $2 FOR UPDATE`,
				tenant.ID, token).Scan(&p.SessionID, &p.UserID, &sealed)
			if err != nil {
				return err
			}
			return s.endSession(ctx, tx, tenant, p, audit.User(p.UserID), "user.logout")
		})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err == nil {
			s.login.End(ctx, s.place(tenant), p.SessionID, sealed)
		}
	}
	s.login.Leave(w, r)
	return nil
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
