package storage

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestSearchEditionsThirtyTranslations(t *testing.T) {
	site, kind, group := uuid.New(), uuid.New(), uuid.New()
	var editions []SearchEdition
	for n := range 30 {
		editions = append(editions, SearchEdition{PublishedItem: PublishedItem{SiteID: site, TypeID: kind, ContentID: uuid.New(), Locale: fmt.Sprint(n), Title: "Same title"}, TranslationGroupID: group})
	}
	editions[29].Locale = "en"
	second := SearchEdition{PublishedItem: PublishedItem{SiteID: site, TypeID: kind, ContentID: uuid.New(), Locale: "uk", Title: "Same title"}, TranslationGroupID: uuid.New()}
	editions = append(editions, second)
	got := SelectSearchEditions(editions, "en", 2)
	if len(got) != 2 || got[0].ContentID != editions[29].ContentID || got[1].ContentID != second.ContentID {
		t.Fatal("translation count crowded out another group or lost reader preference")
	}
	if SearchLanguageCandidateLimit(1, 30) < len(editions) || SearchLanguageCandidateLimit(50, 32) != MaxSearchLanguageCandidates {
		t.Fatal("candidate budget does not accommodate all configured editions")
	}
}

func TestSearchLanguagesContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, kind, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "search", Key: "article", Label: "Article"}))
	locales := strings.Fields("en uk ar bg cs da de el es fa fi fr he hr hu id it ja ko nb nl pl pt ro sk sv th tr vi zh")
	settings := defaultReadingSettings()
	settings.Locales = nil
	for _, locale := range locales {
		settings.Locales = append(settings.Locales, HomepageLocale{Locale: locale})
	}
	saved, err := store.SetReadingSettings(ctx, site, host, 0, settings)
	must(err)
	makeItem := func(locale, title, path, visibility string, group uuid.UUID, publicationHost uuid.UUID) Snapshot {
		t.Helper()
		draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: locale, Title: title, Slug: uuid.NewString(), Body: []byte(`[]`), TranslationGroupID: group})
		must(err)
		if visibility != "draft" {
			_, err = store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}, HostID: publicationHost, Revision: draft.Revision, Path: path, Visibility: visibility})
			must(err)
		}
		return draft
	}
	// Put another topic before all thirty translations so the initial SQL limit
	// would hide it if it were only the requested result count.
	other := makeItem("en", "shade independent", "/independent", "public", uuid.Nil, host)
	group := uuid.Nil
	var reader Snapshot
	for _, locale := range locales {
		path := "/" + locale + "/guide"
		if locale == "en" {
			path = "/guide"
		}
		item := makeItem(locale, "shade guide", path, "public", group, host)
		group = item.TranslationGroupID
		if locale == "en" {
			reader = item
		}
	}
	private := makeItem("uk", "shade private", "/uk/private", "private", uuid.Nil, host)
	draft := makeItem("uk", "shade draft", "/uk/draft", "draft", uuid.Nil, host)
	remote := makeItem("en", "shade remote", "/remote", "public", uuid.Nil, uuid.New())
	q := ArchiveQuery{SiteID: site, HostID: host, Locale: "en", Limit: 2}
	found, err := store.SearchPublishedLanguages(ctx, q, "shade")
	must(err)
	if len(found) != 2 || found[0].ContentID != reader.ContentID || found[1].ContentID != other.ContentID {
		t.Fatalf("group selection: %+v", found)
	}
	ordinary, err := store.SearchPublished(ctx, q, "shade")
	must(err)
	for _, item := range ordinary {
		if item.Locale != "en" {
			t.Fatal("default search widened its language")
		}
	}
	ids := []uuid.UUID{reader.ContentID, private.ContentID, draft.ContentID, remote.ContentID}
	current, err := store.CurrentSearchEditions(ctx, q, ids)
	must(err)
	if len(current) != 1 || current[0].ContentID != reader.ContentID || current[0].TranslationGroupID != group {
		t.Fatal("candidate hydration escaped public primary scope")
	}
	saved.Locales = []HomepageLocale{{Locale: "en"}}
	_, err = store.SetReadingSettings(ctx, site, host, saved.Version, saved)
	must(err)
	q.Locale = "uk"
	if _, err = store.SearchPublishedLanguages(ctx, q, "shade"); !errors.Is(err, ErrNotFound) {
		t.Fatal("removed reader language remained searchable")
	}
	q.Locale = "en"
	allowed, err := store.SearchLanguageLocales(ctx, q)
	must(err)
	if !slices.Equal(allowed, []string{"en"}) {
		t.Fatal("language scope did not follow current reading settings")
	}
	q.After = &ArchiveCursor{}
	if _, err = store.SearchPublishedLanguages(ctx, q, "shade"); !errors.Is(err, ErrInvalid) {
		t.Fatal("cross-language pagination accepted an edition cursor")
	}
}
