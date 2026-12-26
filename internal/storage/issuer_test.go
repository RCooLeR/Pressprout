package storage

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestIssuerContextBinding(t *testing.T) {
	base := context.Background()
	if hasIssuer(base) {
		t.Fatal("background context should have no issuer")
	}
	auth := EditorialAuthority{
		Kind:          EditorialSession,
		SiteID:        uuid.New(),
		ActorID:       uuid.New(),
		SessionDigest: [32]byte{1, 2, 3},
		ExpectedEpoch: uuid.New(),
	}
	acc := (UserGrant{Role: "editor", Locale: "uk"}).Access()
	bound := WithIssuer(base, auth, acc)
	got, ok := issuerFromContext(bound)
	if !ok || got.authority != auth || !got.granted.Equal(acc) {
		t.Fatalf("WithIssuer roundtrip mismatch: ok=%v got=%+v", ok, got)
	}
	cleared := WithoutIssuer(bound)
	if hasIssuer(cleared) {
		t.Fatal("WithoutIssuer must suppress parent issuer binding")
	}
	// Re-binding after WithoutIssuer works for nested calls.
	rebound := WithIssuer(cleared, auth, acc)
	if !hasIssuer(rebound) {
		t.Fatal("WithIssuer after WithoutIssuer should restore issuer")
	}
}

func TestNarrowPersonalKeyAccess(t *testing.T) {
	admin := UserGrant{Role: "admin"}
	enContent := personalKeyPolicy{locale: "en", capabilities: capContent | capSEO}
	acc := narrowPersonalKeyAccess(admin, enContent)
	garden := uuid.New()
	enTarget := TargetFor(garden, "en", uuid.New(), uuid.New())
	ukTarget := TargetFor(garden, "uk", uuid.New(), uuid.New())
	if !acc.Item(CapContent, enTarget) || !acc.Item(CapSEO, enTarget) {
		t.Fatal("narrowed personal key lost allowed capability in its locale")
	}
	if acc.Item(CapContent, ukTarget) || acc.Site(CapSettings) || acc.Item(CapPublish, enTarget) {
		t.Fatal("narrowed personal key escaped locale or capability bound")
	}
	// Disjoint grant locale and key locale yields zero access.
	ukEditor := UserGrant{Role: "editor", Locale: "uk"}
	disjoint := narrowPersonalKeyAccess(ukEditor, enContent)
	if disjoint.Anywhere(CapContent) || disjoint.Anywhere(CapReadDraft) {
		t.Fatal("disjoint user/key locales must allow nothing")
	}
	// Narrowed access Equality detects role changes and capability reductions.
	reduced := narrowPersonalKeyAccess(admin, personalKeyPolicy{locale: "en", capabilities: capContent})
	if acc.Equal(reduced) {
		t.Fatal("narrowed key access must not compare equal after capability reduction")
	}
	editor := UserGrant{Role: "editor"}
	if acc.Equal(narrowPersonalKeyAccess(editor, enContent)) {
		t.Fatal("narrowed key access must not compare equal after owner role change")
	}
}

func TestProveIssuerNoBindingAndInvalidKind(t *testing.T) {
	s := &Store{}
	if err := s.proveIssuer(context.Background(), nil); err != nil {
		t.Fatalf("no issuer should be a no-op, got %v", err)
	}
	invalid := WithIssuer(context.Background(), EditorialAuthority{Kind: EditorialCredentialKind(99)}, Access{})
	if err := s.proveIssuer(invalid, nil); !errors.Is(err, ErrEditorialCredentials) {
		t.Fatalf("invalid issuer kind = %v, want ErrEditorialCredentials", err)
	}
}
