package storage

import (
	"errors"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestContentOverviewContract(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	clock := time.Date(2026, time.November, 1, 0, 0, 0, 0, time.UTC)
	// Every write records a later instant, so draft save times follow fixture order.
	store.now = func() time.Time { clock = clock.Add(time.Hour); return clock }
	admin, err := store.CreateSiteUser(ctx, contractSite, "overview-marta", "overview-fixture", UserGrant{Role: "admin"}, true)
	if err != nil {
		t.Fatal(err)
	}
	editor, err := store.CreateSiteUser(ctx, contractSite, "overview-andrii", "overview-fixture", UserGrant{Role: "editor"}, false)
	if err != nil {
		t.Fatal(err)
	}
	pageType := uuid.New()
	for _, def := range []TypeDefinition{
		{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "post", Label: "Post"},
		{SiteID: contractSite, TypeID: pageType, Namespace: "contract", Key: "page", Label: "Page"},
	} {
		if err = store.ProvisionType(ctx, def); err != nil {
			t.Fatal(err)
		}
	}
	everything := EditorialScope{SiteID: contractSite, Reach: EverythingReach()}
	if counts, err := store.ContentCounts(ctx, everything, admin, true); err != nil || len(counts.Types) != 0 ||
		len(counts.Locales) != 0 || counts.MissingTranslations != nil {
		t.Fatalf("empty site: %+v, %v", counts, err)
	}
	draft := func(typeID, owner uuid.UUID, locale, title string) Snapshot {
		t.Helper()
		snap, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: typeID, OwnerID: owner, EditorID: owner,
			Locale: locale, Title: title, Slug: "slug-" + uuid.NewString(), Body: []byte(`[]`)})
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	version := func(id uuid.UUID) int64 {
		t.Helper()
		status, err := store.ContentStatus(ctx, contractSite, id)
		if err != nil {
			t.Fatal(err)
		}
		return status.Version
	}
	publish := func(snap Snapshot, visibility string) {
		t.Helper()
		if _, err := store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: snap.ContentID,
			ActorID: admin, ExpectedVersion: version(snap.ContentID)}, HostID: contractHost, Revision: snap.Revision,
			Path: "/en/" + snap.ContentID.String(), Visibility: visibility}); err != nil {
			t.Fatal(err)
		}
	}
	seed := draft(contractType, admin, "en", "How to read a seed packet")
	publish(seed, "public")
	if _, err = store.CreateTranslationDraft(ctx, TranslationDraftInput{SiteID: contractSite, SourceContentID: seed.ContentID,
		OwnerID: editor, EditorID: editor, SourceRevision: seed.Revision, ExpectedSourceVersion: version(seed.ContentID), Locale: "uk",
		Title: "Як читати пакет насіння", Slug: "paket", Body: []byte(`[]`)}); err != nil {
		t.Fatal(err)
	}
	draft(contractType, editor, "en", "Winter cover crops")
	tomato := draft(contractType, admin, "en", "Saving tomato seeds")
	due := time.Date(2026, time.December, 2, 8, 0, 0, 0, time.UTC)
	if _, err = store.SchedulePublication(ctx, ScheduleInput{PublishInput: PublishInput{PublicationChange: PublicationChange{
		SiteID: contractSite, ContentID: tomato.ContentID, ActorID: admin, ExpectedVersion: 1}, HostID: contractHost,
		Revision: tomato.Revision, Path: "/en/tomato", Visibility: "public"}, DueAt: due, Timezone: "Europe/Kyiv"}); err != nil {
		t.Fatal(err)
	}
	about := draft(pageType, admin, "en", "About the garden")
	publish(about, "private")
	notice := draft(contractType, editor, "uk", "Old notice")
	if _, err = store.Trash(ctx, PublicationChange{SiteID: contractSite, ContentID: notice.ContentID, ActorID: admin, ExpectedVersion: 1}); err != nil {
		t.Fatal(err)
	}
	// The editor's change to the live article is the latest save.
	if _, err = store.SaveDraft(ctx, SaveDraftInput{ContentID: seed.ContentID, TypeID: contractType, EditorID: editor,
		ExpectedVersion: version(seed.ContentID), Title: "How to read a seed packet, revised", Body: []byte(`[]`)}); err != nil {
		t.Fatal(err)
	}

	zero := int64(0)
	one := int64(1)
	counts, err := store.ContentCounts(ctx, everything, admin, true)
	if err != nil {
		t.Fatal(err)
	}
	wantTypes := []ContentTypeCount{
		{TypeID: pageType, Key: "page", Counts: ContentLibraryCounts{All: 1, Mine: 1, Private: 1, Trash: &zero}},
		{TypeID: contractType, Key: "post", Counts: ContentLibraryCounts{All: 4, Mine: 2, Published: 1, Drafts: 2, Scheduled: 1, Trash: &one}},
	}
	if !slices.EqualFunc(counts.Types, wantTypes, equalTypeCount) {
		t.Fatalf("site-wide type counts: %+v", counts.Types)
	}
	if !slices.Equal(counts.Locales, []string{"en", "uk"}) {
		t.Fatalf("locales: %q", counts.Locales)
	}
	// Four translation groups are active; only the seed packet has a Ukrainian edition.
	if want := []TranslationGap{{Locale: "en", Missing: 0}, {Locale: "uk", Missing: 3}}; !slices.Equal(counts.MissingTranslations, want) {
		t.Fatalf("missing translations: %+v", counts.MissingTranslations)
	}
	editorCounts, err := store.ContentCounts(ctx, everything, editor, false)
	if err != nil || len(editorCounts.Types) != 2 || editorCounts.Types[1].Counts.Mine != 2 || editorCounts.Types[1].Counts.Trash != nil ||
		editorCounts.Types[0].Counts.Trash != nil {
		t.Fatalf("editor counts without trash: %+v, %v", editorCounts.Types, err)
	}

	// A language grant counts its own locale and never reports translations.
	ukrainian := EditorialScope{SiteID: contractSite, Reach: LocaleReach("uk")}
	scoped, err := store.ContentCounts(ctx, ukrainian, editor, true)
	if err != nil {
		t.Fatal(err)
	}
	if want := []ContentTypeCount{{TypeID: contractType, Key: "post", Counts: ContentLibraryCounts{All: 1, Mine: 1, Drafts: 1, Trash: &one}}}; !slices.EqualFunc(scoped.Types, want, equalTypeCount) ||
		!slices.Equal(scoped.Locales, []string{"uk"}) || scoped.MissingTranslations != nil {
		t.Fatalf("Ukrainian grant: %+v", scoped)
	}
	// A single-article grant sees that article only.
	single, err := store.ContentCounts(ctx, EditorialScope{SiteID: contractSite, Reach: EverythingReach(), ContentID: about.ContentID}, admin, true)
	if err != nil || len(single.Types) != 1 || single.Types[0].Key != "page" || single.Types[0].Counts.All != 1 || single.MissingTranslations != nil {
		t.Fatalf("article grant: %+v, %v", single, err)
	}
	if _, err = store.ContentCounts(ctx, EditorialScope{SiteID: contractSite, Reach: EverythingReach(), TypeKey: "post"}, admin, false); !errors.Is(err, ErrInvalid) {
		t.Fatalf("type-scoped counts: %v", err)
	}

	recent, err := store.RecentEdits(ctx, everything, 3)
	if err != nil {
		t.Fatal(err)
	}
	type row struct{ title, editor, state string }
	got := []row{}
	for _, item := range recent {
		state := "draft"
		switch {
		case item.Visibility != nil:
			state = *item.Visibility
			if item.PublishedRevision != nil && item.DraftRevision > *item.PublishedRevision {
				state += "+changes"
			}
		case item.ScheduledAt != nil:
			state = "scheduled " + item.ScheduledAt.Format(time.RFC3339)
		}
		got = append(got, row{item.Title, item.Editor, state})
	}
	want := []row{
		{"How to read a seed packet, revised", "overview-andrii", "public+changes"},
		{"About the garden", "overview-marta", "private"},
		{"Saving tomato seeds", "overview-marta", "scheduled 2026-12-02T08:00:00Z"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("recent edits: %+v", got)
	}
	for i := 1; i < len(recent); i++ {
		if recent[i].ModifiedAt.After(recent[i-1].ModifiedAt) || recent[i].ModifiedAt.Location() != time.UTC {
			t.Fatalf("recent edits are not newest first in UTC: %+v", recent)
		}
	}
	scopedRecent, err := store.RecentEdits(ctx, ukrainian, MaxRecentEdits)
	if err != nil || len(scopedRecent) != 1 || scopedRecent[0].Title != "Як читати пакет насіння" || scopedRecent[0].TypeKey != "post" {
		t.Fatalf("Ukrainian recent edits: %+v, %v", scopedRecent, err)
	}
	for _, limit := range []int{0, MaxRecentEdits + 1} {
		if _, err = store.RecentEdits(ctx, everything, limit); !errors.Is(err, ErrInvalid) {
			t.Fatalf("limit %d: %v", limit, err)
		}
	}

	health, err := store.DatabaseHealth(ctx, contractSite)
	if err != nil {
		t.Fatal(err)
	}
	if health.Database.Engine != engine || !regexp.MustCompile(`^[0-9]+(\.[0-9]+)+$`).MatchString(health.Database.ServerVersion) ||
		health.Schema.Version != int64(RequiredSchemaVersion()) || health.Schema.Required != int64(RequiredSchemaVersion()) || health.Schema.Dirty {
		t.Fatalf("database health: %+v", health)
	}
}

func equalTypeCount(a, b ContentTypeCount) bool {
	trash := func(value *int64) int64 {
		if value == nil {
			return -1
		}
		return *value
	}
	ac, bc := a.Counts, b.Counts
	return a.TypeID == b.TypeID && a.Key == b.Key && ac.All == bc.All && ac.Mine == bc.Mine && ac.Published == bc.Published &&
		ac.Drafts == bc.Drafts && ac.Scheduled == bc.Scheduled && ac.Private == bc.Private && trash(ac.Trash) == trash(bc.Trash)
}
