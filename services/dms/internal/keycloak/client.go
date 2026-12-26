package keycloak

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"time"
	"uuid"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
)

// keyID names a key; Keycloak looks it up by this name. Every key needs a name of its own, because
// Keycloak remembers keys.
func keyID(key ed25519.PublicKey) string {
	sum := sha256.Sum256(key)
	return "dms-" + hex.EncodeToString(sum[:8])
}

// PublicJWKS describes the keys of the DMS for Keycloak: the present one, and the one before while a secret is changed.
func PublicJWKS(keys *secret.Keys) (string, error) {
	var set jose.JSONWebKeySet
	for _, key := range keys.Clients() {
		set.Keys = append(set.Keys, jose.JSONWebKey{Key: key, KeyID: keyID(key), Algorithm: string(jose.EdDSA), Use: "sig"})
	}
	b, err := json.Marshal(set)
	return string(b), err
}

// SignRequest adds a signed statement to a form that proves which client sends it. So
// no password per tenant has to be stored.
func SignRequest(form url.Values, keys *secret.Keys, client, issuer string) error {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.EdDSA, Key: jose.JSONWebKey{Key: keys.Client(), KeyID: keyID(keys.Clients()[0])}}, (&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		return err
	}
	now := time.Now()
	statement, err := jwt.Signed(signer).Claims(jwt.Claims{
		Issuer: client, Subject: client, Audience: jwt.Audience{issuer}, ID: uuid.NewV4().String(),
		IssuedAt: jwt.NewNumericDate(now), Expiry: jwt.NewNumericDate(now.Add(time.Minute)),
	}).Serialize()
	if err != nil {
		return err
	}
	form.Set("client_id", client)
	form.Set("client_assertion_type", "urn:ietf:params:oauth:client-assertion-type:jwt-bearer")
	form.Set("client_assertion", statement)
	return nil
}
