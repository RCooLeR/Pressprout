package storage

import (
	"crypto/sha256"
	"slices"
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
	_ = draft(typeA, other.ActorID, "en", "Garden second")
	status, err := s.ContentStatus(ctx, contractSite, first)
	must(err)
	_, err = s.CreateTranslationDraft(ctx, TranslationDraftInput{SiteID: contractSite, SourceContentID: first, OwnerID: admin.ActorID, EditorID: admin.ActorID, SourceRevision: status.DraftRevision, ExpectedSourceVersion: status.Version, Locale: "uk", Title: "Hidden sibling", Slug: "hidden-sibling", Body: []byte("[]")})
	must(err)

	_ = draft(typeA, admin.ActorID, "uk", "Hidden locale")
	_ = draft(typeB, admin.ActorID, "en", "Garden wrong type")
	policy := PersonalKeyPolicy{Capabilities: keyCapabilities([]string{"listArticles", "listArticleFilters"}), Locale: "en", ExpiresAt: now.Add(time.Hour)}
	issued, err := s.CreatePersonalKey(ctx, admin, "Scoped discovery", policy)
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: admin.ActorID, ExpectedEpoch: admin.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: "listArticles"}
	collection, err := s.PrepareContentCollection(ctx, key, "listArticles")
	must(err)
	if !collection.Scope.Reach.Equal(LocaleReach("en")) || collection.ActorID != admin.ActorID || collection.Empty {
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
		if len(rows) != 3 {
			t.Fatal("keyset/search ignored the key language", len(rows))
		}
		for _, row := range rows {
			if row.Locale != "en" {
				t.Fatal("collection exposed another language")
			}
		}
	}
	page, err := s.ContentLibrary(ctx, ContentLibraryQuery{Scope: collection.Scope, ActorID: collection.ActorID, Limit: 100})
	must(err)
	if len(page.Items) != 3 || page.Total != 3 {
		t.Fatal("numbered page/total ignored the key language")
	}
	for _, item := range page.Items {
		if len(item.Translations) != 0 {
			t.Fatal("key locale scope exposed another translation")
		}
	}
	mine, err := s.ContentLibrary(ctx, ContentLibraryQuery{Scope: collection.Scope, ActorID: collection.ActorID, Status: LibraryMine, Limit: 100})
	must(err)
	if mine.Total != 2 || !slices.ContainsFunc(mine.Items, func(item ContentLibraryItem) bool { return item.ContentID == first }) {
		t.Fatal("Mine used the wrong issuing actor")
	}
	key.Operation = "listArticleFilters"
	filtersProof, err := s.PrepareContentCollection(ctx, key, key.Operation)
	must(err)
	filters, err := s.ContentLibraryFilters(ctx, filtersProof.Scope, filtersProof.ActorID, filtersProof.CanPublish)
	must(err)
	if filters.Counts.All != 3 || filters.Counts.Mine != 2 || len(filters.Locales) != 1 || filters.Locales[0] != "en" {
		t.Fatal("filter counts/choices ignored intersected scope")
	}
	// Duplicate keys across namespaces: type_key matches both while type_id selects only one type.
	byKey := collection.Scope
	byKey.TypeKey = "post"
	if keyList, err := s.EditorialList(ctx, byKey, uuid.Nil, 101); err != nil || len(keyList) != 3 {
		t.Fatalf("type_key list changed: %d %v", len(keyList), err)
	}
	for _, want := range []struct {
		id    uuid.UUID
		count int
	}{{typeA, 2}, {typeB, 1}} {
		byID := collection.Scope
		byID.TypeID = want.id
		listed, err := s.EditorialList(ctx, byID, uuid.Nil, 101)
		if err != nil || len(listed) != want.count {
			t.Fatalf("type_id EditorialList %s: %d %v", want.id, len(listed), err)
		}
		searched, err := s.SearchEditorial(ctx, byID, uuid.Nil, 101, "Garden")
		if err != nil || len(searched) != want.count {
			t.Fatalf("type_id SearchEditorial %s: %d %v", want.id, len(searched), err)
		}
		libPage, err := s.ContentLibrary(ctx, ContentLibraryQuery{Scope: byID, ActorID: collection.ActorID, Limit: 100})
		if err != nil || libPage.Total != int64(want.count) || len(libPage.Items) != want.count {
			t.Fatalf("type_id ContentLibrary %s: %d %v", want.id, libPage.Total, err)
		}
		libFilters, err := s.ContentLibraryFilters(ctx, byID, filtersProof.ActorID, filtersProof.CanPublish)
		if err != nil || libFilters.Counts.All != int64(want.count) {
			t.Fatalf("type_id ContentLibraryFilters %s: %+v %v", want.id, libFilters.Counts, err)
		}
		for _, item := range listed {
			if item.TypeID != want.id {
				t.Fatalf("type_id list returned wrong type %s", item.TypeID)
			}
		}
		for _, item := range searched {
			if item.TypeID != want.id {
				t.Fatalf("type_id search returned wrong type %s", item.TypeID)
			}
		}
	}
	// A language-restricted owner remains restricted even with an unselected key policy.
	reader := analyticsOperationSession(t, s, contractSite, "collection-reader", UserGrant{Role: agentRole(t, s, contractSite, "translator"), Locale: "uk"}, false)
	scoped, err := s.PrepareContentCollection(ctx, OperationAuthority(reader), "listArticles")
	must(err)
	rows, err := s.EditorialList(ctx, scoped.Scope, uuid.Nil, 101)
	must(err)
	if len(rows) != 2 || rows[0].Locale != "uk" || rows[1].Locale != "uk" || scoped.CanPublish {
		t.Fatal("scoped reader gained another language or publication authority")
	}
	// Per-call general OAuth uses the real consenting actor and owner scope.
	config, err := s.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("collection-config")))
	must(err)
	delegated := issueAnalyticsOAuth(t, ctx, s, reader, config, "listArticles", "listArticleFilters")
	oauth, err := s.LookupRemoteMCPOperation(ctx, delegated.authority, "listArticles")
	must(err)
	proof, err := s.PrepareContentCollection(ctx, oauth, oauth.Operation)
	must(err)
	if proof.ActorID != reader.ActorID || proof.Scope.ContentID != uuid.Nil || !proof.Scope.Reach.Equal(LocaleReach("uk")) {
		t.Fatal("OAuth collection invented a selected article or actor")
	}
	must(s.FenceOperationRelease(ctx, proof.Release))
	now = sharedMCPClock.Add(16 * time.Minute)
	denied(s.FenceOperationRelease(ctx, proof.Release))
	now = sharedMCPClock
	must(s.RevokeAgentConnection(ctx, reader, delegated.id))
	denied(s.FenceOperationRelease(ctx, proof.Release))
	// Exact reductions and revocation fence already prepared collection metadata.
	policy.ExpiresAt = policy.ExpiresAt.Add(-time.Minute)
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
	_, err = s.SetManagedSiteUserGrant(ctx, contractSite, admin.ActorID, reader.ActorID, 1, UserGrant{Role: "translator", Locale: "en"})
	must(err)
	denied(s.FenceOperationRelease(ctx, collection.Release))
	stale := OperationAuthority(admin)
	stale.ExpectedEpoch = uuid.New()
	_, err = s.PrepareContentCollection(ctx, stale, "listArticles")
	denied(err)
	must(s.VerifyPersonalKeys(ctx))
	must(s.VerifyRemoteMCPState(ctx))
}
