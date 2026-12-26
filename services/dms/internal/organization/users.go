package organization

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/login"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

const (
	invitationTime     = 72 * time.Hour
	invitationsPerHour = 200 // per tenant, against misuse for sending mail
)

type user struct {
	ID        uuid.UUID `json:"id"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *Service) listUsers(w http.ResponseWriter, r *http.Request) error {
	limit, after, err := httpapi.Page(r)
	if err != nil {
		return err
	}
	department, err := httpapi.QueryID(r, "department")
	if err != nil {
		return err
	}
	group, err := httpapi.QueryID(r, "group")
	if err != nil {
		return err
	}
	var users []user
	err = s.read(r, func(c call) error {
		rows, err := c.Query(c, `
			SELECT id, email, display_name, status, created_at FROM users u
			WHERE tenant_id = $1 AND lower(email) > $2
				AND ($3 = '' OR strpos(lower(display_name), lower($3)) > 0 OR strpos(lower(email), lower($3)) > 0)
				AND ($4::uuid IS NULL OR EXISTS (SELECT FROM department_members m WHERE m.tenant_id = $1 AND m.department_id = $4 AND m.user_id = u.id))
				AND ($5::uuid IS NULL OR EXISTS (SELECT FROM group_members m WHERE m.tenant_id = $1 AND m.group_id = $5 AND m.user_id = u.id))
			ORDER BY lower(email) LIMIT $6`, c.tenant, after, r.URL.Query().Get("q"), department, group, limit+1)
		if err != nil {
			return err
		}
		users, err = pgx.CollectRows(rows, pgx.RowToStructByPos[user])
		return err
	})
	if err != nil {
		return err
	}
	users, next := httpapi.Cut(users, limit, func(u user) string { return strings.ToLower(u.Email) })
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"users": users, "next_cursor": next})
	return nil
}

func (s *Service) getUser(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var found user
	err = s.read(r, func(c call) error {
		rows, err := c.Query(c, `SELECT id, email, display_name, status, created_at FROM users WHERE tenant_id = $1 AND id = $2`, c.tenant, id)
		if err != nil {
			return err
		}
		found, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[user])
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.ErrNotFound
	}
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, found)
	return nil
}

// CleanEmail checks an email address and gives it the form in which it is stored.
func CleanEmail(email string) (string, error) {
	a, err := mail.ParseAddress(email)
	if err != nil || a.Address != email || len(email) > 254 {
		return "", httpapi.Invalid("The email address is not valid.")
	}
	return strings.ToLower(email), nil
}

// AddUser returns the user with this email address and adds them if they are new.
func AddUser(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, email string) (id uuid.UUID, status string, created bool, err error) {
	tag, err := tx.Exec(ctx, `INSERT INTO users (id, tenant_id, email) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, uuid.NewV7(), tenant, email)
	if err != nil {
		return id, "", false, err
	}
	err = tx.QueryRow(ctx, `SELECT id, status FROM users WHERE tenant_id = $1 AND lower(email) = lower($2)`, tenant, email).Scan(&id, &status)
	return id, status, tag.RowsAffected() == 1, err
}

// Link ties a Keycloak account to a user, permanently.
func Link(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, issuer, subject string, user uuid.UUID) error {
	if _, err := tx.Exec(ctx, `INSERT INTO identity_links (tenant_id, issuer, subject, user_id) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
		tenant, issuer, subject, user); err != nil {
		return err
	}
	var linked uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT user_id FROM identity_links WHERE tenant_id = $1 AND issuer = $2 AND subject = $3`, tenant, issuer, subject).Scan(&linked); err != nil {
		return err
	}
	if linked != user {
		return errors.New("this login already belongs to another user")
	}
	return nil
}

