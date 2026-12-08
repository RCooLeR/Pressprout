package storage

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

// Article pages carry the revision's categories and tags in its language, and
// renaming a tag changes the render gate, so a cached page renders again.
func TestPublicArticleTermsContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, typ := uuid.New(), uuid.New(), uuid.New()
	actor, err := s.CreateSiteUser(ctx, site, "article-terms-owner", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	settings := defaultReadingSettings()
	settings.Locales = append(settings.Locales, HomepageLocale{Locale: "uk"})
	_, err = s.SetReadingSettings(ctx, site, host, 0, settings)
	must(err)
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "terms", Key: "article", Label: "Article"}))
	register := func(label, slug, kind, locale string, id uuid.UUID) TaxonomyTerm {
		t.Helper()
		term, err := s.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: site, TermID: id, Kind: kind, Locale: locale, Label: label, Slug: slug})
		must(err)
		return term
	}
	news := register("News", "news", "category", "en", uuid.Nil)
	golang := register("go", "go", "tag", "en", uuid.Nil)
	apis := register("APIs", "apis", "tag", "en", uuid.Nil)
	_ = register("Го", "go", "tag", "uk", golang.ID)
	publish := func(path string, terms []uuid.UUID) Snapshot {
		t.Helper()
		item, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Tagged", Body: []byte(`[]`), TermIDs: terms})
		must(err)
		_, err = s.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: item.ContentID, ActorID: actor, ExpectedVersion: item.Version},
			HostID: host, Revision: item.Revision, Path: path, Visibility: "public"})
		must(err)
		return item
	}
	tagged := publish("/tagged", []uuid.UUID{golang.ID, news.ID, apis.ID})
	_ = publish("/plain", nil)
	link := func(label, slug, kind string) content.TermLink {
		return content.TermLink{Label: label, Slug: slug, URL: content.TaxonomyArchivePath("en", kind, slug)}
	}
	gate, page, err := s.ReadPublicRender(ctx, site, host, "/tagged")
	must(err)
	if gate.TermsGeneration == 0 || !slices.Equal(page.Categories, []content.TermLink{link("News", "news", "category")}) ||
		!slices.Equal(page.Tags, []content.TermLink{link("APIs", "apis", "tag"), link("go", "go", "tag")}) {
		t.Fatalf("terms generation %d, categories %+v, tags %+v", gate.TermsGeneration, page.Categories, page.Tags)
	}
	categories, tags, err := s.ArticleTerms(ctx, site, tagged.ContentID, tagged.Revision, "en")
	must(err)
	if !slices.Equal(categories, page.Categories) || !slices.Equal(tags, page.Tags) {
		t.Fatalf("preview terms %+v %+v", categories, tags)
	}
	plainGate, plain, err := s.ReadPublicRender(ctx, site, host, "/plain")
	must(err)
	if plainGate.TermsGeneration != 0 || plain.Categories != nil || plain.Tags != nil {
		t.Fatalf("an article without terms read %d, %+v, %+v", plainGate.TermsGeneration, plain.Categories, plain.Tags)
	}

	// A renamed tag in the article's language changes the gate and the page.
	_, err = s.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: site, TermID: golang.ID, Kind: "tag", Locale: "en", Label: "Go", Slug: "golang",
		Expected: &TaxonomyTermLocalization{Label: "go", Slug: "go"}})
	must(err)
	renamed, page, err := s.ReadPublicRender(ctx, site, host, "/tagged")
	must(err)
	if renamed == gate || renamed.TermsGeneration == gate.TermsGeneration ||
		!slices.Equal(page.Tags, []content.TermLink{link("APIs", "apis", "tag"), link("Go", "golang", "tag")}) {
		t.Fatalf("after the rename: generation %d, tags %+v", renamed.TermsGeneration, page.Tags)
	}
	// A rename in another language leaves the English page alone.
	_, err = s.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: site, TermID: golang.ID, Kind: "tag", Locale: "uk", Label: "Ґо", Slug: "go",
		Expected: &TaxonomyTermLocalization{Label: "Го", Slug: "go"}})
	must(err)
	again, _, err := s.ReadPublicRender(ctx, site, host, "/tagged")
	must(err)
	if again != renamed {
		t.Fatal("a Ukrainian rename changed the English article's gate")
	}
}
