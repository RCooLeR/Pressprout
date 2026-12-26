package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// TestGardenCopyStorageContract verifies Step 9 ("Spring 2028 from Spring 2027")
// across PostgreSQL, MySQL, and MariaDB:
// 1. Copies look settings, languages/reading profile, archives, hierarchical taxonomies,
//    source-owned unshared media metadata (sharing zero mutable rows), reusable sections,
//    multi-language articles, page tree, site sections, menus/locations, and option editions.
// 2. Rewrites all internal references (article picker fields, core.section pins, source-owned
//    media versions, rich-text links into source garden, menu content/term/URL links) to point
//    to the copies, while leaving external URLs, other-garden links, and all_gardens shared
//    media untouched.
// 3. Supports both PublishCopies=true (publishes live copies and remaps reading homepage)
//    and PublishCopies=false (draft copies with clean reading settings).
// 4. Editing/mutating objects in the source garden afterwards never affects the copy.
func TestGardenCopyStorageContract(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	now := time.Date(2026, 12, 26, 16, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	installed, err := store.InstallSite(ctx, "s9-admin", "fixture-verifier", builtinmodules.Defaults().With(builtinmodules.Sections, true))
	must(err)
	site := installed.SiteID
	adminCred, err := store.SiteUserCredential(ctx, site, "s9-admin")
	must(err)
	adminID := adminCred.UserID

	// Provision a custom article type with an article picker and an image picker.
	relatedField := uuid.New()
	bannerField := uuid.New()
	campaignType := uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{
		SiteID: site, TypeID: campaignType, Namespace: "contract", Key: "campaign-page", Label: "Campaign Page",
		Fields: []FieldDefinition{
			{ID: relatedField, Key: "related_page", Kind: "reference", Label: "Related page", ReferenceEditor: "article"},
			{ID: bannerField, Key: "banner_image", Kind: "reference", Label: "Banner image", ReferenceEditor: "image"},
		},
	}))
	must(store.EnableReusableSections(ctx, site))

	// Option page with a text field (private option pages support scalar fields, not references).
	optHeadlineField := uuid.New()
	_, err = store.DefineOptionPage(ctx, site, 0, OptionPageDefinition{
		OptionPageSummary: OptionPageSummary{Key: "campaign-banner", Title: "Campaign Banner"},
		Fields:            []FieldDefinition{{ID: optHeadlineField, Key: "headline", Kind: "text", Label: "Headline"}},
	})
	must(err)

	// Create Spring 2027 and an unrelated Patents garden.
	spring27, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ActorID: adminID, Key: "spring-2027", Name: "Spring 2027", Address: "spring-2027",
		SegmentsBeforeLanguage: 1, AllTypes: true,
		Layout: "campaign", TokenSet: "warm", Navigation: SiteSectionNavigationMenu, MenuKey: "primary",
		DefaultLocale: "en", Locales: []string{"en", "fr"},
	})
	must(err)
	patents, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ActorID: adminID, Key: "patents", Name: "Patents", Address: "patents",
		SegmentsBeforeLanguage: 1, AllTypes: true,
		DefaultLocale: "en", Locales: []string{"en"},
	})
	must(err)

	// Archive setting on Spring 2027.
	_, err = store.SaveGardenTypeArchive(ctx, site, spring27.GardenID, campaignType, true, "stories")
	must(err)

	// Hierarchical category in Spring 2027.
	parentCat, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{
		SiteID: site, GardenID: spring27.GardenID, Kind: "category", Locale: "en", Label: "Events", Slug: "events",
	})
	must(err)
	childCat, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{
		SiteID: site, GardenID: spring27.GardenID, Kind: "category", Locale: "en", Label: "Keynotes", Slug: "keynotes", ParentID: &parentCat.ID,
	})
	must(err)

	digest := func(s string) string {
		h := sha256.Sum256([]byte(s))
		return hex.EncodeToString(h[:])
	}
	// One unshared image owned by Spring 2027, and one shared (all_gardens=true) image owned by Main.
	springImg, err := store.RegisterPrivateFileVersion(ctx, site, PrivateFileVersion{
		Checksum: digest("spring27-hero"), Size: 512, ContentType: "image/png", Name: "spring27-hero.png",
		GardenID: spring27.GardenID,
	})
	must(err)
	must(store.SetMediaEditorial(ctx, site, springImg.ID, true))
	sharedImg, err := store.RegisterPrivateFileVersion(ctx, site, PrivateFileVersion{
		Checksum: digest("global-logo"), Size: 256, ContentType: "image/png", Name: "global-logo.png",
		AllGardens: true,
	})
	must(err)
	must(store.SetMediaEditorial(ctx, site, sharedImg.ID, true))

	// Approved reusable section in Spring 2027.
	secBody := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"` + uuid.NewString() + `","type":"core.paragraph","version":1,"attrs":{"text":"Spring CTA"}}]}`)
	sec27, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: spring27.GardenID, TypeID: SectionTypeID(site), OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "CTA Block", Slug: "cta-block", Body: secBody,
	})
	must(err)
	must(store.ApproveReusableSection(ctx, PublicationChange{
		SiteID: site, ContentID: sec27.ContentID, ActorID: adminID, ExpectedVersion: sec27.Version,
	}, sec27.Revision))

	// An article in Patents (external to Spring 2027 — must NOT be copied or rewritten).
	emptyBody := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[]}`)
	patentArt, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: patents.GardenID, TypeID: campaignType, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Patent Overview", Slug: "overview", Body: emptyBody,
	})
	must(err)

	// Details page in Spring 2027 (EN + FR), published.
	detailsEN, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: spring27.GardenID, TypeID: campaignType, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Event Details", Slug: "details", Body: emptyBody,
		TermIDs: []uuid.UUID{childCat.ID},
	})
	must(err)
	detailsFR, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: spring27.GardenID, TranslationGroupID: detailsEN.TranslationGroupID,
		TypeID: campaignType, OwnerID: adminID, EditorID: adminID,
		Locale: "fr", Title: "Détails", Slug: "details", Body: emptyBody,
	})
	must(err)
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: site, ContentID: detailsEN.ContentID, ActorID: adminID, ExpectedVersion: detailsEN.Version},
		HostID: spring27.GardenID, Revision: detailsEN.Revision, Path: "/details", Visibility: "public",
	})
	must(err)
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: site, ContentID: detailsFR.ContentID, ActorID: adminID, ExpectedVersion: detailsFR.Version},
		HostID: spring27.GardenID, Revision: detailsFR.Revision, Path: "/fr/details", Visibility: "public",
	})
	must(err)

	// Home page in Spring 2027 linking to Details (article picker + internal rich-text href),
	// external URL https://example.org/docs, other-garden href /patents/overview/,
	// pinning sec27, and referencing springImg (cover) + sharedImg (banner field).
	homeBody := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[
		{"id":"` + uuid.NewString() + `","type":"core.rich-text","version":1,"attrs":{"document":{"type":"doc","content":[{"type":"paragraph","content":[
			{"type":"text","text":"Internal","marks":[{"type":"link","attrs":{"href":"/spring-2027/details/?utm=1#top"}}]},
			{"type":"text","text":" External","marks":[{"type":"link","attrs":{"href":"https://example.org/docs"}}]},
			{"type":"text","text":" Patents","marks":[{"type":"link","attrs":{"href":"/patents/overview/"}}]}
		]}]}}},
		{"id":"` + uuid.NewString() + `","type":"core.section","version":1,"attrs":{"section_id":"` + sec27.ContentID.String() + `","revision":1}}
	]}`)
	homeEN, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: spring27.GardenID, TypeID: campaignType, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Spring 2027 Home", Slug: "home", Body: homeBody,
		FeaturedImageVersionID: &springImg.ID,
		Values: []FieldValue{
			{ID: uuid.New(), FieldID: relatedField, Kind: "reference", State: "scalar", Ordinal: 0, Reference: &detailsEN.ContentID},
			{ID: uuid.New(), FieldID: bannerField, Kind: "reference", State: "scalar", Ordinal: 1, Reference: &sharedImg.ID},
		},
	})
	must(err)
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: site, ContentID: homeEN.ContentID, ActorID: adminID, ExpectedVersion: homeEN.Version},
		HostID: spring27.GardenID, Revision: homeEN.Revision, Path: "/home", Visibility: "public",
	})
	must(err)

	// Set Reading settings homepage & site profile on Spring 2027.
	rs27, err := store.ReadingSettings(ctx, site, spring27.GardenID)
	must(err)
	home27Ref := homeEN.ContentID
	rs27.Locales[0].ContentID = &home27Ref
	rs27.Locales[0].SiteTitle = "Spring Conference"
	_, err = store.SetReadingSettings(ctx, site, spring27.GardenID, rs27.Version, rs27)
	must(err)

	// Place home -> details in Spring 2027 page_tree and attach a site_section.
	treeVer, err := store.PageTreeVersion(ctx, site)
	must(err)
	treeVer, err = store.PlacePageTreeNode(ctx, site, homeEN.TranslationGroupID, uuid.Nil, 0, treeVer)
	must(err)
	treeVer, err = store.PlacePageTreeNode(ctx, site, detailsEN.TranslationGroupID, homeEN.TranslationGroupID, 0, treeVer)
	must(err)
	_, _, err = store.CreateSiteSectionInGarden(ctx, site, spring27.GardenID, adminID, "hero-band", homeEN.TranslationGroupID, treeVer, SiteSectionSettings{
		Layout: "landing", TokenSet: "bright", Navigation: SiteSectionNavigationTree,
	})
	must(err)

	// Navigation menu on Spring 2027 linking to detailsEN, patentArt (external garden!), childCat, internal URL, external URL.
	_, err = store.SaveNamedNavigationMenuInGarden(ctx, site, spring27.GardenID, adminID, "en", "primary", 0, "Primary", []NavigationEntry{
		{Label: "Details", ContentID: &detailsEN.ContentID},
		{Label: "Patents", ContentID: &patentArt.ContentID},
		{Label: "Keynotes", TermID: &childCat.ID},
		{Label: "Direct", URL: "/spring-2027/details"},
		{Label: "External", URL: "https://example.org/"},
	})
	must(err)
	_, err = store.AssignNavigationLocationsInGarden(ctx, site, spring27.GardenID, "en", []NavigationLocation{{Location: "header", MenuKey: "primary"}})
	must(err)

	// Option edition on Spring 2027.
	var sessDigest [32]byte
	sessDigest[0] = 9
	must(store.CreateUserSession(ctx, site, adminID, 1, sessDigest, now.Add(time.Hour)))
	headline := "Welcome Spring"
	_, err = store.SaveOptionEditionInGarden(ctx, site, spring27.GardenID, adminID, sessDigest, "campaign-banner", "en", 0, 1, []FieldValue{
		{ID: uuid.New(), FieldID: optHeadlineField, Kind: "text", State: "scalar", Text: &headline},
	})
	must(err)

	// ACT: Copy Spring 2027 -> Spring 2028 (with PublishCopies=true)!
	copied, err := store.CopyGarden(ctx, CopyGardenInput{
		SiteID: site, SourceGardenID: spring27.GardenID, ActorID: adminID,
		Key: "spring-2028", Name: "Spring 2028", Address: "spring-2028",
		SegmentsBeforeLanguage: 1, PublishCopies: true,
	})
	must(err)
	spring28 := copied.Garden
	if spring28.Key != "spring-2028" || spring28.Layout != "campaign" || spring28.TokenSet != "warm" || spring28.MenuKey != "primary" {
		t.Fatalf("[%s] copied garden metadata mismatch: %+v", engine, spring28)
	}
	if copied.ArticlesCopied != 4 || copied.ArticlesPublished != 3 || copied.TermsCopied != 2 ||
		copied.MediaFilesCopied != 1 || copied.MenusCopied != 1 || copied.PageTreeNodesCopied != 2 ||
		copied.SiteSectionsCopied != 1 || copied.OptionsCopied != 1 || copied.ArchivesCopied != 1 {
		t.Fatalf("[%s] unexpected copy counts: %+v", engine, copied)
	}

	// Verify copied articles in Spring 2028 have rewritten internal links & isolated assets!
	lib28, err := store.ContentLibrary(ctx, ContentLibraryQuery{
		Scope: EditorialScope{SiteID: site, GardenID: spring28.GardenID, Reach: EverythingReach()},
		Limit: 20,
	})
	must(err)
	var home28ID, details28ID, sec28ID uuid.UUID
	for _, it := range lib28.Items {
		switch {
		case it.TypeID == SectionTypeID(site):
			sec28ID = it.ContentID
		case it.Locale == "en" && it.Title == "Spring 2027 Home":
			home28ID = it.ContentID
		case it.Locale == "en" && it.Title == "Event Details":
			details28ID = it.ContentID
		}
	}
	if home28ID == uuid.Nil || details28ID == uuid.Nil || sec28ID == uuid.Nil {
		t.Fatalf("[%s] missing copied articles in spring-2028: %+v", engine, lib28.Items)
	}
	if home28ID == homeEN.ContentID || details28ID == detailsEN.ContentID || sec28ID == sec27.ContentID {
		t.Fatalf("[%s] copied articles reused source content IDs!", engine)
	}

	home28Snap, err := store.GetRevision(ctx, home28ID, campaignType, 1)
	must(err)
	// Featured image was cloned (new version ID owned by spring28), NOT shared with spring27!
	if home28Snap.FeaturedImageVersionID == nil || *home28Snap.FeaturedImageVersionID == springImg.ID {
		t.Fatalf("[%s] home28 featured image = %v, want cloned version != %s", engine, home28Snap.FeaturedImageVersionID, springImg.ID)
	}
	imgGarden, imgShared, err := store.MediaVersionGarden(ctx, site, *home28Snap.FeaturedImageVersionID)
	must(err)
	if imgGarden != spring28.GardenID || imgShared {
		t.Fatalf("[%s] cloned media garden=(%s, %v), want (%s, false)", engine, imgGarden, imgShared, spring28.GardenID)
	}
	// Article picker points to details28ID (rewritten); banner picker still points to sharedImg.ID!
	var gotRelated, gotBanner uuid.UUID
	for _, v := range home28Snap.Values {
		if v.FieldID == relatedField && v.Reference != nil {
			gotRelated = *v.Reference
		}
		if v.FieldID == bannerField && v.Reference != nil {
			gotBanner = *v.Reference
		}
	}
	if gotRelated != details28ID {
		t.Fatalf("[%s] home28 related_page = %s, want details28=%s (not details27=%s)", engine, gotRelated, details28ID, detailsEN.ContentID)
	}
	if gotBanner != sharedImg.ID {
		t.Fatalf("[%s] home28 shared banner = %s, want sharedImg=%s", engine, gotBanner, sharedImg.ID)
	}
	// Body JSON: internal link rewritten to /spring-2028/details/?utm=1#top, external & patents untouched, section pinned to sec28ID!
	bodyStr := string(home28Snap.Body)
	if !strings.Contains(bodyStr, `"/spring-2028/details/?utm=1#top"`) {
		t.Fatalf("[%s] internal rich-text href not rewritten: %s", engine, bodyStr)
	}
	if !strings.Contains(bodyStr, `"https://example.org/docs"`) || !strings.Contains(bodyStr, `"/patents/overview/"`) {
		t.Fatalf("[%s] external or other-garden href unexpectedly modified: %s", engine, bodyStr)
	}
	if !strings.Contains(bodyStr, sec28ID.String()) || strings.Contains(bodyStr, sec27.ContentID.String()) {
		t.Fatalf("[%s] core.section pin not rewritten to copied section %s: %s", engine, sec28ID, bodyStr)
	}

	// Verify copied menu: details -> details28ID, patents -> patentArt (untouched!), term -> copied childCat (new ID!), URL -> /spring-2028/details, external untouched!
	menu28, err := store.NavigationMenuInGarden(ctx, site, spring28.GardenID, "en", "primary")
	must(err)
	if len(menu28.Entries) != 5 {
		t.Fatalf("[%s] menu28 entries = %d, want 5", engine, len(menu28.Entries))
	}
	if menu28.Entries[0].ContentID == nil || *menu28.Entries[0].ContentID != details28ID {
		t.Fatalf("[%s] menu28[0] ContentID = %v, want details28=%s", engine, menu28.Entries[0].ContentID, details28ID)
	}
	if menu28.Entries[1].ContentID == nil || *menu28.Entries[1].ContentID != patentArt.ContentID {
		t.Fatalf("[%s] menu28[1] external-garden ContentID = %v, want untouched %s", engine, menu28.Entries[1].ContentID, patentArt.ContentID)
	}
	if menu28.Entries[2].TermID == nil || *menu28.Entries[2].TermID == childCat.ID {
		t.Fatalf("[%s] menu28[2] TermID = %v, want cloned term != %s", engine, menu28.Entries[2].TermID, childCat.ID)
	}
	if menu28.Entries[3].URL != "/spring-2028/details" || menu28.Entries[4].URL != "https://example.org/" {
		t.Fatalf("[%s] menu28 URLs = (%q, %q)", engine, menu28.Entries[3].URL, menu28.Entries[4].URL)
	}

	// Verify reading_settings homepage remapped to home28ID!
	rs28, err := store.ReadingSettings(ctx, site, spring28.GardenID)
	must(err)
	if rs28.Locales[0].ContentID == nil || *rs28.Locales[0].ContentID != home28ID || rs28.Locales[0].SiteTitle != "Spring Conference" {
		t.Fatalf("[%s] reading_settings28 = %+v, want homepage=%s", engine, rs28.Locales[0], home28ID)
	}

	// Verify page tree + site section copied with remapped group IDs!
	pt28, err := store.PageTreeForGarden(ctx, site, spring28.GardenID, uuid.Nil, uuid.Nil, "")
	must(err)
	if len(pt28.Nodes) != 2 || len(pt28.Sections) != 1 || pt28.Sections[0].Key != "hero-band" {
		t.Fatalf("[%s] pageTree28 nodes=%d sections=%+v", engine, len(pt28.Nodes), pt28.Sections)
	}
	if pt28.Sections[0].RootGroupID != home28Snap.TranslationGroupID {
		t.Fatalf("[%s] site section root = %s, want home28 group %s", engine, pt28.Sections[0].RootGroupID, home28Snap.TranslationGroupID)
	}

	// Verify option edition copied independently to Spring 2028!
	opt28, err := store.OptionEditionInGarden(ctx, site, spring28.GardenID, "campaign-banner", "en")
	must(err)
	if len(opt28.Values) != 1 || opt28.Values[0].Text == nil || *opt28.Values[0].Text != "Welcome Spring" {
		t.Fatalf("[%s] option28 values = %+v, want Welcome Spring", engine, opt28.Values)
	}
	// Editing Spring 2027's option edition MUST NOT affect Spring 2028!
	updated27 := "Changed 2027"
	_, err = store.SaveOptionEditionInGarden(ctx, site, spring27.GardenID, adminID, sessDigest, "campaign-banner", "en", 1, 1, []FieldValue{
		{ID: uuid.New(), FieldID: optHeadlineField, Kind: "text", State: "scalar", Text: &updated27},
	})
	must(err)
	opt28After, err := store.OptionEditionInGarden(ctx, site, spring28.GardenID, "campaign-banner", "en")
	must(err)
	if len(opt28After.Values) != 1 || opt28After.Values[0].Text == nil || *opt28After.Values[0].Text != "Welcome Spring" {
		t.Fatalf("[%s] editing source garden option leaked into copy: %+v", engine, opt28After.Values)
	}

	// Verify draft-only copy (PublishCopies=false): Spring 2029 starts all copied articles as drafts!
	copiedDrafts, err := store.CopyGarden(ctx, CopyGardenInput{
		SiteID: site, SourceGardenID: spring27.GardenID, ActorID: adminID,
		Key: "spring-2029", Name: "Spring 2029", Address: "spring-2029",
		SegmentsBeforeLanguage: 1, PublishCopies: false,
	})
	must(err)
	if copiedDrafts.ArticlesCopied != 4 || copiedDrafts.ArticlesPublished != 0 {
		t.Fatalf("[%s] draft-only copy = %+v, want 4 copied + 0 published", engine, copiedDrafts)
	}
	rs29, err := store.ReadingSettings(ctx, site, copiedDrafts.Garden.GardenID)
	must(err)
	if rs29.Locales[0].ContentID != nil && *rs29.Locales[0].ContentID != uuid.Nil {
		t.Fatalf("[%s] draft-only copy should not set unpublished homepage: %+v", engine, rs29.Locales[0])
	}
}
