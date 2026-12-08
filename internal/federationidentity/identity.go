// Package federationidentity validates exact identifiers shared by OpenID
// Connect provider configuration and local account bindings.
package federationidentity

import (
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/RCooLeR/Pressprout/internal/origin"
)

// ValidIssuer accepts an HTTPS issuer URL or a loopback HTTP development
// issuer. It validates without changing the spelling of the identifier.
func ValidIssuer(value string) bool {
	if !utf8.ValidString(value) || strings.ContainsAny(value, "?#\\") || strings.ContainsFunc(value, invalidURLRune) {
		return false
	}
	u, err := url.Parse(value)
	if err != nil || u.Opaque != "" || u.User != nil || strings.ContainsFunc(u.Path, invalidURLRune) {
		return false
	}
	_, err = origin.Network(u.Scheme + "://" + u.Host)
	return err == nil
}

func invalidURLRune(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r)
}

// ValidSubject accepts a nonempty case-sensitive ASCII identifier of at most
// 255 characters. An identifier never contains control characters.
func ValidSubject(value string) bool {
	if len(value) == 0 || len(value) > 255 {
		return false
	}
	for i := range len(value) {
		if value[i] < 0x20 || value[i] > 0x7e {
			return false
		}
	}
	return true
}
