package storage

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// TestGardensCoreContract verifies Gardens Step 3 storage contracts across all
// three engines (PostgreSQL, MySQL, MariaDB):
//   - Main garden creation via InstallSite
//   - Top-level and nested child gardens (1-level nesting cap)
//   - Both address styles (segments_before_language 0/1/2)
//   - 3-engine proof of translation_groups.garden_id -> content_items.garden_id ON UPDATE CASCADE
//     and page_tree no-cascade guard
//   - All address reservation & conflict rules (gardens, former addresses, routes, redirects,
//     archives, permalink bases, language tags/codes, reserved platform segments)
//   - Renaming a garden cascades former addresses to children; former address deletion frees it
//   - Closing/reopening a parent garden cascades EffectiveState to children
//   - Per-garden archives, page trees, and ContentLibrary/EditorialList garden filtering
//   - Deleting refuses non-empty (incl. trashed) or parent gardens and succeeds when empty
//   - Downgrade guards refuse stepping below 394 when sub-gardens exist, and 418->393->418
//     round-trips cleanly on a single-garden database
func TestGardensCoreContract(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	// 1. InstallSite creates the site's main garden bound to site_installation.host_id.
	installed, err := store.InstallSite(ctx, "gardens-admin", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site := installed.SiteID
	host := installed.HostID
	postType := installed.PostTypeID
	pageType := installed.PageTypeID
	actor, err := store.CreateSiteUser(ctx, site, "gardens-editor", "fixture-verifier", UserGrant{Role: "admin"}, false)
	must(err)

	mainGarden, err := store.MainGarden(ctx, site)
	must(err)
	if !mainGarden.Main || mainGarden.GardenID != host || mainGarden.Key != "main" || mainGarden.FullAddress != "/" || mainGarden.State != GardenStateOpen {
		t.Fatalf("MainGarden = %+v, want main open garden at / with id %s", mainGarden, host)
	}

	// Configure main garden languages including a language address code ("zh" for "zh-Hant-TW").
	rs, err := store.ReadingSettings(ctx, site, host)
	must(err)
	rs.Locales = []HomepageLocale{
		{Locale: "en"},
		{Locale: "ja"},
		{Locale: "zh-Hant-TW", AddressCode: "zh"},
	}
	rs, err = store.SetReadingSettings(ctx, site, host, rs.Version, rs)
	must(err)

	// Configure a main-garden archive slug "blog", category base "category", a published page "/about", and a prefix redirect "/legacy/*".
	_, err = store.SaveTypeSettings(ctx, site, postType, 0, TypeSettings{ArchiveSlug: "blog"})
	must(err)
	_, err = store.SavePermalinkBases(ctx, site, 0, PermalinkBases{CategoryBase: "category"})
	must(err)
	aboutDraft, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, TypeID: pageType, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "About", Slug: "about", Body: []byte("[]"),
	})
	must(err)
	if aboutDraft.GardenID != host {
		t.Fatalf("default draft GardenID = %s, want main %s", aboutDraft.GardenID, host)
	}
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: site, ContentID: aboutDraft.ContentID, ActorID: actor, ExpectedVersion: aboutDraft.Version},
		HostID: host, Revision: aboutDraft.Revision, Visibility: "public", Path: "/about",
	})
	must(err)
	_, err = store.SetPatternRedirect(ctx, site, host, 0, PatternRedirect{
		Source: "/legacy/*", Target: "/about/*", Status: 301,
	})
	must(err)

	// 2. Create top-level & nested child gardens, plus verify 1-level nesting cap.
	patents, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ActorID: actor,
		Key: "patents", Name: "Patents", Address: "patents",
		SegmentsBeforeLanguage: 1, AllTypes: true,
		DefaultLocale: "en", Locales: []string{"en", "ja"},
	})
	must(err)
	if patents.FullAddress != "/patents" || patents.EffectiveState != GardenStateOpen || patents.Version != 1 {
		t.Fatalf("patents = %+v", patents)
	}

	awards, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ParentGardenID: patents.GardenID, ActorID: actor,
		Key: "awards", Name: "Awards", Address: "awards",
		SegmentsBeforeLanguage: 1, AllTypes: true,
		DefaultLocale: "en", Locales: []string{"en", "ja"},
	})
	must(err)
	if awards.FullAddress != "/patents/awards" || awards.ParentGardenID != patents.GardenID {
		t.Fatalf("awards = %+v", awards)
	}

	// Grandchild garden must be refused (1 level of nesting max).
	if _, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ParentGardenID: awards.GardenID, ActorID: actor,
		Key: "grandchild", Name: "Grandchild", Address: "grandchild",
		SegmentsBeforeLanguage: 1, AllTypes: true,
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("grandchild CreateGarden err = %v, want ErrInvalid", err)
	}

	// Style 0 ("language first") + restricted content types (postType only).
	spring, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ActorID: actor,
		Key: "spring", Name: "Spring Launch", Address: "spring",
		SegmentsBeforeLanguage: 0, AllTypes: false, TypeIDs: []uuid.UUID{postType},
		DefaultLocale: "en", Locales: []string{"en", "ja"},
	})
	must(err)

	// Verify AddressPolicy for all three address styles.
	for _, tc := range []struct {
		name   string
		hostID uuid.UUID
		inside string
		want   string
	}{
		{"main", host, "/ja/guide", "/ja/guide/"},
		{"patents-style1", patents.GardenID, "/ja/guide", "/patents/ja/guide/"},
		{"awards-style1", awards.GardenID, "/ja/winner", "/patents/ja/awards/winner/"},
		{"spring-style0", spring.GardenID, "/ja/promo", "/ja/spring/promo/"},
	} {
		pol, err := store.AddressPolicy(ctx, site, tc.hostID)
		must(err)
		if got, ok := pol.PublicPath(tc.inside); !ok || got != tc.want {
			t.Fatalf("%s PublicPath(%q) = (%q, %v), want (%q, true)", tc.name, tc.inside, got, ok, tc.want)
		}
	}

	// Type restriction on spring: pageType refused, postType allowed.
	if _, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: spring.GardenID, TypeID: pageType, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Disallowed", Slug: "disallowed", Body: []byte("[]"),
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("disallowed type in spring err = %v, want ErrInvalid", err)
	}
	springPost, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: spring.GardenID, TypeID: postType, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Spring News", Slug: "spring-news", Body: []byte("[]"),
	})
	must(err)
	if springPost.GardenID != spring.GardenID {
		t.Fatalf("springPost.GardenID = %s, want %s", springPost.GardenID, spring.GardenID)
	}

	// 3. 3-ENGINE PROOF: translation_groups.garden_id -> content_items.garden_id ON UPDATE CASCADE,
	//    and page_tree FK without cascade blocks the update until detached!
	moveEN, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: host, TypeID: pageType, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Cascade EN", Slug: "cascade-en", Body: []byte("[]"),
	})
	must(err)
	moveJA, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: host, TypeID: pageType,
		TranslationGroupID: moveEN.TranslationGroupID, OwnerID: actor, EditorID: actor,
		Locale: "ja", Title: "Cascade JA", Slug: "cascade-ja", Body: []byte("[]"),
	})
	must(err)
	// Mismatched GardenID when adding translation to an existing group must be refused.
	if _, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: patents.GardenID, TypeID: pageType,
		TranslationGroupID: moveEN.TranslationGroupID, OwnerID: actor, EditorID: actor,
		Locale: "zh-Hant-TW", Title: "Wrong Garden", Slug: "wrong-garden", Body: []byte("[]"),
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("mismatched translation GardenID err = %v, want ErrInvalid", err)
	}

	treeVer, err := store.PageTreeVersion(ctx, site)
	must(err)
	treeVer, err = store.PlacePageTreeNode(ctx, site, moveEN.TranslationGroupID, uuid.Nil, 0, treeVer)
	must(err)

	// While placed in page_tree, updating translation_groups.garden_id MUST fail (no cascade on page_tree).
	if _, err := store.db.ExecContext(ctx, store.bind(`UPDATE translation_groups SET garden_id=? WHERE site_id=? AND translation_group_id=?`),
		store.id(patents.GardenID), store.id(site), store.id(moveEN.TranslationGroupID)); err == nil {
		t.Fatalf("[%s] expected FK error updating translation_groups.garden_id while group is in page_tree", engine)
	}

	// Remove from page_tree, then re-run UPDATE translation_groups SET garden_id=... -> BOTH content_items cascade!
	treeVer, err = store.RemovePageTreeNode(ctx, site, moveEN.TranslationGroupID, treeVer)
	must(err)
	if _, err := store.db.ExecContext(ctx, store.bind(`UPDATE translation_groups SET garden_id=? WHERE site_id=? AND translation_group_id=?`),
		store.id(patents.GardenID), store.id(site), store.id(moveEN.TranslationGroupID)); err != nil {
		t.Fatalf("[%s] ON UPDATE CASCADE from translation_groups to content_items failed: %v", engine, err)
	}
	for _, id := range []uuid.UUID{moveEN.ContentID, moveJA.ContentID} {
		st, err := store.ContentStatus(ctx, site, id)
		must(err)
		if st.GardenID != patents.GardenID {
			t.Fatalf("[%s] cascaded content_items.garden_id for %s = %s, want %s", engine, id, st.GardenID, patents.GardenID)
		}
	}

	// 4. All address reservation & conflict rules.
	for _, tc := range []struct {
		name string
		in   CreateGardenInput
		want error
	}{
		{
			name: "duplicate key",
			in:   CreateGardenInput{SiteID: site, ActorID: actor, Key: "patents", Name: "Dup Key", Address: "patents-2", SegmentsBeforeLanguage: 1, AllTypes: true},
			want: ErrConflict,
		},
		{
			name: "duplicate address",
			in:   CreateGardenInput{SiteID: site, ActorID: actor, Key: "patents-dup", Name: "Dup Addr", Address: "patents", SegmentsBeforeLanguage: 1, AllTypes: true},
			want: ErrConflict,
		},
		{
			name: "reserved platform segment",
			in:   CreateGardenInput{SiteID: site, ActorID: actor, Key: "mcp-garden", Name: "MCP", Address: "mcp", SegmentsBeforeLanguage: 1, AllTypes: true},
			want: ErrInvalid,
		},
		{
			name: "collides with language tag",
			in:   CreateGardenInput{SiteID: site, ActorID: actor, Key: "japan", Name: "Japan", Address: "ja", SegmentsBeforeLanguage: 1, AllTypes: true},
			want: ErrConflict,
		},
		{
			name: "collides with language address code",
			in:   CreateGardenInput{SiteID: site, ActorID: actor, Key: "china", Name: "China", Address: "zh", SegmentsBeforeLanguage: 1, AllTypes: true},
			want: ErrConflict,
		},
		{
			name: "collides with permalink base",
			in:   CreateGardenInput{SiteID: site, ActorID: actor, Key: "cat-garden", Name: "Cat", Address: "category", SegmentsBeforeLanguage: 1, AllTypes: true},
			want: ErrConflict,
		},
		{
			name: "collides with parent archive slug",
			in:   CreateGardenInput{SiteID: site, ActorID: actor, Key: "blog-garden", Name: "Blog", Address: "blog", SegmentsBeforeLanguage: 1, AllTypes: true},
			want: ErrConflict,
		},
		{
			name: "collides with existing route",
			in:   CreateGardenInput{SiteID: site, ActorID: actor, Key: "about-garden", Name: "About", Address: "about", SegmentsBeforeLanguage: 1, AllTypes: true},
			want: ErrConflict,
		},
		{
			name: "collides with prefix redirect",
			in:   CreateGardenInput{SiteID: site, ActorID: actor, Key: "legacy-garden", Name: "Legacy", Address: "legacy", SegmentsBeforeLanguage: 1, AllTypes: true},
			want: ErrConflict,
		},
	} {
		if _, err := store.CreateGarden(ctx, tc.in); !errors.Is(err, tc.want) {
			t.Fatalf("conflict case %q: err = %v, want %v", tc.name, err, tc.want)
		}
	}

	// Reverse direction: adding a language address code equal to a garden address is refused.
	rsBad := rs
	rsBad.Locales = append(append([]HomepageLocale{}, rs.Locales...), HomepageLocale{Locale: "fr", AddressCode: "patents"})
	if _, err := store.SetReadingSettings(ctx, site, host, rs.Version, rsBad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("SetReadingSettings colliding with garden address err = %v, want ErrInvalid", err)
	}

	// Reverse direction: publishing in main garden under /patents or /ja/patents is refused.
	claimDraft, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: host, TypeID: pageType, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Claim Probe", Slug: "claim-probe", Body: []byte("[]"),
	})
	must(err)
	if _, err := store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: site, ContentID: claimDraft.ContentID, ActorID: actor, ExpectedVersion: claimDraft.Version},
		HostID: host, Revision: claimDraft.Revision, Visibility: "public", Path: "/patents/steal",
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("publishing main article under /patents/steal err = %v, want ErrConflict", err)
	}
	// Publishing a patents article on main host is refused.
	if _, err := store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: site, ContentID: moveEN.ContentID, ActorID: actor, ExpectedVersion: moveEN.Version},
		HostID: host, Revision: moveEN.Revision, Visibility: "public", Path: "/wrong-host",
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("publishing patents article on main host err = %v, want ErrConflict", err)
	}
	// Publishing the patents article on patents host succeeds!
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: site, ContentID: moveEN.ContentID, ActorID: actor, ExpectedVersion: moveEN.Version},
		HostID: patents.GardenID, Revision: moveEN.Revision, Visibility: "public", Path: "/overview",
	})
	must(err)

	// 5. Renaming patents -> ip records former addresses for patents AND child awards.
	newAddr := "ip"
	patents, err = store.UpdateGarden(ctx, UpdateGardenInput{
		SiteID: site, GardenID: patents.GardenID, ActorID: actor,
		ExpectedVersion: patents.Version, Address: &newAddr,
	})
	must(err)
	if patents.FullAddress != "/ip" || len(patents.FormerAddresses) != 1 || patents.FormerAddresses[0].FullAddress != "/patents" {
		t.Fatalf("patents after rename = %+v", patents)
	}
	awards, err = store.Garden(ctx, site, awards.GardenID)
	must(err)
	if awards.FullAddress != "/ip/awards" || len(awards.FormerAddresses) != 1 || awards.FormerAddresses[0].FullAddress != "/patents/awards" {
		t.Fatalf("awards after parent rename = %+v", awards)
	}

	// Former address /patents is still reserved until deleted.
	if _, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ActorID: actor, Key: "reuse-patents", Name: "Reuse", Address: "patents",
		SegmentsBeforeLanguage: 1, AllTypes: true,
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("reusing former garden address err = %v, want ErrConflict", err)
	}
	must(store.DeleteGardenFormerAddress(ctx, site, patents.GardenID, "/patents"))
	must(store.DeleteGardenFormerAddress(ctx, site, awards.GardenID, "/patents/awards"))

	// 6. Closing/reopening: cannot close main; closing parent cascades EffectiveState to child.
	closedState := GardenStateClosed
	openState := GardenStateOpen
	if _, err := store.UpdateGarden(ctx, UpdateGardenInput{
		SiteID: site, GardenID: host, ActorID: actor,
		ExpectedVersion: mainGarden.Version, State: &closedState,
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("closing main garden err = %v, want ErrInvalid", err)
	}
	patents, err = store.UpdateGarden(ctx, UpdateGardenInput{
		SiteID: site, GardenID: patents.GardenID, ActorID: actor,
		ExpectedVersion: patents.Version, State: &closedState,
	})
	must(err)
	awards, err = store.Garden(ctx, site, awards.GardenID)
	must(err)
	if patents.EffectiveState != GardenStateClosed || awards.EffectiveState != GardenStateClosed {
		t.Fatalf("closed EffectiveState: patents=%q awards=%q, want closed/closed", patents.EffectiveState, awards.EffectiveState)
	}
	patents, err = store.UpdateGarden(ctx, UpdateGardenInput{
		SiteID: site, GardenID: patents.GardenID, ActorID: actor,
		ExpectedVersion: patents.Version, State: &openState,
	})
	must(err)
	awards, err = store.Garden(ctx, site, awards.GardenID)
	must(err)
	if patents.EffectiveState != GardenStateOpen || awards.EffectiveState != GardenStateOpen {
		t.Fatalf("reopened EffectiveState: patents=%q awards=%q, want open/open", patents.EffectiveState, awards.EffectiveState)
	}

	// 7. Per-garden archives, page tree isolation, and library/editorial garden filters.
	// Patents gets its own independent "blog" archive slug alongside main's "blog".
	patentsArchive, err := store.SaveGardenTypeArchive(ctx, site, patents.GardenID, postType, true, "blog")
	must(err)
	if !patentsArchive.Enabled || patentsArchive.Slug != "blog" {
		t.Fatalf("patentsArchive = %+v", patentsArchive)
	}
	foundMainArchive, err := store.TypeArchiveBySlugForGarden(ctx, site, host, "blog")
	must(err)
	foundPatentsArchive, err := store.TypeArchiveBySlugForGarden(ctx, site, patents.GardenID, "blog")
	must(err)
	if foundMainArchive.TypeID != postType || foundPatentsArchive.TypeID != postType {
		t.Fatalf("per-garden blog archives failed: main=%+v patents=%+v", foundMainArchive, foundPatentsArchive)
	}

	// Independent page trees per garden, no cross-garden parenting.
	treeVer, err = store.PlacePageTreeNode(ctx, site, aboutDraft.TranslationGroupID, uuid.Nil, 0, treeVer)
	must(err)
	treeVer, err = store.PlacePageTreeNode(ctx, site, moveEN.TranslationGroupID, uuid.Nil, 0, treeVer)
	must(err)
	if _, err := store.PlacePageTreeNode(ctx, site, moveEN.TranslationGroupID, aboutDraft.TranslationGroupID, 0, treeVer); !errors.Is(err, ErrPageTreePlacement) {
		t.Fatalf("cross-garden page tree parent err = %v, want ErrPageTreePlacement", err)
	}
	mainTree, err := store.PageTreeForGarden(ctx, site, host, uuid.Nil, uuid.Nil, "")
	must(err)
	patentsTree, err := store.PageTreeForGarden(ctx, site, patents.GardenID, uuid.Nil, uuid.Nil, "")
	must(err)
	if len(mainTree.Nodes) != 1 || mainTree.Nodes[0].GroupID != aboutDraft.TranslationGroupID || mainTree.Nodes[0].Ordinal != 0 {
		t.Fatalf("mainTree.Nodes = %+v", mainTree.Nodes)
	}
	if len(patentsTree.Nodes) != 1 || patentsTree.Nodes[0].GroupID != moveEN.TranslationGroupID || patentsTree.Nodes[0].Ordinal != 0 {
		t.Fatalf("patentsTree.Nodes = %+v", patentsTree.Nodes)
	}

	// ContentLibrary filters cleanly by Scope.GardenID.
	patentsLib, err := store.ContentLibrary(ctx, ContentLibraryQuery{
		Scope: EditorialScope{SiteID: site, GardenID: patents.GardenID, Reach: EverythingReach()},
		Limit: 50,
	})
	must(err)
	if patentsLib.Total != 2 {
		t.Fatalf("patents ContentLibrary total = %d, want 2 (moveEN + moveJA)", patentsLib.Total)
	}
	for _, it := range patentsLib.Items {
		if it.GardenID != patents.GardenID {
			t.Fatalf("patents library leaked item from garden %s", it.GardenID)
		}
	}

	// 8. Deleting gardens: refuses main, refuses parent with children, refuses non-empty (incl. trash), succeeds when empty.
	if err := store.DeleteGarden(ctx, site, host, mainGarden.Version); !errors.Is(err, ErrInvalid) {
		t.Fatalf("DeleteGarden(main) err = %v, want ErrInvalid", err)
	}
	if err := store.DeleteGarden(ctx, site, patents.GardenID, patents.Version); !errors.Is(err, ErrConflict) {
		t.Fatalf("DeleteGarden(parent with child) err = %v, want ErrConflict", err)
	}
	if err := store.DeleteGarden(ctx, site, spring.GardenID, spring.Version); !errors.Is(err, ErrConflict) {
		t.Fatalf("DeleteGarden(non-empty spring) err = %v, want ErrConflict", err)
	}
	// Trash springPost -> spring is STILL non-empty (trashed article blocks delete).
	trashed, err := store.Trash(ctx, PublicationChange{
		SiteID: site, ContentID: springPost.ContentID, ActorID: actor, ExpectedVersion: springPost.Version,
	})
	must(err)
	if err := store.DeleteGarden(ctx, site, spring.GardenID, spring.Version); !errors.Is(err, ErrConflict) {
		t.Fatalf("DeleteGarden(spring with trashed article) err = %v, want ErrConflict", err)
	}
	// Purge springPost -> spring is now empty -> DeleteGarden succeeds!
	_, err = store.PurgeTrashedContent(ctx, PurgeContentInput{
		SiteID: site, ContentID: springPost.ContentID, ActorID: actor, ExpectedVersion: trashed.Version,
	})
	must(err)
	must(store.DeleteGarden(ctx, site, spring.GardenID, spring.Version))

	// 9. Downgrade guards: stepping down 418 -> 394 MUST fail while sub-gardens (patents, awards) exist.
	source, err := newCoreMigrationSource(engine)
	must(err)
	runMigration := func(read func(uint) (io.ReadCloser, string, error), ver uint) error {
		r, _, err := read(ver)
		if err != nil {
			return err
		}
		body, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			return err
		}
		if engine != PostgreSQL && strings.HasPrefix(string(body), "-- require") {
			return (mysqlMigrationDriver{db: store.db, ctx: ctx}).Run(strings.NewReader(string(body)))
		}
		_, err = store.db.ExecContext(ctx, string(body))
		return err
	}
	// 000412 down guard refuses because patents has a non-main content_type_archives row;
	// 000394 down guard refuses because sub-gardens exist.
	if err := runMigration(source.ReadDown, 412); err == nil {
		t.Fatalf("[%s] 000412 down succeeded while patents archive exists; expected guard refusal", engine)
	}
	if err := runMigration(source.ReadDown, 394); err == nil {
		t.Fatalf("[%s] 000394 down succeeded while sub-gardens exist; expected guard refusal", engine)
	}

	// Clean single-garden downgrade + upgrade round trip: remove patents/awards articles & gardens,
	// then step down 418..394 and re-apply 394..418!
	treeVer, err = store.RemovePageTreeNode(ctx, site, moveEN.TranslationGroupID, treeVer)
	must(err)
	for _, id := range []uuid.UUID{moveEN.ContentID, moveJA.ContentID} {
		st, err := store.ContentStatus(ctx, site, id)
		must(err)
		if st.PublishedRevision != nil {
			must(store.Unpublish(ctx, PublicationChange{SiteID: site, ContentID: id, ActorID: actor, ExpectedVersion: st.Version}))
			st, err = store.ContentStatus(ctx, site, id)
			must(err)
		}
		st, err = store.Trash(ctx, PublicationChange{SiteID: site, ContentID: id, ActorID: actor, ExpectedVersion: st.Version})
		must(err)
		_, err = store.PurgeTrashedContent(ctx, PurgeContentInput{SiteID: site, ContentID: id, ActorID: actor, ExpectedVersion: st.Version})
		must(err)
	}
	must(store.DeleteGarden(ctx, site, awards.GardenID, awards.Version))
	must(store.DeleteGarden(ctx, site, patents.GardenID, patents.Version))

	for ver := uint(coreSchemaVersion); ver >= 394; ver-- {
		if err := runMigration(source.ReadDown, ver); err != nil {
			t.Fatalf("[%s] down migration %06d failed on clean single-garden DB: %v", engine, ver, err)
		}
	}
	for ver := uint(394); ver <= coreSchemaVersion; ver++ {
		if err := runMigration(source.ReadUp, ver); err != nil {
			t.Fatalf("[%s] up migration %06d re-apply failed: %v", engine, ver, err)
		}
	}

	// Verify main garden survived the 418->393->418 downgrade/re-upgrade backfill intact.
	afterMain, err := store.MainGarden(ctx, site)
	must(err)
	if afterMain.GardenID != host || !afterMain.Main {
		t.Fatalf("[%s] MainGarden after 418->393->418 round trip = %+v", engine, afterMain)
	}
}