// invite adds a user and sends the link to set a password. Repeating it continues after
// a failure and sends the mail again.
func (s *Service) invite(w http.ResponseWriter, r *http.Request) error {
	var in struct{ Email string }
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	email, err := CleanEmail(in.Email)
	if err != nil {
		return err
	}
	var invited user
	err = s.change(r, func(c call) error { //nolint:contextcheck // call is the context
		if err := c.require(access.ManageUsers); err != nil {
			return err
		}
		id, status, created, err := AddUser(c, c.Tx, c.tenant, email)
		if err != nil {
			return err
		}
		if created {
			if err := c.roomForPeople(); err != nil {
				return err
			}
		}
		if status != "invited" {
			return conflict("USER_EXISTS", "This person already has an account here.")
		}
		var total, same int
		err = c.QueryRow(c, `
			SELECT count(*), count(*) FILTER (WHERE resource_id = $2 AND occurred_at > now() - interval '1 minute')
			FROM audit_logs WHERE tenant_id = $1 AND action = 'user.invited' AND occurred_at > now() - interval '1 hour'`, c.tenant, id.String()).Scan(&total, &same)
		if err != nil {
			return err
		}
		if total >= invitationsPerHour || same > 0 {
			return &httpapi.Problem{Status: http.StatusTooManyRequests, Code: "TOO_MANY_INVITATIONS", Message: "Please wait before sending more invitations."}
		}
		if err := c.audit("user.invited", "user", id, nil); err != nil {
			return err
		}
		return c.QueryRow(c, `SELECT id, email, display_name, status, created_at FROM users WHERE tenant_id = $1 AND id = $2`, c.tenant, id).
			Scan(&invited.ID, &invited.Email, &invited.Name, &invited.Status, &invited.CreatedAt)
	})
	if err != nil {
		return err
	}

	// No transaction stays open while Keycloak works.
	ctx, tenant := r.Context(), tenancy.From(r.Context())
	accounts := s.accounts(tenant)
	account, err := accounts.EnsureAccount(ctx, tenant.Slug, email)
	if err != nil {
		return s.invitationFailed(ctx, tenant, err)
	}
	err = s.db.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		return Link(ctx, tx, tenant.ID, s.realmsURL+"/"+tenant.Slug, account.ID, invited.ID)
	})
	if err != nil {
		return err
	}
	if account.NeedsPassword() {
		if err := accounts.SendInvitation(ctx, tenant.Slug, account.ID, login.ClientID, tenancy.URL(s.base, tenant.Slug, "/"), invitationTime, false); err != nil {
			return s.invitationFailed(ctx, tenant, err)
		}
	}
	httpapi.WriteJSON(w, http.StatusCreated, map[string]any{"user": invited, "mail_sent": account.NeedsPassword()})
	return nil
}

func (s *Service) invitationFailed(ctx context.Context, tenant tenancy.Tenant, err error) error {
	s.log.ErrorContext(ctx, "invitation failed", "request_id", httpapi.RequestID(ctx), "tenant", tenant.Slug, "error", err)
	return &httpapi.Problem{Status: http.StatusServiceUnavailable, Code: "INVITATION_NOT_SENT", Message: "The invitation could not be sent. Please try again in a few minutes."}
}

// people counts who is not disabled, and tells how many there may be; nil means no limit.
func (c call) people() (people int64, most *int64, err error) {
	return people, most, c.QueryRow(c, `SELECT (SELECT count(*) FROM users WHERE tenant_id = $1 AND status <> 'disabled'), most_people FROM tenants WHERE id = $1`, c.tenant).Scan(&people, &most)
}

// roomForPeople ends a change after which there would be too many. Changes of one tenant run one
// after the other, so two of them cannot take the last place.
func (c call) roomForPeople() error {
	people, most, err := c.people()
	if err != nil || most == nil || people <= *most {
		return err
	}
	return conflict("PEOPLE_LIMIT", fmt.Sprintf("Your organization can have no more than %d people. Disable somebody who has left, or ask the operator of this system for more.", *most))
}

func (s *Service) countPeople(w http.ResponseWriter, r *http.Request) error {
	var out struct {
		People     int64  `json:"people"`
		MostPeople *int64 `json:"most_people"`
	}
	err := s.read(r, func(c call) (err error) {
		if err := c.require(access.ManageUsers); err != nil {
			return err
		}
		out.People, out.MostPeople, err = c.people()
		return err
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, out)
	return nil
}

// changeUser disables or enables somebody. A disabled user is locked out at once.
func (s *Service) changeUser(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct{ Status string }
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	action, ok := map[string]string{"active": "user.enabled", "disabled": "user.disabled"}[in.Status]
	if !ok {
		return httpapi.Invalid("status must be active or disabled.")
	}
	err = s.change(r, func(c call) error {
		if err := c.require(access.ManageUsers); err != nil {
			return err
		}
		// Otherwise somebody without roles.manage could lock administrators out.
		if holds, err := access.HoldsRole(c, c.Tx, c.tenant, id); err != nil {
			return err
		} else if holds {
			if err := c.require(access.ManageRoles); err != nil {
				return err
			}
		}
		// Somebody who never logged in goes back to "invited".
		var before, after string
		err := c.QueryRow(c, `
			UPDATE users u SET updated_at = now(), status = CASE
				WHEN $3 = 'active' AND u.display_name = '' THEN 'invited' ELSE $3 END
			FROM (SELECT status FROM users WHERE tenant_id = $1 AND id = $2) old
			WHERE tenant_id = $1 AND id = $2 RETURNING old.status, u.status`, c.tenant, id, in.Status).Scan(&before, &after)
		if err != nil || before == after {
			return noRows(err)
		}
		if before == "disabled" {
			if err := c.roomForPeople(); err != nil {
				return err
			}
		}
		if after == "disabled" {
			if _, err := c.Exec(c, `DELETE FROM sessions WHERE tenant_id = $1 AND user_id = $2`, c.tenant, id); err != nil {
				return err
			}
		}
		return c.audit(action, "user", id, nil)
	})
	return noContent(w, err)
}

func noContent(w http.ResponseWriter, err error) error {
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
	}
	return err
}
