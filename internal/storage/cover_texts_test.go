package storage

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Themes read the cover's media library alt text and caption in the article's
// language, on the article and on archive cards. Another language's texts are
// never used, and editing them changes the render gate.
func TestPublicCoverTextsContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, typ := uuid.New(), uuid.New(), uuid.New()
	actor, err := s.CreateSiteUser(ctx, site, "cover-texts-owner", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	settings := defaultReadingSettings()
	settings.Locales = append(settings.Locales, HomepageLocale{Locale: "uk"}, HomepageLocale{Locale: "pl"})
	_, err = s.SetReadingSettings(ctx, site, host, 0, settings)
	must(err)
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "covers", Key: "article", Label: "Article"}))
	cover := registerEditorialTestMedia(t, ctx, s, site, uuid.Nil, "cover fixture", "image/jpeg")
	must(s.SetMediaEditorial(ctx, site, cover.ID, true))
	must(s.SetFeaturedRendition(ctx, site, cover.ID, &FeaturedRendition{Checksum: strings.Repeat("b", 64), Size: 32, Width: 8, Height: 4, MediaType: "image/jpeg"}))
	english, err := s.SetMediaTexts(ctx, site, cover.ID, "en", 0, "A dog asleep on the porch", "Max after the morning walk")
	must(err)
	_, err = s.SetMediaTexts(ctx, site, cover.ID, "uk", 0, "Пес спить на ґанку", "Макс після ранкової прогулянки")
	must(err)
	publish := func(locale, path string, image *uuid.UUID) {
		t.Helper()
		item, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: locale, Title: "Covered " + locale,
			Body: []byte(`[]`), FeaturedImageVersionID: image, ReferenceScope: &EditorialScope{SiteID: site, Reach: LocaleReach(locale)}})
		must(err)
		_, err = s.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: item.ContentID, ActorID: actor, ExpectedVersion: item.Version},
			HostID: host, Revision: item.Revision, Path: path, Visibility: "public"})
		must(err)
	}
	publish("en", "/covered", &cover.ID)
	publish("uk", "/uk/covered", &cover.ID)
	publish("pl", "/pl/covered", &cover.ID)
	publish("en", "/plain", nil)
	read := func(path string) (PublicRenderGate, PublicPage) {
		t.Helper()
		gate, page, err := s.ReadPublicRender(ctx, site, host, path)
		must(err)
		return gate, page
	}
	gate, page := read("/covered")
	if page.FeaturedImageAlt != "A dog asleep on the porch" || page.FeaturedImageCaption != "Max after the morning walk" {
		t.Fatalf("English cover texts %q, %q", page.FeaturedImageAlt, page.FeaturedImageCaption)
	}
	if _, page := read("/uk/covered"); page.FeaturedImageCaption != "Макс після ранкової прогулянки" || page.FeaturedImageAlt != "Пес спить на ґанку" {
		t.Fatalf("Ukrainian cover texts %q, %q", page.FeaturedImageAlt, page.FeaturedImageCaption)
	}
	if _, page := read("/pl/covered"); page.FeaturedImageVersionID == nil || page.FeaturedImageAlt != "" || page.FeaturedImageCaption != "" {
		t.Fatalf("a language without texts read %q, %q", page.FeaturedImageAlt, page.FeaturedImageCaption)
	}
	if _, page := read("/plain"); page.FeaturedImageAlt != "" || page.FeaturedImageCaption != "" {
		t.Fatal("an article without a cover read cover texts")
	}

	// A new caption changes the gate, so the cached page renders again.
	_, err = s.SetMediaTexts(ctx, site, cover.ID, "en", english.Revision, "A dog asleep on the porch", "Max after a long walk")
	must(err)
	edited, page := read("/covered")
	if edited == gate || page.FeaturedImageCaption != "Max after a long walk" {
		t.Fatalf("after the edit: caption %q, gate changed %v", page.FeaturedImageCaption, edited != gate)
	}

	// Archive cards carry the texts of their own language.
	for locale, want := range map[string]string{"en": "Max after a long walk", "uk": "Макс після ранкової прогулянки", "pl": ""} {
		_, items, err := s.ListPublishedType(ctx, ArchiveQuery{SiteID: site, HostID: host, Locale: locale, Limit: 10}, "covers", "article")
		must(err)
		found := false
		for _, item := range items {
			if item.PublishedCard != nil && item.FeaturedImageURL != "" {
				found = true
				if item.FeaturedImageCaption != want {
					t.Fatalf("%s archive card caption %q, want %q", locale, item.FeaturedImageCaption, want)
				}
			}
		}
		if !found {
			t.Fatalf("%s archive lists no covered card", locale)
		}
	}
}
