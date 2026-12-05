package access

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPasswordVerifier(t *testing.T) {
	const password = "test account passphrase"
	first, err := NewPasswordVerifier(password)
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewPasswordVerifier(password)
	if err != nil {
		t.Fatal(err)
	}
	if first == second || strings.Contains(first, password) || !PasswordMatches(first, password) ||
		PasswordMatches(first, "incorrect password") || PasswordMatches("", password) {
		t.Fatal("verifier did not salt and verify passwords correctly")
	}
	for _, invalid := range []string{"short", strings.Repeat("x", maxPasswordBytes+1), strings.Repeat("ü", 14)} {
		if _, err := NewPasswordVerifier(invalid); !errors.Is(err, ErrPassword) {
			t.Fatalf("unexpected error for invalid password length %d: %v", len(invalid), err)
		}
	}
}

func TestSiteGrant(t *testing.T) {
	site, user := uuid.New(), uuid.New()
	principal := Principal{SiteID: site, UserID: user, Role: Translator, Locale: "en"}
	if !principal.Allows(Content, "en") || !principal.Allows(SEO, "en") || !principal.Allows(Preview, "en") ||
		principal.Allows(Publish, "en") || principal.Allows(Discussion, "en") || principal.Allows(Content, "uk") {
		t.Fatal("translator grant did not enforce capability and locale")
	}
	principal.Role = Editor
	if !principal.Allows(Content, "en") || !principal.Allows(Forms, "en") || principal.Allows(Publish, "en") ||
		principal.Allows(Settings, "en") || principal.Allows(Themes, "en") {
		t.Fatal("editor grant allowed a capability outside its set")
	}
	if !principal.Allows(Discussion, "en") || principal.Allows(Discussion, "uk") {
		t.Fatal("editor grant did not apply moderation scope")
	}
	principal.Role = Publisher
	if !principal.Allows(Publish, "en") || !principal.Allows(ReadDraft, "en") || !principal.Allows(Preview, "en") ||
		principal.Allows(Content, "en") || principal.Allows(Settings, "en") || principal.Allows(Discussion, "en") {
		t.Fatal("publisher grant allowed a capability outside its set")
	}
	principal.Role, principal.Locale = Admin, ""
	if !principal.Allows(Settings, "") || !principal.Allows(Publish, "uk") ||
		!principal.Allows(Discussion, "uk") || principal.Allows("unknown", "en") {
		t.Fatal("administrator grant did not enforce the supported capabilities")
	}
	if _, err := userGrant(site, "test-user", Translator, ""); err == nil {
		t.Fatal("translator must have a specific locale")
	}
	grant, err := userGrant(site, "test-user", Translator, "uk-ua")
	if err != nil || grant.Locale != "uk-UA" {
		t.Fatal("grant locale must match canonical article locales")
	}
	if _, err := userGrant(site, "test-user", Admin, "uk"); err == nil {
		t.Fatal("administrator grant must be site-wide")
	}
}

func TestSignInSourceNormalization(t *testing.T) {
	const address = "192.0.2.8"
	for _, key := range []string{address, address + ":4096", "[::ffff:192.0.2.8]:4096"} {
		if got := clientAddress(key); got != address {
			t.Errorf("clientAddress(%q) = %q, want %q", key, got, address)
		}
	}
	limit := &RateLimitError{RetryAfter: time.Minute}
	if !errors.Is(limit, ErrRateLimited) {
		t.Fatalf("rate-limit error: %v", limit)
	}
}
