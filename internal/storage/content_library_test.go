package storage

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestLibraryFilterCursor(t *testing.T) {
	cursor := libraryFilterCursor{Author: &LibraryAuthor{UserID: uuid.New(), Username: "Їжак"}, Category: uuid.New(), Month: "2026-09"}
	after, err := cursor.encode()
	if err != nil || after == "" {
		t.Fatal("missing cursor", err)
	}
	got, err := parseLibraryFilterCursor(after)
	if err != nil || got.Author == nil || *got.Author != *cursor.Author || got.Category != cursor.Category || got.Month != cursor.Month {
		t.Fatal("cursor round trip", got, err)
	}
	for _, bad := range []libraryFilterCursor{{Author: &LibraryAuthor{}}, {Month: "2026-13"}} {
		encoded, err := bad.encode()
		if err != nil {
			t.Fatal(err)
		}
		if _, err = parseLibraryFilterCursor(encoded); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted invalid cursor: %+v", bad)
		}
	}
	for _, bad := range []string{"!", "e30", strings.Repeat("a", 2049)} {
		if _, err = parseLibraryFilterCursor(bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted invalid cursor with length %d", len(bad))
		}
	}
}

func TestContentLibraryContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	base := time.Date(2026, time.November, 1, 0, 0, 0, 0, time.UTC)
	clock := base
	// Each write records a later instant in November, so list dates follow fixture order.
	store.now = func() time.Time { clock = clock.Add(time.Hour); return clock }
	admin, err := store.CreateSiteUser(ctx, contractSite, "library-marta", "library-fixture", UserGrant{Role: "admin"}, true)
	if err != nil {
		t.Fatal(err)
	}
	editor, err := store.CreateSiteUser(ctx, contractSite, "library-andrii", "library-fixture", UserGrant{Role: "editor"}, false)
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
	category := func(id uuid.UUID, locale, label, slug string) uuid.UUID {
		t.Helper()
		term, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: contractSite, TermID: id, Kind: "category",
			Locale: locale, Label: label, Slug: slug})
		if err != nil {
			t.Fatal(err)
		}
		return term.ID
	}
	growing := category(uuid.Nil, "en", "Growing", "growing")
	category(growing, "uk", "Вирощування", "vyroshchuvannia")
	soil := category(uuid.Nil, "en", "Soil", "soil")
	draft := func(typeID uuid.UUID, owner uuid.UUID, locale, title string, terms ...uuid.UUID) Snapshot {
		t.Helper()
		snap, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: typeID, OwnerID: owner, EditorID: owner,
			Locale: locale, Title: title, Slug: "slug-" + uuid.NewString(), Body: []byte(`[]`), TermIDs: terms})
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
	publish := func(snap Snapshot, locale string, visibility string) {
		t.Helper()
		if _, err := store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: snap.ContentID,
			ActorID: admin, ExpectedVersion: version(snap.ContentID)}, HostID: contractHost, Revision: snap.Revision,
			Path: "/" + locale + "/" + snap.ContentID.String(), Visibility: visibility}); err != nil {
			t.Fatal(err)
		}
	}
	seed := draft(contractType, admin, "en", "How to read a seed packet", growing)
	publish(seed, "en", "public")
	seedUK, err := store.CreateTranslationDraft(ctx, TranslationDraftInput{SiteID: contractSite, SourceContentID: seed.ContentID,
		OwnerID: editor, EditorID: editor, SourceRevision: seed.Revision, ExpectedSourceVersion: version(seed.ContentID), Locale: "uk",
		Title: "Як читати пакет насіння", Slug: "paket", Body: []byte(`[]`), TermIDs: []uuid.UUID{growing}})
	if err != nil {
		t.Fatal(err)
	}
	draft(contractType, editor, "en", "winter cover crops", soil)
	tomato := draft(contractType, admin, "en", "Saving tomato seeds")
	due := time.Date(2026, time.December, 2, 8, 0, 0, 0, time.UTC)
	if _, err = store.SchedulePublication(ctx, ScheduleInput{PublishInput: PublishInput{PublicationChange: PublicationChange{
		SiteID: contractSite, ContentID: tomato.ContentID, ActorID: admin, ExpectedVersion: 1}, HostID: contractHost,
		Revision: tomato.Revision, Path: "/en/tomato", Visibility: "public"}, DueAt: due, Timezone: "Europe/Kyiv"}); err != nil {
		t.Fatal(err)
	}
	about := draft(pageType, admin, "en", "About the garden")
	publish(about, "en", "private")
	notice := draft(contractType, editor, "uk", "Old notice")
	if _, err = store.Trash(ctx, PublicationChange{SiteID: contractSite, ContentID: notice.ContentID, ActorID: admin, ExpectedVersion: 1}); err != nil {
		t.Fatal(err)
	}

	everything := EditorialScope{SiteID: contractSite, Reach: EverythingReach()}
	list := func(q ContentLibraryQuery) ContentLibraryPage {
		t.Helper()
		if q.Scope.SiteID == uuid.Nil {
			q.Scope = everything
		}
		if q.Limit == 0 {
			q.Limit = 20
		}
		page, err := store.ContentLibrary(ctx, q)
		if err != nil {
			t.Fatalf("%+v: %v", q, err)
		}
		return page
	}
	titles := func(page ContentLibraryPage) []string {
		names := []string{}
		for _, item := range page.Items {
			names = append(names, item.Title)
		}
		return names
	}
	// Newest list date first: the schedule's due date, then publications and saves.
	page := list(ContentLibraryQuery{Descending: true})
	if want := []string{"Saving tomato seeds", "About the garden", "winter cover crops", "Як читати пакет насіння", "How to read a seed packet"}; page.Total != 5 || !slices.Equal(titles(page), want) {
		t.Fatalf("default order: total %d, %q", page.Total, titles(page))
	}
	byTitle := list(ContentLibraryQuery{OrderBy: LibraryByTitle})
	if want := []string{"About the garden", "How to read a seed packet", "Saving tomato seeds", "winter cover crops", "Як читати пакет насіння"}; !slices.Equal(titles(byTitle), want) {
		t.Fatalf("case-insensitive title order: %q", titles(byTitle))
	}
	byAuthor := list(ContentLibraryQuery{OrderBy: LibraryByAuthor})
	if byAuthor.Items[0].Author != "library-andrii" || byAuthor.Items[len(byAuthor.Items)-1].Author != "library-marta" {
		t.Fatalf("author order: %+v", byAuthor.Items)
	}
	second := list(ContentLibraryQuery{Descending: true, Offset: 2, Limit: 2})
	if second.Total != 5 || !slices.Equal(titles(second), []string{"winter cover crops", "Як читати пакет насіння"}) {
		t.Fatalf("second page: %d %q", second.Total, titles(second))
	}
	if beyond := list(ContentLibraryQuery{Offset: 40}); beyond.Total != 5 || len(beyond.Items) != 0 {
		t.Fatalf("page past the end: %+v", beyond)
	}

	// Rows carry author, dates, categories in their own locale and sibling states.
	rows := map[string]ContentLibraryItem{}
	for _, item := range page.Items {
		rows[item.Title] = item
	}
	en := rows["How to read a seed packet"]
	if en.Author != "library-marta" || en.OwnerID != admin || en.PublishedAt == nil || en.ScheduledAt != nil || en.Slug == "" ||
		len(en.Categories) != 1 || en.Categories[0].Label != "Growing" || len(en.Translations) != 1 ||
		en.Translations[0].Locale != "uk" || en.Translations[0].State != "draft" || en.Translations[0].ContentID != seedUK.ContentID {
		t.Fatalf("published row: %+v", en)
	}
	if uk := rows["Як читати пакет насіння"]; uk.Categories[0].Label != "Вирощування" || len(uk.Translations) != 1 || uk.Translations[0].State != "published" {
		t.Fatalf("translated row: %+v", uk)
	}
	if scheduled := rows["Saving tomato seeds"]; scheduled.ScheduledAt == nil || !scheduled.ScheduledAt.Equal(due) || scheduled.ScheduleAction != "publish" || scheduled.PublishedAt != nil {
		t.Fatalf("scheduled row: %+v", scheduled)
	}
	if private := rows["About the garden"]; private.Visibility == nil || *private.Visibility != "private" || private.TypeKey != "page" || len(private.Categories) != 0 {
		t.Fatalf("private row: %+v", private)
	}

	// Status views, filters and search.
	for _, check := range []struct {
		query ContentLibraryQuery
		want  []string
	}{
		{ContentLibraryQuery{Status: LibraryMine, ActorID: editor, OrderBy: LibraryByTitle}, []string{"winter cover crops", "Як читати пакет насіння"}},
		{ContentLibraryQuery{Status: LibraryPublished}, []string{"How to read a seed packet"}},
		{ContentLibraryQuery{Status: LibraryPrivate}, []string{"About the garden"}},
		{ContentLibraryQuery{Status: LibraryScheduled}, []string{"Saving tomato seeds"}},
		{ContentLibraryQuery{Status: LibraryDrafts, OrderBy: LibraryByTitle}, []string{"winter cover crops", "Як читати пакет насіння"}},
		{ContentLibraryQuery{Status: LibraryTrash}, []string{"Old notice"}},
		{ContentLibraryQuery{Scope: EditorialScope{SiteID: contractSite, Reach: EverythingReach(), TypeKey: "page"}}, []string{"About the garden"}},
		{ContentLibraryQuery{Scope: EditorialScope{SiteID: contractSite, Reach: LocaleReach("uk")}}, []string{"Як читати пакет насіння"}},
		{ContentLibraryQuery{OwnerID: editor, OrderBy: LibraryByTitle}, []string{"winter cover crops", "Як читати пакет насіння"}},
		{ContentLibraryQuery{TermID: growing, OrderBy: LibraryByTitle}, []string{"How to read a seed packet", "Як читати пакет насіння"}},
		{ContentLibraryQuery{Month: "2026-12"}, []string{"Saving tomato seeds"}},
		{ContentLibraryQuery{Month: "2026-11", Status: LibraryDrafts, OrderBy: LibraryByTitle}, []string{"winter cover crops", "Як читати пакет насіння"}},
		{ContentLibraryQuery{Search: "tomato"}, []string{"Saving tomato seeds"}},
		{ContentLibraryQuery{Search: "seed packet", Status: LibraryPublished}, []string{"How to read a seed packet"}},
	} {
		if got := list(check.query); !slices.Equal(titles(got), check.want) || got.Total != int64(len(check.want)) {
			t.Errorf("%+v: total %d, %q, want %q", check.query, got.Total, titles(got), check.want)
		}
	}

	// A locale grant hides other locales from rows and translations; an
	// article grant sees only its article.
	ukOnly := list(ContentLibraryQuery{Scope: EditorialScope{SiteID: contractSite, Reach: LocaleReach("uk")}})
	if len(ukOnly.Items) != 1 || len(ukOnly.Items[0].Translations) != 0 {
		t.Fatalf("locale grant: %+v", ukOnly.Items)
	}
	one := list(ContentLibraryQuery{Scope: EditorialScope{SiteID: contractSite, Reach: EverythingReach(), ContentID: seed.ContentID}})
	if one.Total != 1 || len(one.Items[0].Translations) != 0 {
		t.Fatalf("article grant: %+v", one)
	}

	for _, invalid := range []ContentLibraryQuery{
		{Scope: everything, Limit: 0},
		{Scope: everything, Limit: MaxLibraryPageSize + 1},
		{Scope: everything, Limit: 10, Status: "future"},
		{Scope: everything, Limit: 10, Status: LibraryMine},
		{Scope: everything, Limit: 10, OrderBy: "views"},
		{Scope: everything, Limit: 10, Month: "2026-13"},
		{Scope: everything, Limit: 10, Status: LibraryTrash, Search: "notice"},
	} {
		if _, err := store.ContentLibrary(ctx, invalid); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v accepted: %v", invalid, err)
		}
	}

	filters, err := store.ContentLibraryFilters(ctx, everything, editor, true)
	if err != nil {
		t.Fatal(err)
	}
	c := filters.Counts
	if c.All != 5 || c.Mine != 2 || c.Published != 1 || c.Drafts != 2 || c.Scheduled != 1 || c.Private != 1 || c.Trash == nil || *c.Trash != 1 {
		t.Fatalf("counts: %+v", c)
	}
	if len(filters.Authors) != 2 || filters.Authors[0].Username != "library-andrii" || filters.Authors[1].UserID != admin {
		t.Fatalf("authors: %+v", filters.Authors)
	}
	if !slices.Equal(filters.Months, []string{"2026-12", "2026-11"}) || !slices.Equal(filters.Locales, []string{"en", "uk"}) {
		t.Fatalf("months %q, locales %q", filters.Months, filters.Locales)
	}
	labels := map[uuid.UUID]map[string]string{}
	for _, category := range filters.Categories {
		labels[category.TermID] = category.Labels
	}
	if len(labels) != 2 || labels[growing]["uk"] != "Вирощування" || labels[growing]["en"] != "Growing" || labels[soil]["en"] != "Soil" {
		t.Fatalf("categories: %+v", filters.Categories)
	}
	after, err := (libraryFilterCursor{Author: &filters.Authors[0], Category: filters.Categories[0].TermID, Month: filters.Months[0]}).encode()
	if err != nil {
		t.Fatal(err)
	}
	next, err := store.ContentLibraryFilterPage(ctx, everything, editor, true, after)
	if err != nil || next.Next != "" || next.Counts.All != c.All || !slices.Equal(next.Authors, filters.Authors[1:]) ||
		!slices.Equal(next.Months, filters.Months[1:]) || len(next.Categories) != 1 || next.Categories[0].TermID != filters.Categories[1].TermID {
		t.Fatalf("continued filters: %+v, %v", next, err)
	}
	pages, err := store.ContentLibraryFilters(ctx, EditorialScope{SiteID: contractSite, Reach: EverythingReach(), TypeKey: "page"}, editor, false)
	if err != nil {
		t.Fatal(err)
	}
	if pages.Counts.All != 1 || pages.Counts.Private != 1 || pages.Counts.Mine != 0 || pages.Counts.Trash != nil || len(pages.Categories) != 0 {
		t.Fatalf("page type filters: %+v", pages)
	}
}
