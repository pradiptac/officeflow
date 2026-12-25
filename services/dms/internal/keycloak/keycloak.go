// Package keycloak manages realms, login clients and accounts through the Keycloak
// administration interface.
package keycloak

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
)

// Admin acts with a service account. It must not be used by several goroutines.
type Admin struct {
	base        string
	issuer      string // where the service account logs in
	credentials func(url.Values) error
	http        *http.Client
	token       string
	renew       time.Time
}

// AccountsClient is the service account in the realm of a tenant with which the DMS
// manages the accounts of this tenant, and nothing else.
const AccountsClient = "dms-accounts"

// NewAdmin returns an operator that may create realms. realmsURL ends in /realms.
func NewAdmin(realmsURL, client, password string) *Admin {
	return newAdmin(realmsURL, "master", 30*time.Second, func(form url.Values) error {
		form.Set("client_id", client)
		form.Set("client_secret", password)
		return nil
	})
}

// NewAccounts returns access to the accounts of one tenant.
func NewAccounts(realmsURL, realm string, keys *secret.Keys) *Admin {
	return newAdmin(realmsURL, realm, 10*time.Second, func(form url.Values) error {
		return SignRequest(form, keys, AccountsClient, realmsURL+"/"+realm)
	})
}

func newAdmin(realmsURL, realm string, timeout time.Duration, credentials func(url.Values) error) *Admin {
	return &Admin{base: strings.TrimSuffix(realmsURL, "/realms"), issuer: realmsURL + "/" + realm, credentials: credentials, http: &http.Client{Timeout: timeout}}
}

// StatusError is an unexpected answer of Keycloak.
type StatusError struct {
	Status int
	Path   string
	Body   string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("keycloak answered %d for %s: %s", e.Status, e.Path, e.Body)
}

func hasStatus(err error, status int) bool {
	var s *StatusError
	return errors.As(err, &s) && s.Status == status
}

func (a *Admin) login(ctx context.Context) error {
	if time.Now().Before(a.renew) {
		return nil
	}
	form := url.Values{"grant_type": {"client_credentials"}}
	if err := a.credentials(form); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.issuer+"/protocol/openid-connect/token", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var t struct {
		Token   string `json:"access_token"`
		Seconds int    `json:"expires_in"`
	}
	if err := a.send(req, &t); err != nil {
		return fmt.Errorf("keycloak login: %w", err)
	}
	a.token, a.renew = t.Token, time.Now().Add(time.Duration(t.Seconds)*time.Second/2)
	return nil
}

func (a *Admin) send(req *http.Request, out any) error {
	resp, err := a.http.Do(req) //nolint:gosec // the address comes from the settings
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return &StatusError{resp.StatusCode, req.Method + " " + req.URL.Path, string(body[:min(len(body), 300)])}
	}
	if out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			return fmt.Errorf("unreadable answer for %s: %w", req.URL.Path, err)
		}
	}
	return nil
}

func (a *Admin) call(ctx context.Context, method, path string, query url.Values, in, out any) error {
	if err := a.login(ctx); err != nil {
		return err
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+"/admin/realms"+path, body)
	if err != nil {
		return err
	}
	req.URL.RawQuery = query.Encode()
	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("Content-Type", "application/json")
	return a.send(req, out)
}

// EnsureRealm creates the realm, or brings the settings given here up to date in an
// existing one. Everything else in the realm stays as it is.
func (a *Admin) EnsureRealm(ctx context.Context, name string, settings map[string]any) error {
	settings["realm"] = name
	err := a.call(ctx, http.MethodPost, "", nil, settings, nil)
	if hasStatus(err, http.StatusConflict) {
		err = a.call(ctx, http.MethodPut, "/"+url.PathEscape(name), nil, settings, nil)
	}
	return err
}

// LockEmail lets only administrators change email addresses. People still enter their
// own first and last name when they log in for the first time.
func (a *Admin) LockEmail(ctx context.Context, realm string) error {
	path := "/" + url.PathEscape(realm) + "/users/profile"
	var profile map[string]any
	if err := a.call(ctx, http.MethodGet, path, nil, nil, &profile); err != nil {
		return err
	}
	attributes, _ := profile["attributes"].([]any)
	for _, attribute := range attributes {
		if email, ok := attribute.(map[string]any); ok && email["name"] == "email" {
			email["permissions"] = map[string]any{"view": []string{"admin", "user"}, "edit": []string{"admin"}}
			return a.call(ctx, http.MethodPut, path, nil, profile, nil)
		}
	}
	return errors.New("the user profile of the realm has no email address")
}

