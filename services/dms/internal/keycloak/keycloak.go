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

// Admin acts with a service account.
type Admin struct {
	base   string
	tokens *Tokens
	http   *http.Client
}

// Service accounts in the realm of each tenant.
const (
	// AccountsClient manages the accounts of this tenant, and nothing else.
	AccountsClient = "dms-accounts"
	// FilesClient does the daily work with files in the OpenCloud of this tenant.
	FilesClient = "dms-service"
	// SpacesClient creates the space for documents. Only operators can use it.
	SpacesClient = "dms-provisioner"
	// DestroyClient destroys files for good. Only the worker can use it (ADR-033).
	DestroyClient = "dms-destroyer"
)

// NewAdmin returns an operator that may create realms. realmsURL ends in /realms.
func NewAdmin(realmsURL, client, password string) *Admin {
	return newAdmin(realmsURL, NewPasswordTokens(realmsURL, "master", client, password), 30*time.Second)
}

// NewAccounts returns access to the accounts of one tenant.
func NewAccounts(realmsURL, realm string, keys *secret.Keys) *Admin {
	return newAdmin(realmsURL, NewSignedTokens(realmsURL, realm, AccountsClient, keys), 10*time.Second)
}

func newAdmin(realmsURL string, tokens *Tokens, timeout time.Duration) *Admin {
	return &Admin{strings.TrimSuffix(realmsURL, "/realms"), tokens, &http.Client{Timeout: timeout, Transport: Transport()}}
}

