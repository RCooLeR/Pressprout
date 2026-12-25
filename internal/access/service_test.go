package access

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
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
	makePrincipal := func(role Role, locale string) Principal {
		return Principal{
			SiteID: site, UserID: user, Role: role, Locale: locale,
			Access: (storage.UserGrant{Role: string(role), Locale: locale}).Access(),
		}
	}
	principal := makePrincipal(Translator, "en")
	if !principal.Access.Item(Content, storage.Target{Locale: "en"}) || !principal.Access.Item(SEO, storage.Target{Locale: "en"}) || !principal.Access.Item(Preview, storage.Target{Locale: "en"}) ||
		principal.Access.Item(Publish, storage.Target{Locale: "en"}) || principal.Access.Item(Discussion, storage.Target{Locale: "en"}) || principal.Access.Item(Content, storage.Target{Locale: "uk"}) {
		t.Fatal("translator grant did not enforce capability and locale")
	}
	principal = makePrincipal(Editor, "en")
	if !principal.Access.Item(Content, storage.Target{Locale: "en"}) || !principal.Access.Item(Forms, storage.Target{Locale: "en"}) || principal.Access.Item(Publish, storage.Target{Locale: "en"}) ||
		principal.Access.Item(Settings, storage.Target{Locale: "en"}) || principal.Access.Item(Themes, storage.Target{Locale: "en"}) {
		t.Fatal("editor grant allowed a capability outside its set")
	}
	if !principal.Access.Item(Discussion, storage.Target{Locale: "en"}) || principal.Access.Item(Discussion, storage.Target{Locale: "uk"}) {
		t.Fatal("editor grant did not apply moderation scope")
	}
	principal = makePrincipal(Publisher, "en")
	if !principal.Access.Item(Publish, storage.Target{Locale: "en"}) || !principal.Access.Item(ReadDraft, storage.Target{Locale: "en"}) || !principal.Access.Item(Preview, storage.Target{Locale: "en"}) ||
		principal.Access.Item(Content, storage.Target{Locale: "en"}) || principal.Access.Item(Settings, storage.Target{Locale: "en"}) || principal.Access.Item(Discussion, storage.Target{Locale: "en"}) {
		t.Fatal("publisher grant allowed a capability outside its set")
	}
	principal = makePrincipal(Admin, "")
	if !principal.Access.Site(Settings) || !principal.Access.Item(Publish, storage.Target{Locale: "uk"}) ||
		!principal.Access.Item(Discussion, storage.Target{Locale: "uk"}) || principal.Access.Item("unknown", storage.Target{Locale: "en"}) {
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