// EnsureClient creates or updates a client and returns its internal ID.
func (a *Admin) EnsureClient(ctx context.Context, realm, clientID string, settings map[string]any) (string, error) {
	settings["clientId"] = clientID
	path := "/" + url.PathEscape(realm) + "/clients"
	id, err := a.clientID(ctx, realm, clientID)
	if err != nil {
		return "", err
	}
	if id != "" {
		return id, a.call(ctx, http.MethodPut, path+"/"+url.PathEscape(id), nil, settings, nil)
	}
	if err := a.call(ctx, http.MethodPost, path, nil, settings, nil); err != nil {
		return "", err
	}
	return a.clientID(ctx, realm, clientID)
}

func (a *Admin) clientID(ctx context.Context, realm, clientID string) (string, error) {
	var found []struct{ ID string }
	err := a.call(ctx, http.MethodGet, "/"+url.PathEscape(realm)+"/clients", url.Values{"clientId": {clientID}}, nil, &found)
	if err != nil || len(found) == 0 {
		return "", err
	}
	return found[0].ID, nil
}

// AllowAccounts lets the service account of a client manage accounts in its realm.
func (a *Admin) AllowAccounts(ctx context.Context, realm, client string) error {
	management, err := a.clientID(ctx, realm, "realm-management")
	if err != nil {
		return err
	}
	clients := "/" + url.PathEscape(realm) + "/clients/"
	var role map[string]any
	if err := a.call(ctx, http.MethodGet, clients+url.PathEscape(management)+"/roles/manage-users", nil, nil, &role); err != nil {
		return err
	}
	var account struct{ ID string }
	if err := a.call(ctx, http.MethodGet, clients+url.PathEscape(client)+"/service-account-user", nil, nil, &account); err != nil {
		return err
	}
	// The account gets the role, and the client may use it.
	for _, path := range []string{
		"/" + url.PathEscape(realm) + "/users/" + url.PathEscape(account.ID) + "/role-mappings/clients/",
		clients + url.PathEscape(client) + "/scope-mappings/clients/",
	} {
		if err := a.call(ctx, http.MethodPost, path+url.PathEscape(management), nil, []any{role}, nil); err != nil {
			return err
		}
	}
	// Keycloak accepts only tokens that were made for its administration interface.
	var scopes []struct{ ID, Name string }
	if err := a.call(ctx, http.MethodGet, "/"+url.PathEscape(realm)+"/client-scopes", nil, nil, &scopes); err != nil {
		return err
	}
	for _, scope := range scopes {
		if scope.Name == adminScope {
			return a.call(ctx, http.MethodPut, clients+url.PathEscape(client)+"/default-client-scopes/"+url.PathEscape(scope.ID), nil, nil, nil)
		}
	}
	return errors.New("the realm has no client scope " + adminScope)
}

const adminScope = "kc-admin-api"

// Account is a login in a realm.
type Account struct {
	ID              string   `json:"id"`
	Email           string   `json:"email"`
	Enabled         bool     `json:"enabled"`
	RequiredActions []string `json:"requiredActions"`
}

const setPassword = "UPDATE_PASSWORD"

// NeedsPassword is true until the person has chosen a password.
func (a Account) NeedsPassword() bool { return slices.Contains(a.RequiredActions, setPassword) }

// EnsureAccount returns the account with this email address and creates it if needed.
func (a *Admin) EnsureAccount(ctx context.Context, realm, email string) (Account, error) {
	path := "/" + url.PathEscape(realm) + "/users"
	for range 2 {
		var found []Account
		if err := a.call(ctx, http.MethodGet, path, url.Values{"email": {email}, "exact": {"true"}}, nil, &found); err != nil {
			return Account{}, err
		}
		if len(found) == 1 {
			return found[0], nil
		}
		if len(found) > 1 {
			return Account{}, fmt.Errorf("%d accounts in realm %s have this email address", len(found), realm)
		}
		err := a.call(ctx, http.MethodPost, path, nil, map[string]any{
			"username": email, "email": email, "enabled": true, "requiredActions": []string{setPassword},
		}, nil)
		if err != nil && !hasStatus(err, http.StatusConflict) {
			return Account{}, err
		}
	}
	return Account{}, errors.New("keycloak does not show the account it just created")
}

// SendInvitation makes Keycloak send a link with which the person sets a password.
func (a *Admin) SendInvitation(ctx context.Context, realm, account, clientID, redirect string, valid time.Duration) error {
	err := a.call(ctx, http.MethodPut, "/"+url.PathEscape(realm)+"/users/"+url.PathEscape(account)+"/execute-actions-email",
		url.Values{"client_id": {clientID}, "redirect_uri": {redirect}, "lifespan": {fmt.Sprint(int(valid.Seconds()))}},
		[]string{setPassword, "VERIFY_EMAIL"}, nil)
	return err
}
