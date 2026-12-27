package storage

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth"
	"github.com/google/uuid"
)

func TestPersonalKeyCredentialWireContract(t *testing.T) {
	id := uuid.New()
	secret := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{255}, 32))
	raw := "ppk1_" + id.String() + "_" + secret
	parsed, digest, err := ParsePersonalKeyCredential(raw)
	if err != nil || parsed != id || !webauth.EqualHash(digest[:], webauth.HashToken(secret)) {
		t.Fatal("canonical key did not use the Kit encoded-secret hash")
	}
	decodedHash := sha256.Sum256(bytes.Repeat([]byte{255}, 32))
	if digest == decodedHash || !strings.Contains(secret, "_") {
		t.Fatal("fixture failed to distinguish decoded entropy and underscore boundaries")
	}
	for _, bad := range []string{"", raw + "=", strings.ToUpper(raw), "ppk2_" + raw[5:], raw[:41] + "-" + raw[42:], "ppk1_" + uuid.Nil.String() + "_" + secret, raw[:84] + "a", raw[:42] + strings.Repeat("!", 43)} {
		parsed, digest, err := ParsePersonalKeyCredential(bad)
		if !errors.Is(err, ErrEditorialCredentials) || parsed != uuid.Nil || digest != [32]byte{} {
			t.Fatal("ambiguous key accepted or digest leaked on failure")
		}
	}
	generated, stored, err := newPersonalKeyCredential(id)
	if err != nil {
		t.Fatal(err)
	}
	parsed, digest, err = ParsePersonalKeyCredential(generated)
	if err != nil || parsed != id || !webauth.EqualHash(digest[:], stored) {
		t.Fatal("new credential and verifier disagree")
	}
}

func TestPersonalKeyPolicyHoldsCapabilitiesAndReduces(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	input := PersonalKeyPolicy{Capabilities: []string{"content", "seo"}, Locale: "uk", ExpiresAt: now.Add(time.Hour)}
	policy, err := normalizePersonalKeyPolicy(input, now)
	if err != nil {
		t.Fatal(err)
	}
	status := ContentStatus{ContentID: uuid.New(), TypeID: uuid.New(), Locale: "uk"}
	if !policy.covers(status) || !policy.allows(PersonalKeySave) || !policy.allows(PersonalKeyArticle) || !policy.allows("saveEditorialSEO") || policy.allows("publish") {
		t.Fatal("policy did not follow its capabilities")
	}
	if policy.covers(ContentStatus{ContentID: status.ContentID, TypeID: status.TypeID, Locale: "en"}) {
		t.Fatal("key language not applied")
	}
	public := policy.public()
	public.Capabilities[0] = "publish"
	if !policy.allows(PersonalKeySave) || policy.allows("publish") {
		t.Fatal("public metadata mutated policy")
	}
	reduced := policy
	reduced.capabilities = capSEO
	reduced.expires = now.Add(30 * time.Minute)
	if !reduced.reduces(policy) || reduced.allows(PersonalKeySave) || !reduced.allows(PersonalKeyArticle) {
		t.Fatal("valid reduction refused, or reading lost with content")
	}
	for _, wider := range []personalKeyPolicy{
		{capabilities: policy.capabilities | capPublish, locale: "uk", expires: policy.expires},
		{capabilities: policy.capabilities, locale: "", expires: policy.expires},
		{capabilities: policy.capabilities, locale: "uk", expires: policy.expires.Add(time.Second)},
	} {
		if wider.reduces(policy) {
			t.Fatal("policy widened")
		}
	}
	for _, capabilities := range [][]string{nil, {}, {"content", "content"}, {"content.read_draft"}, {"site.operate"}, {"*"}} {
		bad := input
		bad.Capabilities = capabilities
		if _, err := normalizePersonalKeyPolicy(bad, now); !errors.Is(err, ErrInvalid) {
			t.Fatal("unsupported or implied capability accepted")
		}
	}
	// A key narrowed to a language carries language capabilities plus media (scoped by Bug 41), never site-wide settings.
	langMedia := input
	langMedia.Capabilities = []string{"content", "media"}
	if _, err := normalizePersonalKeyPolicy(langMedia, now); err != nil {
		t.Fatalf("a language key refused media capability: %v", err)
	}
	siteWide := input
	siteWide.Capabilities = []string{"content", "settings"}
	if _, err := normalizePersonalKeyPolicy(siteWide, now); !errors.Is(err, ErrInvalid) {
		t.Fatal("a language key accepted a site-wide capability")
	}
	siteWide.Locale = ""
	if _, err := normalizePersonalKeyPolicy(siteWide, now); err != nil {
		t.Fatal(err)
	}
	for _, expiry := range []time.Time{{}, now, now.Add(PersonalKeyMaxLifetime + time.Second)} {
		bad := input
		bad.ExpiresAt = expiry
		if _, err := normalizePersonalKeyPolicy(bad, now); !errors.Is(err, ErrInvalid) {
			t.Fatal("missing/unbounded expiry accepted")
		}
	}
	for _, name := range []string{"", " leading", "trailing ", "line\nbreak", strings.Repeat("a", 81), "line\u2028break"} {
		if validPersonalKeyName(name) {
			t.Fatal("invalid name accepted")
		}
	}
	if !validPersonalKeyName("Інтеграція") || !validPersonalKeyName("تكامل") {
		t.Fatal("native key names refused")
	}
}
