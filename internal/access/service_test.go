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
	site, user, object := uuid.New(), uuid.New(), uuid.New()
	principal := Principal{SiteID: site, UserID: user, Role: Translator, Locale: "en", ContentID: object}
	if !principal.Allows(Content, "en", object) || !principal.Allows(SEO, "en", object) || !principal.Allows(Preview, "en", object) ||
		principal.Allows(Publish, "en", object) || principal.Allows(Discussion, "en", object) ||
		principal.Allows(Content, "uk", object) || principal.Allows(Content, "en", uuid.New()) {
		t.Fatal("translator grant did not enforce capability, locale and object")
	}
	principal.Role = Editor
	if !principal.Allows(Content, "en", object) || !principal.Allows(Forms, "en", object) || principal.Allows(Publish, "en", object) ||
		principal.Allows(Settings, "en", object) || principal.Allows(Themes, "en", object) {
		t.Fatal("editor grant allowed a capability outside its set")
	}
	if !principal.Allows(Discussion, "en", object) ||
		principal.Allows(Discussion, "uk", object) || principal.Allows(Discussion, "en", uuid.New()) {
		t.Fatal("editor grant did not apply moderation scope")
	}
	principal.Role = Publisher
	if !principal.Allows(Publish, "en", object) || !principal.Allows(ReadDraft, "en", object) || !principal.Allows(Preview, "en", object) ||
		principal.Allows(Content, "en", object) || principal.Allows(Settings, "en", object) || principal.Allows(Discussion, "en", object) {
		t.Fatal("publisher grant allowed a capability outside its set")
	}
	principal.Role, principal.Locale, principal.ContentID = Admin, "", uuid.Nil
	if !principal.Allows(Settings, "", uuid.Nil) || !principal.Allows(Publish, "uk", object) ||
		!principal.Allows(Discussion, "uk", object) || principal.Allows("unknown", "en", object) {
		t.Fatal("administrator grant did not enforce the supported capabilities")
	}
	if _, err := userGrant(site, "test-user", Translator, "", object); err == nil {
		t.Fatal("translator must have a specific locale")
	}
	grant, err := userGrant(site, "test-user", Translator, "uk-ua", object)
	if err != nil || grant.Locale != "uk-UA" {
		t.Fatal("grant locale must match canonical article locales")
	}
	if _, err := userGrant(site, "test-user", Admin, "", object); err == nil {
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
