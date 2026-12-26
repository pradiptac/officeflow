package backup

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"

	"filippo.io/age"
)

// Keys are the four halves of the two keys of a platform. The server has Recipient and Signing.
// Identity must be somewhere else: with it everybody can read the backups, and without it nobody can.
type Keys struct{ Recipient, Signing, Identity, Verify string }

// NewKeys makes new ones.
func NewKeys() (Keys, error) {
	identity, err := age.GenerateHybridIdentity()
	if err != nil {
		return Keys{}, err
	}
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		return Keys{}, err
	}
	return Keys{Recipient: identity.Recipient().String(), Identity: identity.String(),
		Signing: base64.RawURLEncoding.EncodeToString(private.Seed()), Verify: base64.RawURLEncoding.EncodeToString(public)}, nil
}

// ParseSigning reads Keys.Signing.
func ParseSigning(s string) (ed25519.PrivateKey, error) {
	seed, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("the signing key of the backup is not valid")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// ParseVerify reads Keys.Verify.
func ParseVerify(s string) (ed25519.PublicKey, error) {
	key, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil, errors.New("the key for checking the backup is not valid")
	}
	return key, nil
}

// Public returns the half of a signing key with which signatures are checked.
func Public(key ed25519.PrivateKey) ed25519.PublicKey { return key.Public().(ed25519.PublicKey) }
