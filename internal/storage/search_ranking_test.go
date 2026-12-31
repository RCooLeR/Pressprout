package storage

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestEscapeLikePattern(t *testing.T) {
	for _, tc := range []struct {
		in, want string
	}{
		{"apple", "apple"},
		{"100% pure_gold! guide", "100!% pure!_gold!! guide"},
		{"!%_", "!!!%!_"},
		{"київ_100%", "київ!_100!%"},
	} {
		if got := escapeLikePattern(tc.in); got != tc.want {
			t.Errorf("escapeLikePattern(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestTitleMatchRankSQL(t *testing.T) {
	expr, args := titleMatchRankSQL("a.title", "  50% Off_Now!  ")
	if strings.Count(expr, "?") != 3 || len(args) != 3 {
		t.Fatalf("placeholders=%d args=%d expr=%q", strings.Count(expr, "?"), len(args), expr)
	}
	if !strings.Contains(expr, "LOWER(a.title)=?") || strings.Count(expr, "LIKE ? ESCAPE '!'") != 2 {
		t.Fatalf("unexpected rank expression: %q", expr)
	}
	want := []string{"50% off_now!", "50!% off!_now!!%", "%50!% off!_now!!%"}
	for i, w := range want {
		if got, ok := args[i].(string); !ok || got != w {
			t.Errorf("arg[%d] = %#v, want %q", i, args[i], w)
		}
	}
}

func TestLibraryOrderSearchRanking(t *testing.T) {
	for _, orderBy := range []string{"", LibraryByDate} {
		sql, args, err := libraryOrder(orderBy, true, "Apple")
		if err != nil {
			t.Fatalf("libraryOrder(%q) error = %v", orderBy, err)
		}
		if len(args) != 3 || strings.Count(sql, "?") != 3 {
			t.Fatalf("libraryOrder(%q) args=%d placeholders=%d sql=%q", orderBy, len(args), strings.Count(sql, "?"), sql)
		}
		if !strings.HasPrefix(sql, " ORDER BY CASE WHEN LOWER(a.title)=?") {
			t.Fatalf("libraryOrder(%q) missing title rank prefix: %q", orderBy, sql)
		}
		if !strings.HasSuffix(sql, " DESC,i.content_id DESC") {
			t.Fatalf("libraryOrder(%q) lost date/id tie-breaker: %q", orderBy, sql)
		}
	}
	for _, orderBy := range []string{LibraryByTitle, LibraryByAuthor} {
		sql, args, err := libraryOrder(orderBy, false, "Apple")
		if err != nil {
			t.Fatalf("libraryOrder(%q) error = %v", orderBy, err)
		}
		if len(args) != 0 || strings.Contains(sql, "CASE WHEN LOWER(a.title)") {
			t.Fatalf("explicit order %q should not inject search rank: %q (args=%v)", orderBy, sql, args)
		}
	}
	sql, args, err := libraryOrder(LibraryByDate, true, "")
	if err != nil || len(args) != 0 || strings.Contains(sql, "LIKE") {
		t.Fatalf("empty search should not inject rank: sql=%q args=%v err=%v", sql, args, err)
	}
}

func TestEditorialSearchSQLPlaceholdersAndOrder(t *testing.T) {
	store := &Store{engine: PostgreSQL}
	scope := EditorialScope{
		SiteID:    uuid.New(),
		TypeID:    uuid.New(),
		TypeKey:   "article",
		TypeKeys:  []string{"article", "page"},
		ContentID: uuid.New(),
		Reach:     LocaleReach("en"),
	}
	words := []string{"apple", "pie"}

	firstSQL, firstArgs := store.editorialSearchSQL(scope, uuid.Nil, 15, words, "Apple Pie")
	if got, want := strings.Count(firstSQL, "?"), len(firstArgs); got != want {
		t.Fatalf("first page placeholders=%d != args=%d\nsql=%s", got, want, firstSQL)
	}
	if !strings.Contains(firstSQL, "AS title_rank") || !strings.HasSuffix(firstSQL, "ORDER BY found.title_rank,found.content_id") {
		t.Fatalf("first page missing title relevance ordering:\n%s", firstSQL)
	}

	after := uuid.New()
	nextSQL, nextArgs := store.editorialSearchSQL(scope, after, 15, words, "Apple Pie")
	if got, want := strings.Count(nextSQL, "?"), len(nextArgs); got != want {
		t.Fatalf("cursor page placeholders=%d != args=%d\nsql=%s", got, want, nextSQL)
	}
	if !strings.Contains(nextSQL, "seed.content_id>?") || !strings.HasSuffix(nextSQL, "ORDER BY found.content_id") {
		t.Fatalf("cursor page lost monotonic keyset ordering:\n%s", nextSQL)
	}
}

func TestSearchTitleRelevanceRankingContract(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	clock := time.Date(2026, time.November, 1, 0, 0, 0, 0, time.UTC)
	store.now = func() time.Time { clock = clock.Add(time.Hour); return clock }

	if err := store.ProvisionType(ctx, TypeDefinition{
		SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "post", Label: "Post",
	}); err != nil {
		t.Fatalf("[%s] provision: %v", engine, err)
	}
	// Assign content IDs and timestamps opposite to relevance order so neither
	// UUID order nor newest-first date order can accidentally pass the test.
	makeID := func(last byte) uuid.UUID {
		id := contractContent
		id[15] = last
		return id
	}
	bodyWithApple := []byte(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"019ab080-0000-7000-8000-00000000aa01","type":"core.paragraph","version":1,"attrs":{"text":"Fresh apple cider"}}]}`)
	emptyBody := []byte(`{"format":"pressprout.blocks","version":1,"blocks":[]}`)

	// Created earliest -> latest: exact (highest ID) created first, body-only (lowest ID) created last.
	fixtures := []struct {
		id    uuid.UUID
		title string
		body  []byte
	}{
		{makeID(40), "Apple", emptyBody},
		{makeID(30), "Apple Orchard", emptyBody},
		{makeID(20), "Green Apple Pie", emptyBody},
		{makeID(10), "Autumn Harvest", bodyWithApple},
	}
	for _, f := range fixtures {
		if _, err := store.CreateDraft(ctx, CreateDraftInput{
			SiteID: contractSite, ContentID: f.id, TypeID: contractType,
			OwnerID: contractActor, EditorID: contractActor, Locale: "en",
			Title: f.title, Slug: "slug-" + f.id.String(), Body: f.body,
		}); err != nil {
			t.Fatalf("[%s] create %q: %v", engine, f.title, err)
		}
	}

	wantRanked := []string{"Apple", "Apple Orchard", "Green Apple Pie", "Autumn Harvest"}
	scope := EditorialScope{SiteID: contractSite, Reach: EverythingReach()}

	// Library search: exact > prefix > substring > body match in default/date order.
	for _, desc := range []bool{true, false} {
		for _, orderBy := range []string{"", LibraryByDate} {
			page, err := store.ContentLibrary(ctx, ContentLibraryQuery{
				Scope: scope, Search: "  APPLE ", OrderBy: orderBy, Descending: desc, Limit: 20,
			})
			if err != nil {
				t.Fatalf("[%s] ContentLibrary(orderBy=%q, desc=%v): %v", engine, orderBy, desc, err)
			}
			got := make([]string, 0, len(page.Items))
			for _, item := range page.Items {
				got = append(got, item.Title)
			}
			if !slices.Equal(got, wantRanked) {
				t.Fatalf("[%s] ContentLibrary(orderBy=%q, desc=%v) = %q, want %q", engine, orderBy, desc, got, wantRanked)
			}
		}
	}

	// Explicit LibraryByTitle preserves alphabetical order instead of relevance order.
	byTitle, err := store.ContentLibrary(ctx, ContentLibraryQuery{
		Scope: scope, Search: "Apple", OrderBy: LibraryByTitle, Limit: 20,
	})
	if err != nil {
		t.Fatalf("[%s] ContentLibrary(byTitle): %v", engine, err)
	}
	gotByTitle := make([]string, 0, len(byTitle.Items))
	for _, item := range byTitle.Items {
		gotByTitle = append(gotByTitle, item.Title)
	}
	wantByTitle := []string{"Apple", "Apple Orchard", "Autumn Harvest", "Green Apple Pie"}
	if !slices.Equal(gotByTitle, wantByTitle) {
		t.Fatalf("[%s] ContentLibrary(byTitle) = %q, want %q", engine, gotByTitle, wantByTitle)
	}

	// Quick Jump (SearchEditorial with after == uuid.Nil): exact > prefix > substring > body match.
	quickJump, err := store.SearchEditorial(ctx, scope, uuid.Nil, 20, "  APPLE ")
	if err != nil {
		t.Fatalf("[%s] SearchEditorial first page: %v", engine, err)
	}
	gotQuickJump := make([]string, 0, len(quickJump))
	for _, item := range quickJump {
		gotQuickJump = append(gotQuickJump, item.Title)
	}
	if !slices.Equal(gotQuickJump, wantRanked) {
		t.Fatalf("[%s] SearchEditorial first page = %q, want %q", engine, gotQuickJump, wantRanked)
	}

	// Keyset cursor pagination (after != uuid.Nil) stays strictly monotonic by ContentID.
	paged, err := store.SearchEditorial(ctx, scope, makeID(10), 20, "apple")
	if err != nil {
		t.Fatalf("[%s] SearchEditorial cursor page: %v", engine, err)
	}
	wantCursorIDs := []uuid.UUID{makeID(20), makeID(30), makeID(40)}
	gotCursorIDs := make([]uuid.UUID, 0, len(paged))
	for _, item := range paged {
		gotCursorIDs = append(gotCursorIDs, item.ContentID)
	}
	if !slices.Equal(gotCursorIDs, wantCursorIDs) {
		t.Fatalf("[%s] SearchEditorial cursor page IDs = %v, want %v", engine, gotCursorIDs, wantCursorIDs)
	}
}
