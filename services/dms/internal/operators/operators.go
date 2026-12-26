// Package operators logs in the people who run the platform (ADR-035). They have a realm of
// their own in Keycloak with a second factor, and accounts that only tenantctl creates. They
// are not users of any tenant.
package operators

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/login"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/limit"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/platformlog"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

// Name is the realm of the operators and the first part of their address. No tenant can have it.
const Name = "platform"

// SessionTime is shorter than for the people of tenants. Then a new login is needed.
const SessionTime = 8 * time.Hour

// Operator is somebody who runs the platform.
type Operator struct {
	ID        uuid.UUID `json:"id"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	sessionID uuid.UUID
}

// Service handles their logins and sessions.
type Service struct {
	db    *postgres.DB
	place login.Place
	host  string
	login *login.Client
	log   *slog.Logger

	Limits *limit.Limiter // nil: everybody can send as much as they like
}

// New returns the service. The database role must be dms_platform.
func New(db *postgres.DB, base *url.URL, client *login.Client, log *slog.Logger) *Service {
	place := login.Place{Realm: Name, Name: "the platform", URL: func(path string) string { return tenancy.URL(base, Name, path) }}
	return &Service{db: db, place: place, host: Name + "." + base.Host, login: client, log: log}
}

// Routes returns the endpoints of this package.
func (s *Service) Routes() []httpapi.Route {
	return []httpapi.Route{
		{Pattern: "GET /api/v1/auth/login", Access: httpapi.Tenant, Handler: s.begin},
		{Pattern: "GET " + login.CallbackPath, Access: httpapi.Tenant, Handler: s.callback},
		{Pattern: "POST /api/v1/auth/logout", Access: httpapi.Tenant, Handler: s.logout},
		{Pattern: "GET /api/v1/platform/me", Handler: s.me},
		{Pattern: "GET /api/v1/platform/events", Handler: s.events},
	}
}

type ctxKey struct{}

// From returns who is logged in. It panics on routes without a session.
func From(ctx context.Context) Operator { return ctx.Value(ctxKey{}).(Operator) }

var (
	errNotLoggedIn = &httpapi.Problem{Status: http.StatusUnauthorized, Code: "NOT_LOGGED_IN", Message: "Please sign in."}
	errUnavailable = &httpapi.Problem{Status: http.StatusServiceUnavailable, Code: "IDENTITY_UNAVAILABLE", Message: "Sign-in is not available right now. Please try again in a few minutes."}
)

// Guard finds out who is logged in before a handler runs. For this program, access "Tenant"
// means the address of the platform without a login. Under every other host name there is nothing.
func (s *Service) Guard(access httpapi.Access, next httpapi.Handler) httpapi.Handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		session, known := s.login.Session(r)
		if access != httpapi.Session || !known {
			if err := s.Limits.Stranger(w, r); err != nil {
				return err
			}
		}
		if access == httpapi.Public {
			return next(w, r)
		}
		if r.Host != s.host {
			return httpapi.ErrNotFound
		}
		if access == httpapi.Tenant {
			return next(w, r)
		}
		if !known {
			return errNotLoggedIn
		}
		if err := s.Limits.Session(w, r, Name, session); err != nil {
			return err
		}
		operator, err := s.authenticate(r.Context(), session)
		if errors.Is(err, errNotLoggedIn) {
			s.Limits.Unknown(r)
		}
		if err != nil {
			return err
		}
		return next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, operator)))
	}
}

func (s *Service) authenticate(ctx context.Context, token []byte) (o Operator, err error) {
	var stale bool
	var refresh []byte // set if this request has to ask Keycloak
	err = s.db.InPlatform(ctx, func(tx pgx.Tx) error {
		var due bool
		err := tx.QueryRow(ctx, `
			SELECT s.id, o.id, o.email, o.display_name, s.verified_at < now() - $2::interval, s.next_check_at <= now()
			FROM operator_sessions s JOIN operators o ON o.id = s.operator_id
			WHERE s.token_hash = $1 AND s.expires_at > now() AND o.active`, token, login.GraceTime).
			Scan(&o.sessionID, &o.ID, &o.Email, &o.Name, &stale, &due)
		if err != nil || !due {
			return err
		}
		// Only one of several parallel requests gets the row; the others continue.
		err = tx.QueryRow(ctx, `UPDATE operator_sessions SET next_check_at = now() + $2::interval
			WHERE id = $1 AND next_check_at <= now() RETURNING refresh_token`, o.sessionID, login.RetryInterval).Scan(&refresh)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return o, errNotLoggedIn
	}
	if err != nil {
		return o, err
	}
	if refresh != nil {
		switch err := s.verify(ctx, o, refresh); {
		case err == nil:
			stale = false
		case errors.Is(err, login.ErrRefused):
			return o, errNotLoggedIn
		case errors.Is(err, login.ErrUnreachable):
			s.log.WarnContext(ctx, "cannot verify a session", "error", err)
		default:
			return o, err
		}
	}
	if stale {
		return o, errUnavailable
	}
	return o, nil
}

// verify asks Keycloak whether the login is still valid, and ends the session if not.
func (s *Service) verify(ctx context.Context, o Operator, sealed []byte) error {
	ctx = context.WithoutCancel(ctx) // finish even if the browser goes away; every step has a time limit
	next, refused := s.login.Confirm(ctx, s.place, o.sessionID, sealed)
	if refused != nil && !errors.Is(refused, login.ErrRefused) {
		return refused
	}
	err := s.db.InPlatform(ctx, func(tx pgx.Tx) error {
		if refused != nil {
			return end(ctx, tx, o, platformlog.System, "operator.session_ended")
		}
		_, err := tx.Exec(ctx, `UPDATE operator_sessions SET refresh_token = $2, verified_at = now(), next_check_at = now() + $3::interval WHERE id = $1`,
			o.sessionID, next, login.CheckInterval)
		return err
	})
	return errors.Join(refused, err)
}

func end(ctx context.Context, tx pgx.Tx, o Operator, by platformlog.Actor, action string) error {
	tag, err := tx.Exec(ctx, `DELETE FROM operator_sessions WHERE id = $1`, o.sessionID)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return platformlog.Write(ctx, tx, platformlog.Event{Actor: by, Action: action, Details: map[string]any{"operator": o.ID}})
}

func (s *Service) begin(w http.ResponseWriter, r *http.Request) error {
	return s.login.Begin(w, r, s.place)
}

func (s *Service) callback(w http.ResponseWriter, r *http.Request) error {
	return s.login.Finish(w, r, s.place, SessionTime, func(id login.Identity) (string, error) {
		old, _ := s.login.Session(r) // the browser forgets it now
		return s.start(r.Context(), id, old)
	})
}

func (s *Service) start(ctx context.Context, id login.Identity, old []byte) (string, error) {
	token, session := login.NewToken(), uuid.NewV7()
	denied := false
	err := s.db.InPlatform(ctx, func(tx pgx.Tx) error {
		var operator uuid.UUID
		err := tx.QueryRow(ctx, `UPDATE operators SET display_name = coalesce(nullif($2, ''), display_name), updated_at = now()
			WHERE subject = $1 AND active RETURNING id`, id.Subject, id.Name).Scan(&operator)
		if errors.Is(err, pgx.ErrNoRows) {
			denied = true
			return platformlog.Write(ctx, tx, platformlog.Event{Actor: platformlog.System, Action: "operator.login", Denied: true, Details: map[string]any{"account": id.Subject}})
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM operator_sessions WHERE operator_id = $1 AND expires_at <= now() OR token_hash = $2`, operator, old); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO operator_sessions (id, operator_id, token_hash, refresh_token, expires_at, next_check_at)
			VALUES ($1, $2, $3, $4, now() + $5::interval, now() + $6::interval)`,
			session, operator, login.Hash(token), s.login.Seal(id.Refresh, session), SessionTime, login.CheckInterval); err != nil {
			return err
		}
		return platformlog.Write(ctx, tx, platformlog.Event{Actor: platformlog.Operator(operator), Action: "operator.login"})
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
	ctx := r.Context()
	if token, ok := s.login.Session(r); ok {
		var o Operator
		var sealed []byte
		err := s.db.InPlatform(ctx, func(tx pgx.Tx) error {
			err := tx.QueryRow(ctx, `SELECT id, operator_id, refresh_token FROM operator_sessions WHERE token_hash = $1 FOR UPDATE`, token).
				Scan(&o.sessionID, &o.ID, &sealed)
			if err != nil {
				return err
			}
			return end(ctx, tx, o, platformlog.Operator(o.ID), "operator.logout")
		})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err == nil {
			s.login.End(ctx, s.place, o.sessionID, sealed)
		}
	}
	s.login.Leave(w, r)
	return nil
}

func (s *Service) me(w http.ResponseWriter, r *http.Request) error {
	httpapi.WriteJSON(w, http.StatusOK, From(r.Context()))
	return nil
}

// Event is one entry of the log of the platform.
type Event struct {
	ID         uuid.UUID       `json:"id"`
	OccurredAt time.Time       `json:"occurred_at"`
	ActorKind  string          `json:"actor_kind"` // operator, command, system
	ActorName  string          `json:"actor_name"`
	Action     string          `json:"action"`
	TenantID   *uuid.UUID      `json:"tenant_id"`
	TenantName string          `json:"tenant_name"`
	About      string          `json:"about"` // name of the operator that it concerns, if any
	Outcome    string          `json:"outcome"`
	Details    json.RawMessage `json:"details"`
}

// events lists the log of the platform, the newest entries first.
func (s *Service) events(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	limit, after, err := httpapi.Page(r)
	if err != nil {
		return err
	}
	var last *uuid.UUID
	if after != "" {
		id, err := uuid.Parse(after)
		if err != nil {
			return httpapi.Invalid("cursor is not valid.")
		}
		last = &id
	}
	tenant, err := httpapi.QueryID(r, "tenant")
	if err != nil {
		return err
	}
	var events []Event
	err = s.db.InPlatform(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT l.id, l.occurred_at, l.actor_kind, coalesce(nullif(o.display_name, ''), o.email, ''), l.action, l.tenant_id, coalesce(t.name, ''), coalesce(nullif(x.display_name, ''), x.email, ''), l.outcome, l.details
			FROM platform_logs l LEFT JOIN operators o ON o.id = l.operator_id LEFT JOIN tenants t ON t.id = l.tenant_id
				LEFT JOIN operators x ON x.id::text = l.details->>'operator'
			WHERE ($1::uuid IS NULL OR l.id < $1) AND ($2::uuid IS NULL OR l.tenant_id = $2) ORDER BY l.id DESC LIMIT $3`, last, tenant, limit+1)
		if err != nil {
			return err
		}
		events, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Event])
		return err
	})
	if err != nil {
		return err
	}
	events, next := httpapi.Cut(events, limit, func(e Event) string { return e.ID.String() })
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"events": events, "next_cursor": next})
	return nil
}
