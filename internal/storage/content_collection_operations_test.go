package storage

import (
	"crypto/sha256"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestContentCollectionSelectorsContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	now := sharedMCPClock
	s.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	denied := func(err error) {
		t.Helper()
		if err == nil {
			t.Fatal("collection released without current exact issuing authority")
		}
	}
	admin := analyticsOperationSession(t, s, contractSite, "collection-admin", UserGrant{Role: "admin"}, true)
	other := analyticsOperationSession(t, s, contractSite, "collection-other", UserGrant{Role: "editor"}, false)
	typeA, typeB := uuid.New(), uuid.New()
	for _, def := range []TypeDefinition{{SiteID: contractSite, TypeID: typeA, Namespace: "alpha", Key: "post", Label: "A"}, {SiteID: contractSite, TypeID: typeB, Namespace: "beta", Key: "post", Label: "B"}} {
		must(s.ProvisionType(ctx, def))
	}
	draft := func(typ, owner uuid.UUID, locale, title string) uuid.UUID {
		t.Helper()
		item, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: typ, OwnerID: owner, EditorID: owner, Locale: locale, Title: title, Body: []byte("[]")})
		must(err)
		return item.ContentID
	}
	first := draft(typeA, admin.ActorID, "en", "Garden first")
	second := draft(typeA, other.ActorID, "en", "Garden second")
	status, err := s.ContentStatus(ctx, contractSite, first)
	must(err)
	_, err = s.CreateTranslationDraft(ctx, TranslationDraftInput{SiteID: contractSite, SourceContentID: first, OwnerID: admin.ActorID, EditorID: admin.ActorID, SourceRevision: status.DraftRevision, ExpectedSourceVersion: status.Version, Locale: "uk", Title: "Hidden sibling", Slug: "hidden-sibling", Body: []byte("[]")})
	must(err)

	_ = draft(typeA, admin.ActorID, "uk", "Hidden locale")
	_ = draft(typeB, admin.ActorID, "en", "Garden wrong type")
	policy := PersonalKeyPolicy{Operations: []string{"listArticles", "listArticleFilters"}, Scope: PersonalKeyScope{Locale: "en", TypeID: &typeA}, ExpiresAt: now.Add(time.Hour)}
	issued, err := s.CreatePersonalKey(ctx, admin, "Scoped discovery", policy)
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: admin.ActorID, ExpectedEpoch: admin.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: "listArticles"}
	collection, err := s.PrepareContentCollection(ctx, key, "listArticles")
	must(err)
	if collection.Scope.TypeID != typeA || collection.Scope.Locale != "en" || collection.ActorID != admin.ActorID || collection.Empty {
		t.Fatal("key selectors or real actor lost")
	}
	for _, search := range []bool{false, true} {
		var rows []EditorialItem
		if search {
			rows, err = s.SearchEditorial(ctx, collection.Scope, uuid.Nil, 101, "Garden")
		} else {
			rows, err = s.EditorialList(ctx, collection.Scope, uuid.Nil, 101)
		}
		must(err)
		if len(rows) != 2 {
			t.Fatal("keyset/search ignored exact type UUID", len(rows))
		}
		for _, row := range rows {
			if row.TypeID != typeA || row.Locale != "en" {
				t.Fatal("collection exposed wrong type or locale")
			}
		}
	}
	page, err := s.ContentLibrary(ctx, ContentLibraryQuery{Scope: collection.Scope, ActorID: collection.ActorID, Limit: 100})
	must(err)
	if len(page.Items) != 2 || page.Total != 2 {
		t.Fatal("numbered page/total ignored exact type UUID")
	}
	for _, item := range page.Items {
		if len(item.Translations) != 0 {
			t.Fatal("key locale scope exposed another translation")
		}
	}
	mine, err := s.ContentLibrary(ctx, ContentLibraryQuery{Scope: collection.Scope, ActorID: collection.ActorID, Status: LibraryMine, Limit: 100})
	must(err)
	if mine.Total != 1 || mine.Items[0].ContentID != first {
		t.Fatal("Mine used the wrong issuing actor")
	}
	key.Operation = "listArticleFilters"
	filtersProof, err := s.PrepareContentCollection(ctx, key, key.Operation)
	must(err)
	filters, err := s.ContentLibraryFilters(ctx, filtersProof.Scope, filtersProof.ActorID, filtersProof.CanPublish)
	must(err)
	if filters.Counts.All != 2 || filters.Counts.Mine != 1 || len(filters.Locales) != 1 || filters.Locales[0] != "en" {
		t.Fatal("filter counts/choices ignored intersected scope")
	}
	// An object-restricted owner remains restricted even with an unselected key policy.
	reader := analyticsOperationSession(t, s, contractSite, "collection-reader", UserGrant{Role: "translator", Locale: "en", ObjectID: first}, false)
	scoped, err := s.PrepareContentCollection(ctx, OperationAuthority(reader), "listArticles")
	must(err)
	rows, err := s.EditorialList(ctx, scoped.Scope, uuid.Nil, 101)
	must(err)
	if len(rows) != 1 || rows[0].ContentID != first || scoped.CanPublish {
		t.Fatal("scoped reader gained another object or publication authority")
	}
	// Per-call general OAuth uses the real consenting actor and owner scope.
	config, err := s.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("collection-config")))
	must(err)
	delegated := issueAnalyticsOAuth(t, ctx, s, reader, config, "admin:read", "listArticles", "listArticleFilters")
	oauth, err := s.LookupRemoteMCPOperation(ctx, delegated.authority, "listArticles")
	must(err)
	proof, err := s.PrepareContentCollection(ctx, oauth, oauth.Operation)
	must(err)
	if proof.ActorID != reader.ActorID || proof.Scope.ContentID != first || proof.Scope.Locale != "en" {
		t.Fatal("OAuth collection invented a selected article or actor")
	}
	must(s.FenceOperationRelease(ctx, proof.Release))
	now = sharedMCPClock.Add(16 * time.Minute)
	denied(s.FenceOperationRelease(ctx, proof.Release))
	now = sharedMCPClock
	must(s.RevokeRemoteMCP(ctx, contractSite, reader.ActorID, delegated.id, reader.SessionDigest))
	denied(s.FenceOperationRelease(ctx, proof.Release))
	// Exact reductions and revocation fence already prepared collection metadata.
	policy.Operations = []string{"listArticles"}
	_, err = s.ReducePersonalKey(ctx, admin, key.KeyID, 1, policy)
	must(err)
	denied(s.FenceOperationRelease(ctx, filtersProof.Release))
	key.Operation = "listArticles"
	key.KeyVersion = 2
	collection, err = s.PrepareContentCollection(ctx, key, key.Operation)
	must(err)
	_, err = s.RevokePersonalKey(ctx, admin, key.KeyID, 2)
	must(err)
	denied(s.FenceOperationRelease(ctx, collection.Release))
	collection, err = s.PrepareContentCollection(ctx, OperationAuthority(reader), "listArticles")
	must(err)
	_, err = s.SetManagedSiteUserGrant(ctx, contractSite, admin.ActorID, reader.ActorID, 1, UserGrant{Role: "translator", Locale: "en", ObjectID: second})
	must(err)
	denied(s.FenceOperationRelease(ctx, collection.Release))
	stale := OperationAuthority(admin)
	stale.ExpectedEpoch = uuid.New()
	_, err = s.PrepareContentCollection(ctx, stale, "listArticles")
	denied(err)
	must(s.VerifyPersonalKeys(ctx))
	must(s.VerifyRemoteMCPState(ctx))
}
