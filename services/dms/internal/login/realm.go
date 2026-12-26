package login

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/pradiptac/officeflow/services/dms/internal/keycloak"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
)

// ClientID is the login client in every realm.
const ClientID = "dms-web"

const requestTimeout = 5 * time.Second

var (
	// ErrRefused means that Keycloak answered: this login is not or no longer valid.
	ErrRefused = errors.New("login refused by the identity provider")
	// ErrUnreachable covers everything that says nothing about the login itself.
	ErrUnreachable = errors.New("identity provider does not work")
)

// realms talks to Keycloak. The issuer always follows from
// the place of the login, never from a token (ADR-009).
type realms struct {
	baseURL string
	keys    *secret.Keys
	client  *http.Client
	mu      sync.Mutex
	known   map[string]*realm
}

type realm struct {
	*realms
	issuer   string
	verifier *oidc.IDTokenVerifier
	authURL  string
	tokenURL string
	endURL   string
}

func newRealms(baseURL string, keys *secret.Keys) *realms {
	return &realms{baseURL: baseURL, keys: keys, client: &http.Client{Timeout: requestTimeout, Transport: measure.Transport("keycloak", http.DefaultTransport)}, known: map[string]*realm{}}
}

// get returns a realm. Its addresses and keys are loaded once.
func (rs *realms) get(ctx context.Context, name string) (*realm, error) {
	rs.mu.Lock()
	r := rs.known[name]
	rs.mu.Unlock()
	if r != nil {
		return r, nil
	}
	issuer := rs.baseURL + "/" + name
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, rs.client), issuer)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	var more struct {
		End string `json:"end_session_endpoint"`
	}
	if err := provider.Claims(&more); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	r = &realm{rs, issuer, provider.Verifier(&oidc.Config{ClientID: ClientID}), provider.Endpoint().AuthURL, provider.Endpoint().TokenURL, more.End}
	rs.mu.Lock()
	rs.known[name] = r
	rs.mu.Unlock()
	return r, nil
}

func (r *realm) loginURL(redirect string, l state) string {
	return r.authURL + "?" + url.Values{
		"client_id": {ClientID}, "response_type": {"code"}, "scope": {"openid profile email"}, "redirect_uri": {redirect},
		"state": {l.State}, "nonce": {l.Nonce}, "code_challenge": {l.challenge()}, "code_challenge_method": {"S256"},
	}.Encode()
}

type tokens struct {
	ID      string `json:"id_token"`
	Refresh string `json:"refresh_token"`
}

// exchange turns the code from the login page into a verified identity.
func (r *realm) exchange(ctx context.Context, code, redirect string, l state) (*oidc.IDToken, string, error) {
	t, err := r.token(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect}, "code_verifier": {l.Verifier}})
	if err != nil {
		return nil, "", err
	}
	id, err := r.verifier.Verify(ctx, t.ID)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %w", ErrRefused, err)
	}
	if id.Nonce != l.Nonce || id.Subject == "" || t.Refresh == "" {
		return nil, "", fmt.Errorf("%w: incomplete or foreign token", ErrRefused)
	}
	return id, t.Refresh, nil
}

// refresh asks whether the login is still valid and returns the next refresh token.
func (r *realm) refresh(ctx context.Context, token string) (string, error) {
	t, err := r.token(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}})
	if err == nil && t.Refresh == "" {
		err = fmt.Errorf("%w: no refresh token", ErrUnreachable)
	}
	return t.Refresh, err
}

// end logs the user out of Keycloak, so the next login asks for the password again.
func (r *realm) end(ctx context.Context, refreshToken string) error {
	_, err := r.post(ctx, r.endURL, url.Values{"refresh_token": {refreshToken}})
	return err
}

func (r *realm) token(ctx context.Context, form url.Values) (t tokens, err error) {
	body, err := r.post(ctx, r.tokenURL, form)
	if err != nil {
		return t, err
	}
	if err := json.Unmarshal(body, &t); err != nil {
		return t, fmt.Errorf("%w: unreadable token answer", ErrUnreachable)
	}
	return t, nil
}

// post sends a form. The DMS identifies itself with a signed statement, so no
// password per tenant has to be stored.
func (r *realm) post(ctx context.Context, address string, form url.Values) ([]byte, error) {
	if err := keycloak.SignRequest(form, r.keys, ClientID, r.issuer); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	if resp.StatusCode/100 == 2 {
		return body, nil
	}
	var problem struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(body, &problem) // an unreadable answer is handled below
	if problem.Error == "invalid_grant" {
		return nil, ErrRefused
	}
	// For example a wrong client key: our fault, so users must not lose their session.
	return nil, fmt.Errorf("%w: status %d, error %q", ErrUnreachable, resp.StatusCode, problem.Error)
}
