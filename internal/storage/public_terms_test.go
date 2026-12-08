package storage

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/password"
)

func TestPublicTermDiscoveryContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, typ := uuid.New(), uuid.New(), uuid.New()
	actor, err := s.CreateSiteUser(ctx, site, "term-public-owner", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	settings := defaultReadingSettings()
	settings.Locales = append(settings.Locales, HomepageLocale{Locale: "uk"})
	_, err = s.SetReadingSettings(ctx, site, host, 0, settings)
	must(err)
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "terms", Key: "article", Label: "Article"}))
	register := func(label, slug, kind, locale string, id uuid.UUID) TaxonomyTerm {
		t.Helper()
		term, e := s.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: site, TermID: id, Kind: kind, Locale: locale, Label: label, Slug: slug})
		must(e)
		return term
	}
	visible := register("Visible", "visible", "category", "en", uuid.Nil)
	other := register("Other", "other", "category", "en", uuid.Nil)
	hidden := register("DRAFT-ONLY", "draft-only", "category", "en", uuid.Nil)
	privateTerm := register("PRIVATE-ONLY", "private-only", "category", "en", uuid.Nil)
	_ = register("Видиме", "видиме", "category", "uk", visible.ID)
	makeItem := func(term uuid.UUID, locale, path, visibility string, h uuid.UUID, body string) Snapshot {
		t.Helper()
		item, e := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: locale, Title: "Fixture", Body: []byte(body), TermIDs: []uuid.UUID{term}})
		must(e)
		if visibility != "draft" {
			_, e = s.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: item.ContentID, ActorID: actor, ExpectedVersion: item.Version}, HostID: h, Revision: item.Revision, Path: path, Visibility: visibility})
			must(e)
		}
		return item
	}
	first := makeItem(visible.ID, "en", "/first", "public", host, `{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"noindex":true}}`)
	_ = makeItem(visible.ID, "en", "/second", "public", host, `[]`)
	_ = makeItem(other.ID, "en", "/other", "public", host, `[]`)
	_ = makeItem(hidden.ID, "en", "/draft", "draft", host, `[]`)
	protected := makeItem(privateTerm.ID, "en", "/private", "private", host, `[]`)
	verifier, err := password.NewVerifier("fixture protected article")
	must(err)
	must(s.SetArticlePassword(ctx, PublicationChange{SiteID: site, ContentID: protected.ContentID, ActorID: actor, ExpectedVersion: 2}, verifier))
	_ = makeItem(privateTerm.ID, "en", "/wrong-host", "public", uuid.New(), `[]`)
	_ = makeItem(visible.ID, "uk", "/uk/article", "public", host, `[]`)
	q := PublicContentQuery{SiteID: site, HostID: host, Locale: "en", Limit: 51}
	rows, err := s.ListPublicTerms(ctx, q, "category", uuid.Nil)
	must(err)
	if len(rows) != 2 {
		t.Fatalf("eligible terms=%d", len(rows))
	}
	counts := map[uuid.UUID]int64{}
	for _, row := range rows {
		counts[row.ID] = row.PublishedCount
	}
	if counts[visible.ID] != 2 || counts[other.ID] != 1 {
		t.Fatal("public counts include nonpublic membership")
	}
	q.Limit = 1
	one, err := s.ListPublicTerms(ctx, q, "category", uuid.Nil)
	must(err)
	two, err := s.ListPublicTerms(ctx, q, "category", one[0].ID)
	must(err)
	if len(two) != 1 || one[0].ID == two[0].ID {
		t.Fatal("term keyset changed")
	}
	q.Limit = 51
	q.Locale = "uk"
	localized, err := s.ListPublicTerms(ctx, q, "category", uuid.Nil)
	must(err)
	if len(localized) != 1 || localized[0].ID != visible.ID || localized[0].PublishedCount != 1 {
		t.Fatal("locale leaked or fallback used")
	}
	q.Locale = "fr"
	if _, err = s.ListPublicTerms(ctx, q, "category", uuid.Nil); !errors.Is(err, ErrNotFound) {
		t.Fatal("unconfigured locale accepted", err)
	}
	_, err = s.SaveDraft(ctx, SaveDraftInput{ContentID: first.ContentID, TypeID: typ, EditorID: actor, ExpectedVersion: 2, Title: "PRIVATE-DRAFT", Body: []byte(`[]`), TermIDs: []uuid.UUID{hidden.ID}})
	must(err)
	q.Locale = "en"
	rows, err = s.ListPublicTerms(ctx, q, "category", uuid.Nil)
	must(err)
	counts = map[uuid.UUID]int64{}
	for _, row := range rows {
		counts[row.ID] = row.PublishedCount
	}
	if counts[visible.ID] != 2 || counts[hidden.ID] != 0 {
		t.Fatal("draft assignments affected public counts")
	}
	must(s.Unpublish(ctx, PublicationChange{SiteID: site, ContentID: first.ContentID, ActorID: actor, ExpectedVersion: 3}))
	rows, err = s.ListPublicTerms(ctx, q, "category", uuid.Nil)
	must(err)
	counts = map[uuid.UUID]int64{}
	for _, row := range rows {
		counts[row.ID] = row.PublishedCount
	}
	if counts[visible.ID] != 1 {
		t.Fatal("withdrawn member retained in count")
	}
	_, err = s.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: site, TermID: visible.ID, Kind: "category", Locale: "en", Label: "Renamed", Slug: "renamed"})
	must(err)
	rows, err = s.ListPublicTerms(ctx, q, "category", uuid.Nil)
	must(err)
	found := false
	for _, row := range rows {
		if row.ID == visible.ID && row.Label == "Renamed" && row.Slug == "renamed" && row.PublishedCount == 1 {
			found = true
		}
	}
	if !found {
		t.Fatal("term rename did not reach public discovery")
	}
}
