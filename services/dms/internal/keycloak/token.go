package keycloak

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
)

// Tokens logs in with a service account and keeps the token while it is fresh. It can be
// used by several goroutines.
type Tokens struct {
	issuer      string
	credentials func(url.Values) error
	http        *http.Client

	mu    sync.Mutex
	token string
	renew time.Time
}

// NewSignedTokens logs in to the realm of a tenant with a signed statement.
func NewSignedTokens(realmsURL, realm, client string, keys *secret.Keys) *Tokens {
	issuer := realmsURL + "/" + realm
	return &Tokens{issuer: issuer, http: &http.Client{Timeout: 10 * time.Second, Transport: measure.Transport("keycloak", http.DefaultTransport)}, credentials: func(form url.Values) error {
		return SignRequest(form, keys, client, issuer)
	}}
}

// NewPasswordTokens logs in with the password of a client.
func NewPasswordTokens(realmsURL, realm, client, password string) *Tokens {
	return &Tokens{issuer: realmsURL + "/" + realm, http: &http.Client{Timeout: 10 * time.Second, Transport: measure.Transport("keycloak", http.DefaultTransport)}, credentials: func(form url.Values) error {
		form.Set("client_id", client)
		form.Set("client_secret", password)
		return nil
	}}
}

// Token returns a token that is valid for a while.
func (t *Tokens) Token(ctx context.Context) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if time.Now().Before(t.renew) {
		return t.token, nil
	}
	form := url.Values{"grant_type": {"client_credentials"}}
	if err := t.credentials(form); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.issuer+"/protocol/openid-connect/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var answer struct {
		Token   string `json:"access_token"`
		Seconds int    `json:"expires_in"`
	}
	if err := send(t.http, req, &answer); err != nil {
		return "", fmt.Errorf("keycloak login: %w", err)
	}
	t.token, t.renew = answer.Token, time.Now().Add(time.Duration(answer.Seconds)*time.Second/2)
	return t.token, nil
}

func send(client *http.Client, req *http.Request, out any) error {
	resp, err := client.Do(req) //nolint:gosec // the address comes from the settings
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
