// Package provisioning creates and changes tenants. It is used by operators only and
// works with the database owner, who is not subject to Row Level Security.
package provisioning

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/pradiptac/officeflow/services/dms/internal/keycloak"
	"github.com/pradiptac/officeflow/services/dms/internal/login"
	"github.com/pradiptac/officeflow/services/dms/internal/organization"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
	"github.com/pradiptac/officeflow/services/dms/internal/platformlog"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
	"github.com/pradiptac/officeflow/services/dms/internal/tenants"
)

const invitationTime = 72 * time.Hour

const theme = "dms" // in deployments/keycloak

// Database is one connection, or a pool of them.
type Database interface {
	Begin(context.Context) (pgx.Tx, error)
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// Service holds what provisioning needs.
type Service struct {
	DB        Database
	Actor     platformlog.Actor // who does it: tenantctl or the provisioner
	Keycloak  *keycloak.Admin
	Base      *url.URL
	RealmsURL string
	AdminURL  string // where Keycloak is administered, if that is not the public address
	Keys      *secret.Keys
	FileKeys  *secret.Keys // for the service account that works with files
	// For the service account that can destroy files.
	DestroyKeys  *secret.Keys
	PlatformKeys *secret.Keys // for the login of operators
	SMTP         map[string]string
}

// Create sets up a tenant with its realm and first administrator. After an
// interruption it can be repeated and continues where it stopped.
func (s *Service) Create(ctx context.Context, slug, name, email string) error {
	email, err := organization.CleanEmail(email)
	if err != nil {
		return errors.New("the email address is not valid")
	}
	tenant, status, err := s.ensureTenant(ctx, slug, name)
	if err != nil {
		return err
	}
	if status == "suspended" {
		return fmt.Errorf("tenant %s is suspended", slug)
	}
	if err := s.syncRealm(ctx, slug, name); err != nil {
		return err
	}
	account, err := s.Keycloak.EnsureAccount(ctx, slug, email)
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if err := s.ensureAdministrator(ctx, tx, tenant, slug, email, account.ID); err != nil {
			return err
		}
		_, err := tenants.SetStatus(ctx, tx, tenant, s.Actor, "", "active", "provisioning")
		return err
	})
	if err != nil {
		return err
	}
	if !account.NeedsPassword() {
		return nil
	}
	return s.sendInvitation(ctx, slug, account.ID)
}

func (s *Service) sendInvitation(ctx context.Context, slug, account string) error {
	return s.Keycloak.SendInvitation(ctx, slug, account, login.ClientID, tenancy.URL(s.Base, slug, "/"), invitationTime, false)
}

func (s *Service) ensureTenant(ctx context.Context, slug, name string) (id uuid.UUID, status string, err error) {
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO tenants (id, slug, name) VALUES ($1, $2, $3) ON CONFLICT (slug) DO NOTHING`, uuid.NewV7(), slug, name)
		if err != nil {
			return fmt.Errorf("create tenant: %w", err)
		}
		var existing string
		if err := tx.QueryRow(ctx, `SELECT id, name, status FROM tenants WHERE slug = $1`, slug).Scan(&id, &existing, &status); err != nil {
			return err
		}
		if existing != name {
			return fmt.Errorf("tenant %s exists with the name %q", slug, existing)
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		return s.record(ctx, tx, id, "tenant.created", nil)
	})
	return id, status, err
}

// ensureAdministrator makes sure the person exists and has the administrator role. For an
// existing tenant this also helps when nobody can manage it any more.
func (s *Service) ensureAdministrator(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, slug, email, subject string) error {
	user, status, created, err := organization.AddUser(ctx, tx, tenant, email)
	if err != nil {
		return err
	}
	if status == "disabled" {
		return errors.New("this user is disabled")
	}
	if err := organization.Link(ctx, tx, tenant, s.RealmsURL+"/"+slug, subject, user); err != nil {
		return err
	}
	event := platformlog.Event{Actor: s.Actor, Tenant: tenant, Action: "user.invited", ResourceType: "user", ResourceID: user.String()}
	if created {
		if err := platformlog.Write(ctx, tx, event); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO roles (id, tenant_id, name, administrator) VALUES ($1, $2, 'Administrator', true) ON CONFLICT DO NOTHING`, uuid.NewV7(), tenant); err != nil {
		return err
	}
	var role uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT id FROM roles WHERE tenant_id = $1 AND administrator`, tenant).Scan(&role); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO role_grants (id, tenant_id, role_id, user_id) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`, uuid.NewV7(), tenant, role, user)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	event.Action, event.ResourceType, event.ResourceID = "role.granted", "role", role.String()
	event.Details = map[string]any{"user_id": user, "effect": "allow"}
	return platformlog.Write(ctx, tx, event)
}

