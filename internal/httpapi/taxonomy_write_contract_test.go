package httpapi

import (
	"errors"
	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/contentservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"testing"
	"time"
)

func TestTaxonomyWriteAuthorityAndCAS(t *testing.T) {
	ctx, s := t.Context(), editorialAITestStore(t)
	site := uuid.New()
	identity := access.New(s)
	password := uuid.NewString()
	actor, err := identity.CreateUser(ctx, site, "taxonomy-operator", password, access.Admin, "", true)
	if err != nil {
		t.Fatal(err)
	}
	session, err := identity.SignIn(ctx, site, "taxonomy-operator", password)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := sessionDigest(session.Token)
	if err != nil {
		t.Fatal(err)
	}
	epoch, err := s.RuntimeEpoch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	native := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
	issued, err := s.CreatePersonalKey(ctx, native, "taxonomy write", storage.PersonalKeyPolicy{Capabilities: keyCapabilities([]string{"createTaxonomyTerm", "updateTaxonomyTerm"}), ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	keyID, keyDigest, err := storage.ParsePersonalKeyCredential(issued.Credential)
	if err != nil {
		t.Fatal(err)
	}
	key, err := s.LookupPersonalKey(ctx, site, keyID)
	if err != nil {
		t.Fatal(err)
	}
	authority := storage.OperationAuthority(storage.EditorialAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: keyID, KeyDigest: keyDigest, KeyVersion: key.Version, Operation: "createTaxonomyTerm"})
	service := contentservice.Service{Store: s}
	in := contentservice.TaxonomyWriteInput{Kind: "category", Locale: "en", Label: "Original", Slug: "original"}
	created, err := service.WriteTaxonomy(ctx, authority, in, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.EncodeTaxonomyWrite(ctx, created); err != nil {
		t.Fatal(err)
	}
	in.ID = created.Term.ID
	in.Label = "Changed"
	in.Slug = "changed"
	in.ExpectedState = &storage.TaxonomyTermSnapshot{Label: "Original", Slug: "original"}
	authority.Operation = "updateTaxonomyTerm"
	updated, err := service.WriteTaxonomy(ctx, authority, in, true)
	if err != nil || updated.Current != nil || updated.Term.Label != "Changed" {
		t.Fatalf("update: %+v %v", updated, err)
	}
	stale, err := service.WriteTaxonomy(ctx, authority, in, true)
	if err != nil || stale.Current == nil || stale.Current.Label != "Changed" {
		t.Fatalf("stale: %+v %v", stale, err)
	}
	if _, err = service.EncodeTaxonomyWrite(ctx, stale); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"en"} {
		if _, err := s.CreatePersonalKey(ctx, native, "restricted write", storage.PersonalKeyPolicy{Locale: scope, Capabilities: keyCapabilities([]string{"updateTaxonomyTerm"}), ExpiresAt: time.Now().Add(time.Hour)}); err == nil {
			t.Fatal("restricted key accepted")
		}
	}
	if _, err := s.RevokePersonalKey(ctx, native, issued.Key.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := service.EncodeTaxonomyWrite(ctx, updated); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatalf("release after revocation: %v", err)
	}
	authority.KeyVersion = key.Version
	authority.Operation = "createTaxonomyTerm"
	if _, err = service.WriteTaxonomy(ctx, authority, in, true); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatalf("wrong grant: %v", err)
	}
}
