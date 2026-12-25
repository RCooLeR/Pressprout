package storage

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestTaxonomyContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	t.Run("expected localization", func(t *testing.T) {
		testTaxonomyLocalizationExpected(t, ctx, store, engine, dsn)
	})
	category, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: contractSite,
		Kind: "category", Locale: "en", Label: "Coffee", Slug: "cafe%CC%81"})
	if err != nil || category.Slug != "café" {
		t.Fatalf("register canonical term returned %+v, %v", category, err)
	}
	otherSite, foreignHost := uuid.New(), uuid.New()
	uk, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: contractSite, TermID: category.ID,
		Kind: "category", Locale: "uk", Label: "Кава", Slug: "кава"})
	if err != nil || uk.ID != category.ID {
		t.Fatalf("localized identity changed: %+v, %v", uk, err)
	}
	if _, err = store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: contractSite,
		Kind: "category", Locale: "en", Label: "Duplicate", Slug: "caf%C3%A9"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("canonical slug collision returned %v", err)
	}
	if _, err = store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: otherSite, TermID: category.ID,
		Kind: "category", Locale: "en", Label: "Cross-site", Slug: "other"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another site updated a term: %v", err)
	}
	tag, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: contractSite, Kind: "tag",
		Locale: "en", Label: "Guide", Slug: "guide"})
	if err != nil {
		t.Fatal(err)
	}
	outside, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: otherSite, Kind: "tag",
		Locale: "en", Label: "Foreign", Slug: "foreign"})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType,
		Namespace: "taxonomy", Key: "article", Label: "Taxonomy article"}); err != nil {
		t.Fatal(err)
	}
	newDraft := func(locale string, term uuid.UUID) CreateDraftInput {
		return CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: contractActor, EditorID: contractActor,
			Locale: locale, Title: "Taxonomy fixture", Slug: "article", Body: []byte(`[]`), TermIDs: []uuid.UUID{term}}
	}
	for _, bad := range []CreateDraftInput{newDraft("uk", tag.ID), newDraft("en", outside.ID)} {
		if _, err = store.CreateDraft(ctx, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("cross-locale or cross-site assignment returned %v", err)
		}
	}
	original, err := store.CreateDraft(ctx, newDraft("en", category.ID))
	if err != nil {
		t.Fatal(err)
	}
	localizedInput := newDraft("uk", uk.ID)
	localizedInput.TranslationGroupID = original.TranslationGroupID
	localized, err := store.CreateDraft(ctx, localizedInput)
	if err != nil {
		t.Fatal(err)
	}
	offHost, err := store.CreateDraft(ctx, newDraft("en", category.ID))
	if err != nil {
		t.Fatal(err)
	}
	publish := func(snapshot Snapshot, host uuid.UUID, path string) {
		t.Helper()
		if _, err := store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite,
			ContentID: snapshot.ContentID, ActorID: contractActor, ExpectedVersion: snapshot.Version},
			HostID: host, Revision: snapshot.Revision, Path: path, Visibility: "public"}); err != nil {
			t.Fatal(err)
		}
	}
	publish(original, contractHost, "/en/article")
	publish(localized, contractHost, "/uk/стаття")
	publish(offHost, foreignHost, "/en/other-host")
	save := func(version int64, terms []uuid.UUID) Snapshot {
		t.Helper()
		snap, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: original.ContentID, TypeID: contractType,
			EditorID: contractActor, ExpectedVersion: version, Title: "Edited draft", Slug: "article", Body: []byte(`[]`), TermIDs: terms})
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	draft := save(original.Version+1, []uuid.UUID{tag.ID})
	omitted := save(draft.Version, nil)
	if len(omitted.TermIDs) != 1 || omitted.TermIDs[0] != tag.ID {
		t.Fatal("legacy draft update dropped existing terms")
	}
	query := ArchiveQuery{SiteID: contractSite, HostID: contractHost, Locale: "en", Limit: 3}
	term, items, err := store.PublicTaxonomy(ctx, query, "category", "caf%C3%A9")
	if err != nil || term.ID != category.ID || term.Label != "Coffee" || len(items) != 1 ||
		items[0].ContentID != original.ContentID || items[0].Revision != original.Revision {
		t.Fatalf("term listing leaked a draft or wrong host: %+v, %v", items, err)
	}
	if _, items, err = store.PublicTaxonomy(ctx, query, "tag", "guide"); err != nil || len(items) != 0 {
		t.Fatalf("unpublished term assignment leaked: %+v, %v", items, err)
	}
	query.Locale = "uk"
	term, items, err = store.PublicTaxonomy(ctx, query, "category", "%D0%BA%D0%B0%D0%B2%D0%B0")
	if err != nil || term.ID != category.ID || term.Label != "Кава" || len(items) != 1 || items[0].ContentID != localized.ContentID {
		t.Fatalf("localized listing mixed languages: %+v, %v", items, err)
	}
	cleared := save(omitted.Version, []uuid.UUID{})
	if len(cleared.TermIDs) != 0 {
		t.Fatal("explicit empty term list did not clear associations")
	}
	restored, err := store.RestoreRevision(ctx, RestoreRevisionInput{Scope: EditorialScope{SiteID: contractSite, Reach: EverythingReach()},
		ContentID: original.ContentID, EditorID: contractActor, Revision: omitted.Revision, ExpectedVersion: cleared.Version})
	if err != nil || len(restored.TermIDs) != 1 || restored.TermIDs[0] != tag.ID {
		t.Fatalf("history restore did not preserve exact term membership: %v", err)
	}
	publish(restored, contractHost, "/en/article")
	query.Locale = "en"
	if _, items, err = store.PublicTaxonomy(ctx, query, "category", "café"); err != nil || len(items) != 0 {
		t.Fatalf("old membership survived republish: %+v, %v", items, err)
	}
	if _, items, err = store.PublicTaxonomy(ctx, query, "tag", "guide"); err != nil || len(items) != 1 || items[0].Revision != restored.Revision {
		t.Fatalf("new membership was not published: %+v, %v", items, err)
	}
	t.Run("hierarchy, descriptions, counts and deletion", func(t *testing.T) {
		testTaxonomyHierarchy(t, ctx, store, engine, dsn)
	})
}
