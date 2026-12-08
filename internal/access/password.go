package access

import (
	"unicode/utf8"

	"github.com/RCooLeR/Pressprout/internal/password"
)

const maxPasswordBytes = password.MaxBytes

// NewPasswordVerifier salts and hashes a new account or article password.
func NewPasswordVerifier(secret string) (string, error) {
	if len(secret) > maxPasswordBytes || !utf8.ValidString(secret) || utf8.RuneCountInString(secret) < 15 {
		return "", ErrPassword
	}
	return password.NewVerifier(secret)
}

// PasswordMatches checks a submitted password against the stored versioned verifier.
func PasswordMatches(verifier, secret string) bool {
	return password.Matches(verifier, secret)
}
