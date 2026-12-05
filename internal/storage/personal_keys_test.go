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
	"pressprout/internal/machineops"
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

func TestPersonalKeyPolicyIsExplicitConjunctiveAndReducible(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	typ, content := uuid.New(), uuid.New()
	input := PersonalKeyPolicy{Operations: []string{PersonalKeySave, PersonalKeyArticle}, Scope: PersonalKeyScope{Locale: "uk", TypeID: &typ, ContentID: &content}, ExpiresAt: now.Add(time.Hour)}
	policy, err := normalizePersonalKeyPolicy(input, now)
	if err != nil {
		t.Fatal(err)
	}
	status := ContentStatus{ContentID: content, TypeID: typ, Locale: "uk"}
	if !policy.covers(status) || !policy.allows(PersonalKeySave) || policy.allows("publish") {
		t.Fatal("policy not exact")
	}
	for _, other := range []ContentStatus{{ContentID: uuid.New(), TypeID: typ, Locale: "uk"}, {ContentID: content, TypeID: uuid.New(), Locale: "uk"}, {ContentID: content, TypeID: typ, Locale: "en"}} {
		if policy.covers(other) {
			t.Fatal("selectors were treated as alternatives")
		}
	}
	public := policy.public()
	public.Operations[0] = "publish"
	*public.Scope.TypeID = uuid.New()
	if !policy.covers(status) || !policy.allows(PersonalKeyArticle) {
		t.Fatal("public metadata mutated policy")
	}
	reduced := policy
	reduced.operations, _ = machineops.New([]string{PersonalKeyArticle})
	reduced.expires = now.Add(30 * time.Minute)
	if !reduced.reduces(policy) {
		t.Fatal("valid reduction refused")
	}
	for _, wider := range []personalKeyPolicy{{operations: policy.operations, locale: "", typ: typ, content: content, expires: policy.expires}, {operations: policy.operations, locale: "uk", content: content, expires: policy.expires}, {operations: policy.operations, locale: "uk", typ: typ, expires: policy.expires}, {operations: policy.operations, locale: "uk", typ: typ, content: content, expires: policy.expires.Add(time.Second)}} {
		if wider.reduces(policy) {
			t.Fatal("policy widened")
		}
	}
	for _, operations := range [][]string{nil, {}, {PersonalKeySave}, {PersonalKeyArticle, PersonalKeyArticle}, {"publishEverything"}, {"*"}} {
		bad := input
		bad.Operations = operations
		if _, err := normalizePersonalKeyPolicy(bad, now); !errors.Is(err, ErrInvalid) {
			t.Fatal("unsupported or implicit operations accepted")
		}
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
