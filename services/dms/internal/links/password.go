package links

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"unicode/utf8"
)

const (
	rounds   = 600_000 // as OWASP recommends for SHA-256
	saltSize = 16
	firstWay = 1 // how a password is stored, in case that this changes one day

	shortestPassword, longestPassword = 8, 200
)

func goodPassword(p string) bool {
	n := utf8.RuneCountInString(p)
	return utf8.ValidString(p) && n >= shortestPassword && n <= longestPassword
}

func derive(password string, salt []byte) ([]byte, error) {
	return pbkdf2.Key(sha256.New, password, salt, rounds, sha256.Size)
}

func storePassword(password string) ([]byte, error) {
	salt := make([]byte, saltSize)
	rand.Read(salt) //nolint:errcheck // it never fails
	key, err := derive(password, salt)
	return append(append([]byte{firstWay}, salt...), key...), err
}

func rightPassword(stored []byte, password string) (bool, error) {
	if len(stored) != 1+saltSize+sha256.Size || stored[0] != firstWay || len(password) > 4*longestPassword {
		return false, nil
	}
	key, err := derive(password, stored[1:1+saltSize])
	return err == nil && subtle.ConstantTimeCompare(key, stored[1+saltSize:]) == 1, err
}
