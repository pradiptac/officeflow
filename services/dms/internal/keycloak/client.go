package keycloak

import (
	"encoding/json"
	"net/url"
	"time"
	"uuid"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
)

// keyID names the key; Keycloak looks it up by this name.
const keyID = "dms-1"

// PublicJWKS describes the key of the DMS for Keycloak.
func PublicJWKS(keys *secret.Keys) (string, error) {
	set := jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: keys.Client().Public(), KeyID: keyID, Algorithm: string(jose.EdDSA), Use: "sig"}}}
	b, err := json.Marshal(set)
	return string(b), err
}

// SignRequest adds a signed statement to a form that proves which client sends it. So
// no password per tenant has to be stored.
func SignRequest(form url.Values, keys *secret.Keys, client, issuer string) error {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.EdDSA, Key: jose.JSONWebKey{Key: keys.Client(), KeyID: keyID}}, (&jose.SignerOptions{}).WithType("JWT"))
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
