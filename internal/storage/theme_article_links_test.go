package storage

import (
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

func TestArchiveArticleTargets(t *testing.T) {
	field := FieldDefinition{ID: uuid.New(), Key: "related", Kind: "reference", ReferenceList: true, ReferenceEditor: "article", Public: true}
	visible := map[uuid.UUID]FieldDefinition{field.ID: field}
	a, b, private, hidden := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	values := []FieldValue{
		{FieldID: field.ID, Ordinal: 2, Reference: &a},
		{FieldID: field.ID, Ordinal: 0, Reference: &b},
		{FieldID: field.ID, Ordinal: 1, Reference: &private},
		{FieldID: uuid.New(), Reference: &hidden},
	}
	targets := newArticleTargets()
	targets.collect(visible, values[:1])
	targets.collect(visible, values)
	if _, found := targets.strict[hidden]; found || len(targets.strict) != 3 {
		t.Fatalf("wrong target set: %+v", targets)
	}
	targets.strict[a], targets.strict[b] = content.ArticleLink{URL: "/a"}, content.ArticleLink{URL: "/b"}
	projection := projectThemeFields(visible, values, themeReferences{articles: targets.strict})
	if !slices.Equal(projection[field.Key].Value.([]content.ArticleLink), []content.ArticleLink{targets.strict[b], targets.strict[a]}) {
		t.Fatalf("lost article order or visibility: %+v", projection[field.Key])
	}
}

// A warm source page must follow target visibility and route changes without
// republishing its own revision. Ordinary pages keep their original cache key.
func TestThemeArticleLinksContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	field := FieldDefinition{ID: uuid.New(), Key: "related", Kind: "reference", ReferenceEditor: "article", ReferenceList: true, Public: true}
	def := TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "related", Label: "Article", Fields: []FieldDefinition{field}}
	if err := store.ProvisionType(ctx, def); err != nil {
		t.Fatal(err)
	}
	create := func(slug, locale string, targets ...uuid.UUID) Snapshot {
		t.Helper()
		var values []FieldValue
		for i, id := range targets {
			values = append(values, FieldValue{ID: uuid.New(), FieldID: field.ID, State: "scalar", Kind: "reference", Ordinal: int64(i), Reference: &id})
		}
		draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, ContentID: uuid.New(), OwnerID: contractActor,
			EditorID: contractActor, Locale: locale, Title: slug, Slug: slug, Body: []byte("[]"), Values: values})
		if err != nil {
			t.Fatal(err)
		}
		return draft
	}
	publish := func(draft Snapshot, host uuid.UUID, version int64, path, visibility string) {
		t.Helper()
		_, err := store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: contractActor,
			ExpectedVersion: version}, HostID: host, Revision: draft.Revision, Path: path, Visibility: visibility})
		if err != nil {
			t.Fatal(err)
		}
	}
	first, second := create("first", "en"), create("second", "en")
	private, foreign, otherLang := create("private", "en"), create("other-host", "en"), create("another-language", "uk")
	source := create("source", "en", second.ContentID, private.ContentID, otherLang.ContentID, foreign.ContentID, first.ContentID)
	publish(first, contractHost, first.Version, "/en/first", "public")
	publish(second, contractHost, second.Version, "/en/second", "public")
	publish(foreign, uuid.New(), foreign.Version, "/en/other-host", "public")
	publish(otherLang, contractHost, otherLang.Version, "/uk/article", "public")
	publish(source, contractHost, source.Version, "/en/source", "public")
	read := func(want ...content.ArticleLink) PublicRenderGate {
		t.Helper()
		gate, page, err := store.ReadPublicRender(ctx, contractSite, contractHost, "/en/source")
		if err != nil {
			t.Fatal(err)
		}
		var got []content.ArticleLink
		if value := page.Fields["related"]; value != nil {
			var ok bool
			if got, ok = value.Value.([]content.ArticleLink); !ok {
				t.Fatalf("unexpected link payload %T", value.Value)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("public links = %+v, want %+v", got, want)
		}
		return gate
	}
	a, b := content.ArticleLink{Title: "first", URL: "/en/first/"}, content.ArticleLink{Title: "second", URL: "/en/second/"}
	p := content.ArticleLink{Title: "private", URL: "/en/private/"}
	before := read(b, a)
	ordinary, err := store.PublicGate(ctx, contractSite, contractHost, "/en/first")
	if err != nil || ordinary.ArticleLinksGeneration != 0 || before.ArticleLinksGeneration == 0 {
		t.Fatalf("invalid link dependencies for ordinary/source pages: %v", err)
	}
	publish(private, contractHost, private.Version, "/en/private", "public")
	after := read(b, p, a)
	if before == after || after.Item != before.Item {
		t.Fatal("newly visible target did not invalidate the source")
	}
	if gate, err := store.PublicGate(ctx, contractSite, contractHost, "/en/first"); err != nil || gate != ordinary {
		t.Fatalf("unrelated target invalidated an ordinary page: %v", err)
	}
	publish(second, contractHost, second.Version+1, "/en/moved", "private")
	read(p, a)
	publish(second, contractHost, second.Version+2, "/en/moved", "public")
	b.URL = "/en/moved/"
	read(b, p, a)

	// Every card has a shared target, a distinct target and two targets
	// outside its host or locale. Resolve them once per batch of eight.
	want := make(map[uuid.UUID][]content.ArticleLink)
	previous, link := second.ContentID, b
	for i := range 101 {
		slug := fmt.Sprintf("card-%03d", i)
		card := create(slug, "en", first.ContentID, previous, foreign.ContentID, otherLang.ContentID)
		publish(card, contractHost, card.Version, "/en/"+slug, "public")
		want[card.ContentID] = []content.ArticleLink{a, link}
		previous, link = card.ContentID, content.ArticleLink{Title: slug, URL: "/en/" + slug + "/"}
	}
	for _, limit := range []int{1, 8, 12, 100} {
		q := ArchiveQuery{SiteID: contractSite, HostID: contractHost, Locale: "en", Limit: limit + 1, RelatedTo: previous}
		if limit == 8 {
			q.RelatedTo = uuid.New() // a ninth candidate must not trigger another batch
		}
		for _, lists := range []int{1, 8} {
			traces := diagnostics.NewStore(1, 0)
			req, capture := traces.Begin(ctx, contractSite, "GET", "/archive")
			for range lists {
				_, items, err := store.ListPublishedType(req, q, "contract", "related")
				if err != nil || len(items) != limit {
					t.Fatalf("related cards = %d, want %d: %v", len(items), limit, err)
				}
				for _, item := range items {
					field := item.Fields["related"]
					if item.ContentID == q.RelatedTo || field == nil {
						t.Fatalf("unexpected archive card %s", item.ContentID)
					}
					links, ok := field.Value.([]content.ArticleLink)
					if !ok || !slices.Equal(links, want[item.ContentID]) {
						t.Fatalf("archive card %s links = %+v", item.ContentID, links)
					}
				}
			}
			traces.Finish(capture)
			// One type, listing, retained schema and address policy, then cards and links per batch.
			expected := lists * (4 + 2*((limit+7)/8))
			if got := traces.Latest(contractSite, 1)[0].SQLCalls; got != expected {
				t.Fatalf("%d lists of %d cards: %d SQL calls, want %d", lists, limit, got, expected)
			}
		}
	}
	def.Fields[0].Public = false
	if _, err := store.UpdateTypeSchema(ctx, def, 1); err != nil {
		t.Fatal(err)
	}
	read()

	t.Run("FallbackDefaultLocale", func(t *testing.T) {
		fbSite, fbHost, fbType := uuid.New(), uuid.New(), uuid.New()
		strictField := FieldDefinition{ID: uuid.New(), Key: "strict_links", Kind: "reference", ReferenceEditor: "article", ReferenceList: true, Public: true}
		fallbackField := FieldDefinition{ID: uuid.New(), Key: "fallback_links", Kind: "reference", ReferenceEditor: "article", ReferenceList: true, Public: true, FallbackDefaultLocale: true}
		fbDef := TypeDefinition{SiteID: fbSite, TypeID: fbType, Namespace: "contract", Key: "crosslang", Label: "CrossLang", Fields: []FieldDefinition{strictField, fallbackField}}
		if err := store.ProvisionType(ctx, fbDef); err != nil {
			t.Fatal(err)
		}
		settings := defaultReadingSettings()
		settings.Locales = append(settings.Locales, HomepageLocale{Locale: "uk"})
		if _, err := store.SetReadingSettings(ctx, fbSite, fbHost, 0, settings); err != nil {
			t.Fatal(err)
		}
		// Create a default-locale (en) target article published on fbHost.
		enTarget, err := store.CreateDraft(ctx, CreateDraftInput{
			SiteID: fbSite, TypeID: fbType, ContentID: uuid.New(), OwnerID: contractActor, EditorID: contractActor,
			Locale: "en", Title: "Global Guide", Slug: "global-guide", Body: []byte("[]"),
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.Publish(ctx, PublishInput{
			PublicationChange: PublicationChange{SiteID: fbSite, ContentID: enTarget.ContentID, ActorID: contractActor, ExpectedVersion: enTarget.Version},
			HostID: fbHost, Revision: enTarget.Revision, Path: "/global-guide", Visibility: "public",
		}); err != nil {
			t.Fatal(err)
		}
		// Create a UK page referencing enTarget in both strict_links and fallback_links.
		ukSource, err := store.CreateDraft(ctx, CreateDraftInput{
			SiteID: fbSite, TypeID: fbType, ContentID: uuid.New(), OwnerID: contractActor, EditorID: contractActor,
			Locale: "uk", Title: "UK Source", Slug: "uk-source", Body: []byte("[]"),
			Values: []FieldValue{
				{ID: uuid.New(), FieldID: strictField.ID, State: "scalar", Kind: "reference", Ordinal: 0, Reference: &enTarget.ContentID},
				{ID: uuid.New(), FieldID: fallbackField.ID, State: "scalar", Kind: "reference", Ordinal: 1, Reference: &enTarget.ContentID},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.Publish(ctx, PublishInput{
			PublicationChange: PublicationChange{SiteID: fbSite, ContentID: ukSource.ContentID, ActorID: contractActor, ExpectedVersion: ukSource.Version},
			HostID: fbHost, Revision: ukSource.Revision, Path: "/uk/source", Visibility: "public",
		}); err != nil {
			t.Fatal(err)
		}
		gateBefore, page, err := store.ReadPublicRender(ctx, fbSite, fbHost, "/uk/source")
		if err != nil {
			t.Fatal(err)
		}
		if page.Fields["strict_links"] != nil {
			t.Fatalf("strict field should hide cross-locale target, got %+v", page.Fields["strict_links"])
		}
		gotFB, ok := page.Fields["fallback_links"].Value.([]content.ArticleLink)
		wantEN := []content.ArticleLink{{Title: "Global Guide", URL: "/global-guide/", Locale: "en"}}
		if !ok || !slices.Equal(gotFB, wantEN) {
			t.Fatalf("fallback_links before UK translation = %+v, want %+v", gotFB, wantEN)
		}
		// Now add and publish a UK translation in the same translation group: fallback_links should switch to the UK edition with empty Locale!
		ukTarget, err := store.CreateDraft(ctx, CreateDraftInput{
			SiteID: fbSite, TypeID: fbType, ContentID: uuid.New(), TranslationGroupID: enTarget.TranslationGroupID,
			OwnerID: contractActor, EditorID: contractActor,
			Locale: "uk", Title: "Посібник", Slug: "posibnyk", Body: []byte("[]"),
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.Publish(ctx, PublishInput{
			PublicationChange: PublicationChange{SiteID: fbSite, ContentID: ukTarget.ContentID, ActorID: contractActor, ExpectedVersion: ukTarget.Version},
			HostID: fbHost, Revision: ukTarget.Revision, Path: "/uk/posibnyk", Visibility: "public",
		}); err != nil {
			t.Fatal(err)
		}
		gateAfterUK, page, err := store.ReadPublicRender(ctx, fbSite, fbHost, "/uk/source")
		if err != nil {
			t.Fatal(err)
		}
		if gateAfterUK.ArticleLinksGeneration == gateBefore.ArticleLinksGeneration {
			t.Fatal("publishing UK translation did not invalidate ArticleLinksGeneration")
		}
		gotFB, ok = page.Fields["fallback_links"].Value.([]content.ArticleLink)
		wantUK := []content.ArticleLink{{Title: "Посібник", URL: "/uk/posibnyk/"}}
		if !ok || !slices.Equal(gotFB, wantUK) {
			t.Fatalf("fallback_links after UK translation = %+v, want %+v", gotFB, wantUK)
		}
		// Unpublish UK translation -> falls back to EN again; then unpublish EN -> ArticleLinksGeneration invalidates and link disappears!
		if err := store.Unpublish(ctx, PublicationChange{SiteID: fbSite, ContentID: ukTarget.ContentID, ActorID: contractActor, ExpectedVersion: ukTarget.Version + 1}); err != nil {
			t.Fatal(err)
		}
		gateFallbackAgain, page, err := store.ReadPublicRender(ctx, fbSite, fbHost, "/uk/source")
		if err != nil {
			t.Fatal(err)
		}
		gotFB, ok = page.Fields["fallback_links"].Value.([]content.ArticleLink)
		if !ok || !slices.Equal(gotFB, wantEN) {
			t.Fatalf("fallback_links after unpublishing UK = %+v, want %+v", gotFB, wantEN)
		}
		if err := store.Unpublish(ctx, PublicationChange{SiteID: fbSite, ContentID: enTarget.ContentID, ActorID: contractActor, ExpectedVersion: enTarget.Version + 1}); err != nil {
			t.Fatal(err)
		}
		gateNoTarget, page, err := store.ReadPublicRender(ctx, fbSite, fbHost, "/uk/source")
		if err != nil {
			t.Fatal(err)
		}
		if gateNoTarget.ArticleLinksGeneration == gateFallbackAgain.ArticleLinksGeneration {
			t.Fatal("unpublishing default-locale fallback target did not invalidate UK page ArticleLinksGeneration")
		}
		if page.Fields["fallback_links"] != nil {
			t.Fatalf("fallback_links should vanish when neither UK nor EN is public, got %+v", page.Fields["fallback_links"])
		}
	})
}
