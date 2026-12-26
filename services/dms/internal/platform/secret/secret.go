// Package secret derives the keys of the DMS from one secret setting.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/sha256"
	"errors"
	"fmt"
)

const minLength = 32

// ErrInvalid means that sealed data was changed, or sealed for something else.
var ErrInvalid = errors.New("sealed data is not valid")

// Keys encrypts small values and identifies the DMS to Keycloak.
type Keys struct {
	aead   cipher.AEAD
	client ed25519.PrivateKey
	seals  ed25519.PrivateKey
}

// New derives the keys. Changing the secret ends all sessions and requires
// "tenantctl sync" for Keycloak.
func New(secret string) (*Keys, error) {
	if len(secret) < minLength {
		return nil, fmt.Errorf("the secret needs at least %d characters", minLength)
	}
	key, err := hkdf.Key(sha256.New, []byte(secret), nil, "dms encryption v1", 32)
	if err != nil {
		return nil, err
	}
	seed, err := hkdf.Key(sha256.New, []byte(secret), nil, "dms keycloak client v1", ed25519.SeedSize)
	if err != nil {
		return nil, err
	}
	seals, err := hkdf.Key(sha256.New, []byte(secret), nil, "dms log seals v1", ed25519.SeedSize)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &Keys{aead, ed25519.NewKeyFromSeed(seed), ed25519.NewKeyFromSeed(seals)}, nil
}

// Client returns the key with which the DMS logs in to Keycloak.
func (k *Keys) Client() ed25519.PrivateKey { return k.client }

// Seals returns the key that signs the seals of the logs.
func (k *Keys) Seals() ed25519.PrivateKey { return k.seals }

// Seal encrypts a value. It can be opened only with the same purpose, so a value
// cannot be moved to another place where a sealed value is expected.
func (k *Keys) Seal(value []byte, purpose string) []byte {
	return k.aead.Seal(nil, nil, value, []byte(purpose)) //nolint:gosec // this cipher adds a random nonce itself
}

// Open reverses Seal.
func (k *Keys) Open(sealed []byte, purpose string) ([]byte, error) {
	value, err := k.aead.Open(nil, nil, sealed, []byte(purpose))
	if err != nil {
		return nil, ErrInvalid
	}
	return value, nil
}
