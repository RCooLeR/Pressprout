package storage

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestStorageSearchProjectionContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	site, actor, host := uuid.New(), uuid.New(), uuid.New()
	t.Run("long one word edit", func(t *testing.T) {
		testLongSearchProjection(t, ctx, s, site, actor, host)
	})
	t.Run("caption and Japanese keywords", func(t *testing.T) {
		testCaptionSearch(t, ctx, s, site, actor, host)
	})
	t.Run("native list", func(t *testing.T) {
		testNativeListSearchProjection(t, ctx, s, site, actor, host)
	})
}

func testCaptionSearch(t *testing.T, ctx context.Context, s *Store, site, actor, host uuid.UUID) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	kind := uuid.New()
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "search", Key: "gallery", Label: "Gallery"}))
	image := registerEditorialTestMedia(t, ctx, s, site, uuid.Nil, "gallery.png", "image/png")
	must(s.SetMediaEditorial(ctx, site, image.ID, true))
	_, err := s.SetMediaTexts(ctx, site, image.ID, "en", 0, "privatealt", "libraryonly")
	must(err)
	must(s.SetFeaturedRendition(ctx, site, image.ID, &FeaturedRendition{Checksum: strings.Repeat("d", 64), Size: 128, Width: 16, Height: 8, MediaType: "image/jpeg"}))
	block := uuid.New()
	body := func(name string) []byte {
		return fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[{"id":%q,"type":"core.image","version":1,"attrs":{"version_id":%q,"alt":"alttext","caption":%q}}]}`, block, image.ID, name+" "+strings.Repeat("旅", 100)+"東京都の観光案内")
	}
	draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Gallery", Body: body("Akira")})
	must(err)
	publish := func(d Snapshot) {
		_, err := s.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: d.ContentID, ActorID: actor, ExpectedVersion: d.Version}, HostID: host, Revision: d.Revision, Path: "/en/gallery", Visibility: "public"})
		must(err)
	}
	check := func(term string, desk, reader int) {
		t.Helper()
		q := ArchiveQuery{SiteID: site, HostID: host, Locale: "en", Limit: 2}
		drafts, err := s.SearchEditorial(ctx, EditorialScope{SiteID: site, ContentID: draft.ContentID, Reach: LocaleReach("en")}, uuid.Nil, 2, term)
		must(err)
		public, err := s.SearchPublished(ctx, q, term)
		must(err)
		all, err := s.SearchPublishedLanguages(ctx, q, term)
		must(err)
		if len(drafts) != desk || len(public) != reader || len(all) != reader {
			t.Fatalf("%q: draft=%d public=%d all=%d", term, len(drafts), len(public), len(all))
		}
	}
	publish(draft)
	check("Akira", 1, 1)
	check("東京", 1, 1)
	check("libraryonly", 0, 0)
	current, err := s.SaveDraft(ctx, SaveDraftInput{ContentID: draft.ContentID, TypeID: kind, EditorID: actor, ExpectedVersion: draft.Version + 1, Title: draft.Title, Body: body("Mika")})
	must(err)
	check("Akira", 0, 1)
	check("Mika", 1, 0)
	// Simulate old projections with no caption terms in either scope.
	_, err = s.db.ExecContext(ctx, s.bind("DELETE FROM content_search_terms WHERE content_id=?"), s.id(draft.ContentID))
	must(err)
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE content_search_documents SET terms_digest=? WHERE content_id=?"), searchTermsDigest(nil), s.id(draft.ContentID))
	must(err)
	_, err = s.db.ExecContext(ctx, s.bind("DELETE FROM storage_upgrades WHERE upgrade_key=?"), searchKeywordsUpgradeKey)
	must(err)
	must(s.UpgradeSearch(ctx))
	check("Akira", 0, 1)
	check("Mika", 1, 0)
	check("東京", 1, 1)
	publish(current)
	check("Akira", 0, 0)
	check("Mika", 1, 1)
	check("libraryonly", 0, 0)
}

func testLongSearchProjection(t *testing.T, ctx context.Context, s *Store, site, actor, host uuid.UUID) {
	t.Helper()
	typeID := uuid.New()
	if err := s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typeID, Namespace: "scale", Key: "long-search", Label: "Long search"}); err != nil {
		t.Fatal(err)
	}
	const wordCount = 1024
	words := make([]string, wordCount)
	for i := range words {
		words[i] = fmt.Sprintf("sprout%04d", i)
	}
	removed, retained := words[512], words[511]
	const added = "новийпагін"
	body := func() []byte {
		return []byte(fmt.Sprintf(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"019ab080-0000-8000-8000-00000000ed01","type":"core.paragraph","version":1,"attrs":{"text":%q}}]}`, strings.Join(words, " ")))
	}
	const title = "Canopy"
	original, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typeID, OwnerID: actor, EditorID: actor, Locale: "uk", Title: title, Body: body()})
	if err != nil {
		t.Fatal(err)
	}
	publish := func(snap Snapshot, path string, expected int64) PublishedItem {
		t.Helper()
		item, err := s.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: snap.ContentID, ActorID: actor, ExpectedVersion: expected},
			HostID: host, Revision: snap.Revision, Path: path, Visibility: "public"})
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	firstPublication := publish(original, "/uk/long-search", original.Version)
	words[512] = added
	started := time.Now()
	edit, err := s.SaveDraft(ctx, SaveDraftInput{ContentID: original.ContentID, TypeID: typeID, EditorID: actor, ExpectedVersion: original.Version + 1, Title: title, Body: body()})
	saveElapsed := time.Since(started)
	if err != nil {
		t.Fatal(err)
	}
	query := ArchiveQuery{SiteID: site, HostID: host, TypeID: typeID, Locale: "uk", Limit: 2}
	scope := EditorialScope{SiteID: site, Reach: LocaleReach("uk"), ContentID: edit.ContentID}
	assertPublic := func(term string, expected *PublishedItem) {
		t.Helper()
		rows, err := s.SearchPublished(ctx, query, term)
		if err != nil {
			t.Fatal(err)
		}
		if expected == nil {
			if len(rows) != 0 {
				t.Fatal("public search matched a term outside its selected revision")
			}
		} else if len(rows) != 1 || rows[0].ContentID != expected.ContentID || rows[0].Revision != expected.Revision ||
			rows[0].Generation != expected.Generation || rows[0].Path != expected.Path {
			t.Fatal("public search returned an incorrect projection")
		}
	}
	drafts, err := s.SearchEditorial(ctx, scope, uuid.Nil, 2, added)
	if err != nil || len(drafts) != 1 || drafts[0].DraftRevision != edit.Revision {
		t.Fatalf("long edit did not gain new draft term: matches=%d error=%v", len(drafts), err)
	}
	drafts, err = s.SearchEditorial(ctx, scope, uuid.Nil, 2, removed)
	if err != nil || len(drafts) != 0 {
		t.Fatalf("long edit retained word in current draft: matches=%d error=%v", len(drafts), err)
	}
	assertPublic(removed, &firstPublication)
	assertPublic(added, nil)
	started = time.Now()
	current := publish(edit, "/uk/long-search-updated", edit.Version)
	publishElapsed := time.Since(started)
	assertPublic(removed, nil)
	assertPublic(added, &current)
	assertPublic(retained, &current)
	selected, redirect, err := s.ResolvePublic(ctx, site, host, current.Path)
	if err != nil || redirect || selected.ContentID != current.ContentID || selected.Revision != current.Revision || selected.Generation != current.Generation {
		t.Fatalf("long document canonical selection mismatch: redirect=%t error=%v", redirect, err)
	}
	for _, scope := range []string{searchDraftScope, searchPublicScope} {
		restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM content_search_terms WHERE content_id=? AND scope=?", wordCount+1, s.id(edit.ContentID), scope)
	}
	t.Logf("search_long_document body_unique_words=%d edit_save=%s edit_publish=%s", wordCount, saveElapsed, publishElapsed)
}