// Check tells whether Keycloak answers and accepts this account.
func (a *Admin) Check(ctx context.Context) error {
	return a.call(ctx, http.MethodGet, "/master", nil, nil, nil)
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

func (a *Admin) call(ctx context.Context, method, path string, query url.Values, in, out any) error {
	token, err := a.tokens.Token(ctx)
	if err != nil {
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
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	return send(a.http, req, out)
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

// GiveRealmRole creates the role if needed and gives it to the service account of a client.
func (a *Admin) GiveRealmRole(ctx context.Context, realm, client, role string) error {
	path := "/" + url.PathEscape(realm)
	err := a.call(ctx, http.MethodPost, path+"/roles", nil, map[string]any{"name": role}, nil)
	if err != nil && !hasStatus(err, http.StatusConflict) {
		return err
	}
	var found map[string]any
	if err := a.call(ctx, http.MethodGet, path+"/roles/"+url.PathEscape(role), nil, nil, &found); err != nil {
		return err
	}
	var account struct{ ID string }
	if err := a.call(ctx, http.MethodGet, path+"/clients/"+url.PathEscape(client)+"/service-account-user", nil, nil, &account); err != nil {
		return err
	}
	return a.call(ctx, http.MethodPost, path+"/users/"+url.PathEscape(account.ID)+"/role-mappings/realm", nil, []any{found}, nil)
}

// ClientPassword reads the password that Keycloak made for a client.
func (a *Admin) ClientPassword(ctx context.Context, realm, clientID string) (string, error) {
	id, err := a.clientID(ctx, realm, clientID)
	if err != nil {
		return "", err
	}
	if id == "" {
		return "", fmt.Errorf("realm %s has no client %s", realm, clientID)
	}
	var password struct{ Value string }
	err = a.call(ctx, http.MethodGet, "/"+url.PathEscape(realm)+"/clients/"+url.PathEscape(id)+"/client-secret", nil, nil, &password)
	return password.Value, err
}

// SetClientPassword gives a client a password that we have chosen.
func (a *Admin) SetClientPassword(ctx context.Context, realm, clientID, password string) error {
	id, err := a.clientID(ctx, realm, clientID)
	if err != nil {
		return err
	}
	if id == "" {
		return fmt.Errorf("realm %s has no client %s", realm, clientID)
	}
	return a.call(ctx, http.MethodPut, "/"+url.PathEscape(realm)+"/clients/"+url.PathEscape(id), nil, map[string]any{"clientId": clientID, "secret": password}, nil)
}

// SetPassword gives a person another password. It returns false if there is nobody with this name.
func (a *Admin) SetPassword(ctx context.Context, realm, username, password string) (bool, error) {
	path := "/" + url.PathEscape(realm) + "/users"
	var found []struct{ ID string }
	if err := a.call(ctx, http.MethodGet, path, url.Values{"username": {username}, "exact": {"true"}}, nil, &found); err != nil || len(found) == 0 {
		return false, err
	}
	return true, a.call(ctx, http.MethodPut, path+"/"+url.PathEscape(found[0].ID)+"/reset-password", nil, map[string]any{"type": "password", "value": password, "temporary": false}, nil)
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

// SendInvitation makes Keycloak send a link with which the person enters a name and sets a password.
// With secondFactor, it also asks the person to set up an app for codes.
func (a *Admin) SendInvitation(ctx context.Context, realm, account, clientID, redirect string, valid time.Duration, secondFactor bool) error {
	actions := []string{setPassword, "UPDATE_PROFILE", "VERIFY_EMAIL"}
	if secondFactor {
		actions = append(actions, setSecondFactor)
	}
	err := a.call(ctx, http.MethodPut, "/"+url.PathEscape(realm)+"/users/"+url.PathEscape(account)+"/execute-actions-email",
		url.Values{"client_id": {clientID}, "redirect_uri": {redirect}, "lifespan": {fmt.Sprint(int(valid.Seconds()))}},
		actions, nil)
	return err
}

const setSecondFactor = "CONFIGURE_TOTP"

// RequireSecondFactor changes the login of a realm so that nobody gets in without a code from
// an app. Whoever has none must set it up at the first login.
func (a *Admin) RequireSecondFactor(ctx context.Context, realm string) error {
	path := "/" + url.PathEscape(realm) + "/authentication/flows/browser/executions"
	var steps []map[string]any
	if err := a.call(ctx, http.MethodGet, path, nil, nil, &steps); err != nil {
		return err
	}
	// Below the step for a second factor, Keycloak asks for it only if the person has one.
	want := map[string]string{"conditional-user-configured": "DISABLED", "conditional-credential": "DISABLED", "auth-otp-form": "REQUIRED"}
	inside, done := false, 0
	for _, step := range steps {
		level, _ := step["level"].(float64)
		provider, _ := step["providerId"].(string)
		requirement := want[provider]
		if level <= 1 {
			inside = step["displayName"] == "Browser - Conditional 2FA"
			requirement = "REQUIRED"
		}
		if !inside || requirement == "" {
			continue
		}
		done++
		if step["requirement"] == requirement {
			continue
		}
		step["requirement"] = requirement
		if err := a.call(ctx, http.MethodPut, path, nil, step, nil); err != nil {
			return err
		}
	}
	if done != len(want)+1 {
		return errors.New("keycloak has other steps for its login than expected, so the second factor cannot be required")
	}
	return nil
}

// SetAddress gives a realm an address of its own, instead of the public one of Keycloak. The realm for the
// administration needs it, because the public address does not have it.
func (a *Admin) SetAddress(ctx context.Context, realm, address string) error {
	path := "/" + url.PathEscape(realm)
	var settings map[string]any
	if err := a.call(ctx, http.MethodGet, path, nil, nil, &settings); err != nil {
		return err
	}
	attributes, _ := settings["attributes"].(map[string]any)
	if attributes == nil {
		attributes = map[string]any{}
	}
	if attributes["frontendUrl"] == address {
		return nil
	}
	attributes["frontendUrl"] = address // Keycloak removes attributes that are not in the list
	if err := a.call(ctx, http.MethodPut, path, nil, map[string]any{"realm": realm, "attributes": attributes}, nil); err != nil {
		return err
	}
	a.tokens.forget() // tokens name the address, so ours is worthless now
	return nil
}

// CloseAccountPages takes away the pages of Keycloak where people change their own login, so
// that a stolen session cannot replace the second factor.
func (a *Admin) CloseAccountPages(ctx context.Context, realm string) error {
	for _, client := range []string{"account", "account-console"} {
		if _, err := a.EnsureClient(ctx, realm, client, map[string]any{"enabled": false}); err != nil {
			return err
		}
	}
	return nil
}

func (a *Admin) account(ctx context.Context, realm, id string) (path string, account map[string]any, err error) {
	path = "/" + url.PathEscape(realm) + "/users/" + url.PathEscape(id)
	return path, account, a.call(ctx, http.MethodGet, path, nil, nil, &account)
}

// DisableAccount ends every login of a person and allows no new one.
func (a *Admin) DisableAccount(ctx context.Context, realm, id string) error {
	path, account, err := a.account(ctx, realm, id)
	if err != nil {
		return err
	}
	account["enabled"] = false
	if err := a.call(ctx, http.MethodPut, path, nil, account, nil); err != nil {
		return err
	}
	return a.call(ctx, http.MethodPost, path+"/logout", nil, nil, nil)
}

// ResetAccount takes away the password and the second factor of a person and ends every login.
// Only the next invitation lets them in again.
func (a *Admin) ResetAccount(ctx context.Context, realm, id string) error {
	path, account, err := a.account(ctx, realm, id)
	if err != nil {
		return err
	}
	var credentials []struct{ ID string }
	if err := a.call(ctx, http.MethodGet, path+"/credentials", nil, nil, &credentials); err != nil {
		return err
	}
	for _, c := range credentials {
		if err := a.call(ctx, http.MethodDelete, path+"/credentials/"+url.PathEscape(c.ID), nil, nil, nil); err != nil {
			return err
		}
	}
	account["enabled"], account["requiredActions"] = true, []string{setPassword}
	if err := a.call(ctx, http.MethodPut, path, nil, account, nil); err != nil {
		return err
	}
	return a.call(ctx, http.MethodPost, path+"/logout", nil, nil, nil)
}
