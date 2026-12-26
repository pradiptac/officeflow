// Package logintest imitates the login of Keycloak for tests.
package logintest

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
)

// Keycloak stands in for the real one, which is tested by scripts/smoke.py. Every
// realm has its own key, and the DMS must identify itself and prove PKCE.
type Keycloak struct {
	*httptest.Server
	t      *testing.T
	client ed25519.PublicKey
	mu     sync.Mutex
	realms map[string]ed25519.PrivateKey
	codes  map[string]code
	Valid  map[string]bool // refresh tokens
	calls  map[string]int
	Down   bool
	Forge  func(claims map[string]any)
}

type code struct{ realm, subject, nonce, challenge, redirect string }

// New starts a server for the time of the test. keys are those of the DMS.
func New(t *testing.T, keys *secret.Keys) *Keycloak {
	k := &Keycloak{t: t, client: keys.Client().Public().(ed25519.PublicKey), realms: map[string]ed25519.PrivateKey{},
		codes: map[string]code{}, Valid: map[string]bool{}, calls: map[string]int{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /realms/{realm}/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		iss := k.Issuer(r.PathValue("realm"))
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": iss, "authorization_endpoint": iss + "/auth", "token_endpoint": iss + "/token",
			"jwks_uri": iss + "/certs", "end_session_endpoint": iss + "/logout", "id_token_signing_alg_values_supported": []string{"EdDSA"}})
	})
	mux.HandleFunc("GET /realms/{realm}/certs", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: k.key(r.PathValue("realm")).Public(), KeyID: "k", Algorithm: "EdDSA", Use: "sig"}}})
	})
	mux.HandleFunc("POST /realms/{realm}/token", k.token)
	mux.HandleFunc("POST /realms/{realm}/logout", func(w http.ResponseWriter, r *http.Request) {
		k.checkClient(r)
		k.mu.Lock()
		defer k.mu.Unlock()
		k.calls["logout"]++
		k.Valid[r.FormValue("refresh_token")] = false
		w.WriteHeader(http.StatusNoContent)
	})
	k.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k.mu.Lock()
		down := k.Down
		k.mu.Unlock()
		if down {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(k.Close)
	return k
}

// Issuer is the address of a realm.
func (k *Keycloak) Issuer(realm string) string { return k.URL + "/realms/" + realm }

func (k *Keycloak) key(realm string) ed25519.PrivateKey {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.realms[realm] == nil {
		_, k.realms[realm], _ = ed25519.GenerateKey(rand.Reader)
	}
	return k.realms[realm]
}

func (k *Keycloak) checkClient(r *http.Request) {
	token, err := jwt.ParseSigned(r.FormValue("client_assertion"), []jose.SignatureAlgorithm{jose.EdDSA})
	var c jwt.Claims
	if err == nil {
		err = token.Claims(k.client, &c)
	}
	if err == nil {
		err = c.Validate(jwt.Expected{Issuer: "dms-web", Subject: "dms-web", AnyAudience: jwt.Audience{k.Issuer(r.PathValue("realm"))}})
	}
	if err != nil {
		k.t.Errorf("the DMS did not identify itself: %v", err)
	}
}

func (k *Keycloak) token(w http.ResponseWriter, r *http.Request) {
	k.checkClient(r)
	realm := r.PathValue("realm")
	key := k.key(realm)
	k.mu.Lock()
	defer k.mu.Unlock()
	refuse := func() {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
	}
	refresh := rand.Text()
	k.calls[r.FormValue("grant_type")]++
	if r.FormValue("grant_type") == "refresh_token" {
		if !k.Valid[r.FormValue("refresh_token")] {
			refuse()
			return
		}
		k.Valid[refresh] = true
		_ = json.NewEncoder(w).Encode(map[string]string{"refresh_token": refresh})
		return
	}
	c, ok := k.codes[r.FormValue("code")]
	delete(k.codes, r.FormValue("code"))
	sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
	if !ok || c.realm != realm || c.redirect != r.FormValue("redirect_uri") || c.challenge != base64.RawURLEncoding.EncodeToString(sum[:]) {
		refuse()
		return
	}
	claims := map[string]any{"iss": k.Issuer(realm), "sub": c.subject, "aud": "dms-web", "nonce": c.nonce, "name": "Name of " + c.subject,
		"iat": time.Now().Unix(), "exp": time.Now().Add(time.Minute).Unix()}
	if k.Forge != nil {
		k.Forge(claims)
	}
	signer, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.EdDSA, Key: jose.JSONWebKey{Key: key, KeyID: "k"}}, nil)
	id, _ := jwt.Signed(signer).Claims(claims).Serialize()
	k.Valid[refresh] = true
	_ = json.NewEncoder(w).Encode(map[string]string{"id_token": id, "refresh_token": refresh})
}

// Count tells how often something was called: "refresh_token", "authorization_code" or "logout".
func (k *Keycloak) Count(call string) int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.calls[call]
}

// Set changes something while requests can be running.
func (k *Keycloak) Set(f func()) {
	k.mu.Lock()
	defer k.mu.Unlock()
	f()
}

// Code is what the browser brings back after the person has logged in. q is what the login
// page has received.
func (k *Keycloak) Code(realm, subject string, q url.Values) string {
	c := rand.Text()
	k.Set(func() {
		k.codes[c] = code{realm, subject, q.Get("nonce"), q.Get("code_challenge"), q.Get("redirect_uri")}
	})
	return c
}