// record notes that somebody has done this to a tenant from outside.
func (s *Service) record(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, action string, details map[string]any) error {
	return platformlog.Write(ctx, tx, platformlog.Event{Actor: s.Actor, Tenant: tenant, Action: action, Details: details})
}

// Suspend locks everybody out at once. Data and realm stay.
func (s *Service) Suspend(ctx context.Context, slug string) error {
	return s.change(ctx, slug, "suspended", "active")
}

// Activate ends a suspension. Users have to log in again.
func (s *Service) Activate(ctx context.Context, slug string) error {
	return s.change(ctx, slug, "active", "suspended")
}

func (s *Service) change(ctx context.Context, slug, to, from string) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var id uuid.UUID
		var status string
		err := tx.QueryRow(ctx, `SELECT id, status FROM tenants WHERE slug = $1 FOR UPDATE`, slug).Scan(&id, &status)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("there is no tenant %s", slug)
		}
		if err != nil {
			return err
		}
		if status != to && status != from {
			return fmt.Errorf("tenant %s is %s", slug, status)
		}
		_, err = tenants.SetStatus(ctx, tx, id, s.Actor, "", to, from)
		return err
	})
}

// Tenant is one line of the tenant list.
type Tenant struct {
	Slug, Name, Status, Files string
	Stored, Quota             int64 // bytes
}

