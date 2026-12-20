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
	targets := make(articleTargets)
	targets.collect(visible, values[:1])
	targets.collect(visible, values)
	if _, found := targets[hidden]; found || len(targets) != 3 {
		t.Fatalf("wrong target set: %+v", targets)
	}
	targets[a], targets[b] = content.ArticleLink{URL: "/a"}, content.ArticleLink{URL: "/b"}
	projection := projectThemeFields(visible, values, themeReferences{articles: targets})
	if !slices.Equal(projection[field.Key].Value.([]content.ArticleLink), []content.ArticleLink{targets[b], targets[a]}) {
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
	a, b := content.ArticleLink{Title: "first", URL: "/en/first"}, content.ArticleLink{Title: "second", URL: "/en/second"}
	p := content.ArticleLink{Title: "private", URL: "/en/private"}
	before := read(b, a)
	ordinary, err := store.PublicGate(ctx, contractSite, contractHost, "/en/first")
	if err != nil || ordinary.ArticleLinksGeneration != 0 || before.ArticleLinksGeneration == 0 {
		t.Fatalf("invalid link dependencies for ordinary/source pages: %v", err)
	}
	publish(private, contractHost, private.Version, p.URL, "public")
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
	b.URL = "/en/moved"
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
		previous, link = card.ContentID, content.ArticleLink{Title: slug, URL: "/en/" + slug}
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
			// One type, listing and retained schema, then cards and links per batch.
			expected := lists * (3 + 2*((limit+7)/8))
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
}
