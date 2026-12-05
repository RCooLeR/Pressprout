package access

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestRecoveryCodesReadAsShownAndStayDistinct(t *testing.T) {
	key, err := ParseAuthenticatorKey("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	if err != nil {
		t.Fatal(err)
	}
	site, user := uuid.New(), uuid.New()
	codes, digests := key.newRecoveryCodes(site, user)
	if len(codes) != 10 || len(digests) != 10 {
		t.Fatalf("got %d codes", len(codes))
	}
	seen := map[string]bool{}
	for i, code := range codes {
		if len(code) != 11 || code[5] != '-' || seen[code] {
			t.Fatalf("code %q", code)
		}
		seen[code] = true
		for _, variant := range []string{code, strings.ToUpper(code), strings.ReplaceAll(code, "-", ""), " " + code[:5] + " " + code[6:] + " "} {
			normalized, ok := normalizeRecoveryCode(variant)
			if !ok || key.recoveryDigest(site, user, normalized) != digests[i] {
				t.Fatalf("%q did not read as %q", variant, code)
			}
		}
		// A digest belongs to one account.
		normalized, _ := normalizeRecoveryCode(code)
		if key.recoveryDigest(site, uuid.New(), normalized) == digests[i] {
			t.Fatal("a code's digest did not depend on the account")
		}
	}
	for _, bad := range []string{"", "abcde-fghj", "abcde-fghjkm", "abcde-fghj1", "abcde-fghjo", "123456"} {
		if _, ok := normalizeRecoveryCode(bad); ok {
			t.Fatalf("accepted %q", bad)
		}
	}
}
