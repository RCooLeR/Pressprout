package password

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"strings"
	"unicode/utf8"
)

const (
	version      = "pbkdf2-sha256-600000"
	iterations   = 600_000
	saltSize     = 16
	MaxBytes     = 1024
	verifierSize = len(version) + 2 + (saltSize*8+5)/6 + (sha256.Size*8+5)/6
)

var rawBase64 = base64.RawURLEncoding.Strict()

func NewVerifier(secret string) (string, error) {
	salt := make([]byte, saltSize)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, secret, salt, iterations, sha256.Size)
	if err != nil {
		return "", err
	}
	return strings.Join([]string{version, rawBase64.EncodeToString(salt), rawBase64.EncodeToString(key)}, "$"), nil
}

func ValidVerifier(verifier string) bool {
	_, _, valid := parseVerifier(verifier)
	return valid
}

func Matches(verifier, secret string) bool {
	if len(secret) > MaxBytes || !utf8.ValidString(secret) {
		return false
	}
	salt, expected, valid := parseVerifier(verifier)
	// Do equivalent work for a nonexistent user or malformed stored verifier.
	key, err := pbkdf2.Key(sha256.New, secret, salt[:], iterations, sha256.Size)
	return subtle.ConstantTimeCompare(key, expected[:]) == 1 && valid && err == nil
}

func parseVerifier(verifier string) (salt [saltSize]byte, key [sha256.Size]byte, valid bool) {
	if len(verifier) != verifierSize {
		return salt, key, false
	}
	parts := strings.Split(verifier, "$")
	if len(parts) != 3 || parts[0] != version {
		return salt, key, false
	}
	saltBytes, saltErr := rawBase64.DecodeString(parts[1])
	keyBytes, keyErr := rawBase64.DecodeString(parts[2])
	if saltErr != nil || keyErr != nil || len(saltBytes) != len(salt) || len(keyBytes) != len(key) {
		return salt, key, false
	}
	copy(salt[:], saltBytes)
	copy(key[:], keyBytes)
	return salt, key, true
}