// List returns all tenants.
func (s *Service) List(ctx context.Context) ([]Tenant, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT t.slug, t.name, t.status, coalesce(f.endpoint, 'no files'), coalesce(u.bytes, 0), coalesce(f.quota, 0)
		FROM tenants t LEFT JOIN file_platforms f ON f.tenant_id = t.id LEFT JOIN storage_usage u ON u.tenant_id = t.id ORDER BY t.slug`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Tenant])
}

// Sync brings all realms up to date, for example after a secret changed.
func (s *Service) Sync(ctx context.Context) error {
	all, err := s.List(ctx)
	if err != nil {
		return err
	}
	var errs []error
	if s.AdminURL != "" {
		if err := s.Keycloak.SetAddress(ctx, "master", s.AdminURL); err != nil {
			errs = append(errs, fmt.Errorf("the administration of Keycloak: %w", err))
		}
	}
	var operators bool
	if err := s.DB.QueryRow(ctx, `SELECT EXISTS (SELECT FROM operators)`).Scan(&operators); err != nil {
		return err
	}
	if operators {
		if err := s.syncPlatformRealm(ctx); err != nil {
			errs = append(errs, fmt.Errorf("the platform: %w", err))
		}
	}
	for _, t := range all {
		if err := s.syncRealm(ctx, t.Slug, t.Name); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", t.Slug, err))
		}
	}
	return errors.Join(errs...)
}

// realmSettings are the same for tenants and for the platform.
func (s *Service) realmSettings(name string, idle, life time.Duration) map[string]any {
	smtp := maps.Clone(s.SMTP)
	if smtp != nil {
		smtp["fromDisplayName"] = name
	}
	//nolint:gosec // a password policy, not a password
	return map[string]any{
		"enabled": true, "displayName": name, "loginTheme": theme, "emailTheme": theme, "sslRequired": "external",
		"registrationAllowed": false, "resetPasswordAllowed": true, "loginWithEmailAllowed": true, "duplicateEmailsAllowed": false,
		"bruteForceProtected": true, "passwordPolicy": "length(12) and notUsername(undefined) and notEmail(undefined)",
		"accessTokenLifespan": 300, "actionTokenGeneratedByUserLifespan": 1800, // for the link to a new password: some emails take a while
		"ssoSessionIdleTimeout": int(idle.Seconds()), "ssoSessionMaxLifespan": int(life.Seconds()),
		"smtpServer": smtp,
	}
}

func (s *Service) syncRealm(ctx context.Context, slug, name string) error {
	err := s.Keycloak.EnsureRealm(ctx, slug, s.realmSettings(name, 2*time.Hour, 12*time.Hour))
	if err != nil {
		return err
	}
	if err := s.Keycloak.LockEmail(ctx, slug); err != nil {
		return err
	}
	jwks, err := keycloak.PublicJWKS(s.Keys)
	if err != nil {
		return err
	}
	accounts, err := s.Keycloak.EnsureClient(ctx, slug, keycloak.AccountsClient, map[string]any{
		"name": "DMS account management", "enabled": true, "protocol": "openid-connect", "publicClient": false,
		"standardFlowEnabled": false, "implicitFlowEnabled": false, "directAccessGrantsEnabled": false, "serviceAccountsEnabled": true,
		"fullScopeAllowed": false, "clientAuthenticatorType": "client-jwt", "attributes": signature(jwks, nil),
	})
	if err != nil {
		return err
	}
	if err := s.Keycloak.AllowAccounts(ctx, slug, accounts); err != nil {
		return err
	}
	if err := s.syncLogin(ctx, slug, s.Keys); err != nil {
		return err
	}
	return s.syncFileAccounts(ctx, slug)
}

// syncLogin prepares the client with which the DMS lets people log in.
func (s *Service) syncLogin(ctx context.Context, realm string, keys *secret.Keys) error {
	jwks, err := keycloak.PublicJWKS(keys)
	if err != nil {
		return err
	}
	_, err = s.Keycloak.EnsureClient(ctx, realm, login.ClientID, map[string]any{
		"name": "DMS", "enabled": true, "protocol": "openid-connect", "publicClient": false,
		"standardFlowEnabled": true, "implicitFlowEnabled": false, "directAccessGrantsEnabled": false, "serviceAccountsEnabled": false,
		"fullScopeAllowed": false, "clientAuthenticatorType": "client-jwt", "attributes": signature(jwks, map[string]string{"pkce.code.challenge.method": "S256"}),
		"baseUrl":      tenancy.URL(s.Base, realm, "/"), // the way on from a page that says that something did not work
		"redirectUris": []string{tenancy.URL(s.Base, realm, login.CallbackPath), tenancy.URL(s.Base, realm, "/")},
		"webOrigins":   []string{},
	})
	return err
}

// signature makes Keycloak accept only a client that signs with its own key.
func signature(jwks string, more map[string]string) map[string]string {
	a := map[string]string{"use.jwks.string": "true", "jwks.string": strings.TrimSpace(jwks), "use.jwks.url": "false", "token.endpoint.auth.signing.alg": "EdDSA"}
	maps.Copy(a, more)
	return a
}

// syncFileAccounts prepares the service accounts for OpenCloud (ADR-008, ADR-016, ADR-033).
func (s *Service) syncFileAccounts(ctx context.Context, slug string) error {
	signed := func(keys *secret.Keys) (map[string]any, error) {
		jwks, err := keycloak.PublicJWKS(keys)
		return map[string]any{"clientAuthenticatorType": "client-jwt", "attributes": signature(jwks, nil)}, err
	}
	daily, err := signed(s.FileKeys)
	if err != nil {
		return err
	}
	destroys, err := signed(s.DestroyKeys)
	if err != nil {
		return err
	}
	// Keycloak makes this password. Only an operator can read it, and nobody stores it.
	password := map[string]any{"clientAuthenticatorType": "client-secret"}
	for _, account := range []struct {
		client, role string
		login        map[string]any
	}{
		{keycloak.FilesClient, "opencloudUser", daily},
		{keycloak.DestroyClient, "opencloudUser", destroys},
		{keycloak.SpacesClient, "opencloudSpaceAdmin", password},
	} {
		settings := map[string]any{
			"name": "DMS files", "enabled": true, "protocol": "openid-connect", "publicClient": false,
			"standardFlowEnabled": false, "implicitFlowEnabled": false, "directAccessGrantsEnabled": false, "serviceAccountsEnabled": true,
			"fullScopeAllowed": true, // the token must name the role below
			"protocolMappers": []any{
				map[string]any{"name": "audience", "protocol": "openid-connect", "protocolMapper": "oidc-audience-mapper",
					"config": map[string]string{"included.custom.audience": "opencloud-" + slug, "access.token.claim": "true"}},
				map[string]any{"name": "name", "protocol": "openid-connect", "protocolMapper": "oidc-hardcoded-claim-mapper",
					"config": map[string]string{"claim.name": "name", "claim.value": account.client, "jsonType.label": "String", "access.token.claim": "true"}},
			},
		}
		maps.Copy(settings, account.login)
		id, err := s.Keycloak.EnsureClient(ctx, slug, account.client, settings)
		if err != nil {
			return err
		}
		if err := s.Keycloak.GiveRealmRole(ctx, slug, id, account.role); err != nil {
			return err
		}
	}
	return nil
}
