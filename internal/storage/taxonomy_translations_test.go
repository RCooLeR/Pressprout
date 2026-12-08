package storage

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

func TestTaxonomyTranslationsContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	second, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	source := TaxonomyTermInput{SiteID: contractSite, Kind: "category", Locale: "en", Label: "Coffee", Slug: "coffee"}
	term, err := store.RegisterTaxonomyTerm(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	source.TermID = term.ID
	create := func(db *Store, locale, label, slug string) (TaxonomyTerm, error) {
		return db.CreateTaxonomyTranslation(ctx, contractSite, term.ID, locale, label, slug, "")
	}
	if _, err := create(store, "EN", source.Label, source.Slug); !errors.Is(err, ErrTaxonomyTranslationExists) || !errors.Is(err, ErrConflict) {
		t.Fatalf("repeat create did not preserve the existing locale: %v", err)
	}
	if _, err := create(store, "en", "Would overwrite", "would-overwrite"); !errors.Is(err, ErrTaxonomyTranslationExists) {
		t.Fatalf("create did not reject a change to an existing locale: %v", err)
	}
	for _, key := range [][2]uuid.UUID{{uuid.New(), term.ID}, {contractSite, uuid.New()}} {
		if _, err := store.CreateTaxonomyTranslation(ctx, key[0], key[1], "de", "Label", "label", ""); !errors.Is(err, ErrNotFound) {
			t.Fatalf("invalid owner created a translation: %v", err)
		}
		if _, err := store.ListTaxonomyTranslations(ctx, key[0], key[1], "", 10); !errors.Is(err, ErrNotFound) {
			t.Fatalf("invalid owner listed translations: %v", err)
		}
	}
	if _, err := create(store, "en_US", "Label", "label"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad locale accepted: %v", err)
	}
	if _, err := store.ListTaxonomyTranslations(ctx, contractSite, term.ID, "en", 102); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversized page accepted: %v", err)
	}
	if _, err := store.ListTaxonomyTranslations(ctx, contractSite, term.ID, "en_US", 1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid locale cursor accepted: %v", err)
	}

	occupied, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: contractSite, Kind: source.Kind,
		Locale: "fr", Label: "Occupied", Slug: "occupied"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: contractSite, TermID: occupied.ID, Kind: occupied.Kind,
		Locale: occupied.Locale, Label: occupied.Label, Slug: "other-canonical"}); err != nil {
		t.Fatal(err)
	}
	if _, err := create(store, "fr", "Café", "occupied"); !errors.Is(err, ErrConflict) || errors.Is(err, ErrTaxonomyTranslationExists) {
		t.Fatalf("retained slug was not treated as a distinct conflict: %v", err)
	}
	fr, err := create(store, "FR", "Café", "cafe%CC%81")
	if err != nil || fr.ID != term.ID || fr.Kind != term.Kind || fr.Locale != "fr" || fr.Slug != "café" {
		t.Fatalf("created translation = %+v, %v", fr, err)
	}
	type receipt struct {
		term TaxonomyTerm
		err  error
	}
	start, done := make(chan struct{}), make(chan receipt, 2)
	for i, db := range []*Store{store, second} {
		go func() {
			<-start
			localized, err := create(db, "UK", "Coffee", fmt.Sprintf("coffee-uk-%d", i))
			done <- receipt{localized, err}
		}()
	}
	close(start)
	var uk TaxonomyTerm
	for range 2 {
		result := <-done
		switch {
		case result.err == nil && uk.ID == uuid.Nil:
			uk = result.term
		case errors.Is(result.err, ErrTaxonomyTranslationExists):
		default:
			t.Fatalf("unexpected concurrent result: %+v", result)
		}
	}
	if uk.ID != term.ID || uk.Locale != "uk" {
		t.Fatalf("one writer should win the locale, got %+v", uk)
	}
	if aliases, err := second.ListTaxonomyAliases(ctx, contractSite, uk.ID, uk.Locale, "", 10); err != nil || len(aliases) != 0 {
		t.Fatalf("losing writer left a claim: %v, %v", aliases, err)
	}
	for _, page := range []struct {
		after string
		limit int
		want  []TaxonomyTerm
	}{
		{"", 1, []TaxonomyTerm{term}}, {"EN", 2, []TaxonomyTerm{fr, uk}}, {"fr", 10, []TaxonomyTerm{uk}}, {"uk", 1, []TaxonomyTerm{}},
	} {
		locales, err := second.ListTaxonomyTranslations(ctx, contractSite, term.ID, page.after, page.limit)
		if err != nil || locales == nil || !slices.Equal(locales, page.want) {
			t.Fatalf("page after %q: %+v, %v, want %+v", page.after, locales, err, page.want)
		}
	}
	frenchTag, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: contractSite, Kind: "tag", Locale: "fr", Label: "Different", Slug: fr.Slug})
	if err != nil || frenchTag.ID == fr.ID {
		t.Fatalf("tag and category locale namespaces combined: %+v %v", frenchTag, err)
	}
	if err := store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "locale", Label: "Locale"}); err != nil {
		t.Fatal(err)
	}
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: contractActor, EditorID: contractActor,
		Locale: "en", Title: "Article", Slug: "article", Body: []byte(`[]`), TermIDs: []uuid.UUID{term.ID}})
	if err != nil {
		t.Fatal(err)
	}
	publication, err := store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: draft.ContentID,
		ActorID: contractActor, ExpectedVersion: draft.Version}, HostID: contractHost, Revision: draft.Revision, Path: "/en/article", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	source.Slug = "current"
	current, err := store.RegisterTaxonomyTerm(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	traces := diagnostics.NewStore(8, 0)
	query := ArchiveQuery{SiteID: contractSite, HostID: contractHost, Locale: "en", Limit: 10}
	check := func(slug string, richer bool, calls int) TaxonomyArchivePage {
		t.Helper()
		request, capture := traces.Begin(ctx, contractSite, "GET", "/")
		var page TaxonomyArchivePage
		var err error
		if richer {
			page, err = second.PublicTaxonomyPage(request, query, source.Kind, slug)
		} else {
			page.Term, page.Items, err = second.PublicTaxonomy(request, query, source.Kind, slug)
		}
		traces.Finish(capture)
		trace := traces.Latest(contractSite, 1)
		if err != nil || len(trace) != 1 || trace[0].SQLCalls != calls {
			t.Fatalf("archive %q uses unexpected SQL: %v, %+v", slug, err, trace)
		}
		return page
	}
	group := []TaxonomyTerm{current, fr, uk}
	page := check(current.Slug, true, 3)
	if page.Term != current || len(page.Items) != 1 || page.Items[0].ContentID != publication.ContentID || !slices.Equal(page.Translations, group) {
		t.Fatalf("canonical page = %+v", page)
	}
	if alias := check(term.Slug, true, 1); alias.Term != current || alias.Items != nil || alias.Translations != nil {
		t.Fatalf("alias carried archive data: %+v", alias)
	}
	if legacy := check(current.Slug, false, 2); len(legacy.Items) != 1 || legacy.Translations != nil {
		t.Fatalf("legacy API statistics changed: %+v", legacy)
	}
	query.After = &ArchiveCursor{PublishedAt: publication.PublishedAt, ContentID: publication.ContentID}
	if next := check(current.Slug, true, 2); next.Translations != nil {
		t.Fatalf("continuation carries alternates: %+v", next)
	}
	query.After, query.Locale = nil, "fr"
	if empty := check(fr.Slug, true, 3); len(empty.Items) != 0 || !slices.Equal(empty.Translations, group) {
		t.Fatalf("archive translations depended on article membership: %+v", empty)
	}
	for i := len(group); i <= MaxLanguageAlternates; i++ {
		if _, err := create(store, fmt.Sprintf("en-x-test%d", i), "Optional locale", "optional"); err != nil {
			t.Fatal(err)
		}
	}
	if overflow := check(fr.Slug, true, 3); overflow.Translations != nil {
		t.Fatal("oversized translation cluster produced partial alternates")
	}
}
