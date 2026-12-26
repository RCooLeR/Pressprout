package storage

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

func TestPageTreeAncestry(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	ancestry := "/" + a.String() + "/" + b.String() + "/"
	if got := pageTreeAncestors(ancestry); len(got) != 2 || got[0] != a || got[1] != b {
		t.Fatalf("ancestors = %v", got)
	}
	if pageTreeDepth("/") != 0 || pageTreeDepth(ancestry) != 2 || len(pageTreeAncestors("/")) != 0 {
		t.Fatal("depth or top level ancestry is wrong")
	}
	sections := []sectionChainRow{
		{key: "outer", root: a, rootAncestry: "/", layout: "campaign", navigation: "menu", menuKey: "outer-nav"},
		{key: "inner", root: b, rootAncestry: "/" + a.String() + "/", tokenSet: "dark"},
	}
	leaf := SiteSectionPlacement{PageTree: true, GroupID: uuid.New(), Ancestry: ancestry}
	resolveSiteSection(&leaf, sections, "")
	if leaf.Key != "inner" || leaf.RootGroupID != b || leaf.Layout != "campaign" || leaf.TokenSet != "dark" || leaf.Navigation != "menu" || leaf.MenuKey != "outer-nav" {
		t.Fatalf("nested inheritance = %+v", leaf)
	}
	claimed := SiteSectionPlacement{}
	resolveSiteSection(&claimed, sections, "inner")
	if claimed.Key != "inner" || claimed.Layout != "campaign" || claimed.RootAncestry != "/"+a.String()+"/" {
		t.Fatalf("claimed type inheritance = %+v", claimed)
	}
	outside := SiteSectionPlacement{PageTree: true, GroupID: uuid.New(), Ancestry: "/"}
	resolveSiteSection(&outside, sections, "")
	if outside.Key != "" || outside.Layout != "" {
		t.Fatalf("a page outside every section inherited %+v", outside)
	}
	for _, in := range []SiteSectionSettings{
		{Layout: "Bad"}, {TokenSet: "a b"}, {Navigation: "menu"}, {Navigation: "tree", MenuKey: "nav"}, {Navigation: "sideways"},
		{TypeIDs: []uuid.UUID{a, a}}, {TypeIDs: []uuid.UUID{uuid.Nil}},
	} {
		if _, err := normalizeSiteSectionSettings(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("settings %+v returned %v", in, err)
		}
	}
}

func TestPageTreeContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	if _, err := store.SetModule(ctx, builtinmodules.Sections, true); err != nil {
		t.Fatal(err)
	}
	pageType, researcherType := uuid.New(), contractType
	for _, def := range []TypeDefinition{
		{SiteID: contractSite, TypeID: pageType, Namespace: "core", Key: "page", Label: "Page"},
		{SiteID: contractSite, TypeID: researcherType, Namespace: "contract", Key: "researcher", Label: "Researcher"},
	} {
		if err := store.ProvisionType(ctx, def); err != nil {
			t.Fatal(err)
		}
	}
	draft := func(typeID, group uuid.UUID, locale, title string) Snapshot {
		t.Helper()
		snapshot, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: typeID, TranslationGroupID: group,
			OwnerID: contractActor, EditorID: contractActor, Locale: locale, Title: title, Slug: "page", Body: []byte(`[]`)})
		if err != nil {
			t.Fatalf("draft %s: %v", title, err)
		}
		return snapshot
	}
	publish := func(item Snapshot, path string) {
		t.Helper()
		if _, err := store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: item.ContentID,
			ActorID: contractActor, ExpectedVersion: item.Version}, HostID: contractHost, Revision: item.Revision, Visibility: "public", Path: path}); err != nil {
			t.Fatalf("publish %s: %v", path, err)
		}
	}
	home := draft(pageType, uuid.Nil, "en", "Home")
	hcr := draft(pageType, uuid.Nil, "en", "Highly Cited Researchers")
	hcrUK := draft(pageType, hcr.TranslationGroupID, "uk", "Найцитованіші дослідники")
	method := draft(pageType, uuid.Nil, "en", "Methodology")
	faq := draft(pageType, uuid.Nil, "en", "Questions")
	about := draft(pageType, uuid.Nil, "en", "About")
	profile := draft(researcherType, uuid.Nil, "en", "Jane Doe")

	tree, err := store.PageTree(ctx, contractSite)
	if err != nil || tree.Version != 1 || len(tree.Nodes) != 0 || len(tree.Outside) != 5 {
		t.Fatalf("empty tree = %+v, %v", tree, err)
	}
	var after uuid.UUID
	for index := 0; index < 5; index += 2 {
		page, err := store.readPageTree(ctx, contractSite, after, uuid.Nil, "", 2)
		if err != nil || len(page.Outside) != min(2, 5-index) || page.Outside[0].GroupID != tree.Outside[index].GroupID ||
			page.OutsideTruncated != (index < 4) || (page.OutsideNext != "") != page.OutsideTruncated {
			t.Fatalf("outside page %d = %+v, %v", index, page, err)
		}
		if page.OutsideTruncated {
			after = uuid.MustParse(page.OutsideNext)
		}
	}
	uk, err := store.readPageTree(ctx, contractSite, uuid.Nil, uuid.Nil, "uk", 1)
	if err != nil || len(uk.Outside) != 1 || uk.OutsideTruncated || len(uk.Outside[0].Items) != 1 || uk.Outside[0].Items[0].ContentID != hcrUK.ContentID {
		t.Fatalf("language-scoped outside page = %+v, %v", uk, err)
	}
	version := tree.Version
	place := func(item Snapshot, parent uuid.UUID, position int) {
		t.Helper()
		next, err := store.PlacePageTreeNode(ctx, contractSite, item.TranslationGroupID, parent, position, version)
		if err != nil || next <= version {
			t.Fatalf("place %s: %d, %v", item.ContentID, next, err)
		}
		version = next
	}
	place(home, uuid.Nil, 0)
	place(hcr, uuid.Nil, 5)
	if _, err := store.PlacePageTreeNode(ctx, contractSite, method.TranslationGroupID, uuid.Nil, 0, version-1); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale tree version returned %v", err)
	}
	place(method, hcr.TranslationGroupID, 0)
	place(faq, hcr.TranslationGroupID, 0)
	place(hcr, home.TranslationGroupID, 0)
	for name, try := range map[string]func() error{
		"cycle": func() error {
			_, err := store.PlacePageTreeNode(ctx, contractSite, home.TranslationGroupID, method.TranslationGroupID, 0, version)
			return err
		},
		"parent outside": func() error {
			_, err := store.PlacePageTreeNode(ctx, contractSite, faq.TranslationGroupID, about.TranslationGroupID, 0, version)
			return err
		},
	} {
		if err := try(); !errors.Is(err, ErrPageTreePlacement) {
			t.Fatalf("%s returned %v", name, err)
		}
	}
	if _, err := store.PlacePageTreeNode(ctx, uuid.New(), home.TranslationGroupID, uuid.Nil, 0, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another site placed a group: %v", err)
	}
	tree, err = store.PageTree(ctx, contractSite)
	if err != nil || tree.Version != version || len(tree.Nodes) != 4 || len(tree.Outside) != 1 || tree.Outside[0].GroupID != about.TranslationGroupID {
		t.Fatalf("tree after moves = %+v, %v", tree, err)
	}
	want := []struct {
		group, parent uuid.UUID
		ordinal       int
	}{{home.TranslationGroupID, uuid.Nil, 0}, {hcr.TranslationGroupID, home.TranslationGroupID, 0},
		{faq.TranslationGroupID, hcr.TranslationGroupID, 0}, {method.TranslationGroupID, hcr.TranslationGroupID, 1}}
	for i, node := range tree.Nodes {
		if node.GroupID != want[i].group || node.ParentID != want[i].parent || node.Ordinal != want[i].ordinal {
			t.Fatalf("node %d = %+v", i, node)
		}
	}
	if items := tree.Nodes[1].Items; len(items) != 2 || items[0].Locale != "en" || items[1].Title != "Найцитованіші дослідники" || items[0].PublishedRevision != 0 {
		t.Fatalf("languages of the shared group = %+v", items)
	}

	// The outside type and language affect candidates, never the hierarchy.
	custom, err := store.PageTreeAfter(ctx, contractSite, uuid.Nil, researcherType, "")
	if err != nil || len(custom.Nodes) != len(tree.Nodes) || len(custom.Outside) != 1 || custom.Outside[0].GroupID != profile.TranslationGroupID {
		t.Fatalf("custom candidates = %+v, %v", custom, err)
	}
	hidden, err := store.readPageTree(ctx, contractSite, uuid.Nil, researcherType, "uk", 1)
	if err != nil || len(hidden.Outside) != 0 || hidden.OutsideNext != "" {
		t.Fatalf("unexpected candidates for uk = %+v, %v", hidden, err)
	}
	place(profile, hcr.TranslationGroupID, 2)
	custom, err = store.PageTreeAfter(ctx, contractSite, uuid.Nil, researcherType, "")
	if err != nil || len(custom.Outside) != 0 || len(custom.Nodes) != len(tree.Nodes)+1 || custom.Nodes[4].GroupID != profile.TranslationGroupID || custom.Nodes[4].ParentID != hcr.TranslationGroupID {
		t.Fatalf("custom placement = %+v, %v", custom, err)
	}
	version, err = store.RemovePageTreeNode(ctx, contractSite, profile.TranslationGroupID, version)
	if err != nil {
		t.Fatal(err)
	}

	// Depth: eight levels fit, a ninth does not, and a subtree cannot move
	// below a parent that would push it past the limit.
	chain := make([]Snapshot, MaxPageTreeDepth+1)
	for i := range chain {
		chain[i] = draft(pageType, uuid.Nil, "en", "Level")
	}
	parent := uuid.Nil
	for _, level := range chain[:MaxPageTreeDepth] {
		place(level, parent, 0)
		parent = level.TranslationGroupID
	}
	if _, err := store.PlacePageTreeNode(ctx, contractSite, chain[MaxPageTreeDepth].TranslationGroupID, parent, 0, version); !errors.Is(err, ErrPageTreePlacement) {
		t.Fatalf("ninth level returned %v", err)
	}
	if _, err := store.PlacePageTreeNode(ctx, contractSite, chain[0].TranslationGroupID, home.TranslationGroupID, 0, version); !errors.Is(err, ErrPageTreePlacement) {
		t.Fatalf("too deep subtree move returned %v", err)
	}

	// Site sections: one per root, keys unique, roots in the tree, member types
	// claimed once.
	hcrSection, next, err := store.CreateSiteSection(ctx, contractSite, contractActor, "hcr", hcr.TranslationGroupID, version,
		SiteSectionSettings{Layout: "campaign", Navigation: SiteSectionNavigationTree, TypeIDs: []uuid.UUID{researcherType}})
	if err != nil || next <= version || hcrSection.Version != next || len(hcrSection.TypeIDs) != 1 {
		t.Fatalf("create section = %+v, %d, %v", hcrSection, next, err)
	}
	version = next
	for name, check := range map[string]struct {
		key  string
		root uuid.UUID
		in   SiteSectionSettings
		want error
	}{
		"same root":    {"other", hcr.TranslationGroupID, SiteSectionSettings{}, ErrSiteSectionRootTaken},
		"same key":     {"hcr", method.TranslationGroupID, SiteSectionSettings{}, ErrConflict},
		"outside root": {"about", about.TranslationGroupID, SiteSectionSettings{}, ErrPageTreePlacement},
		"page type":    {"pages", method.TranslationGroupID, SiteSectionSettings{TypeIDs: []uuid.UUID{pageType}}, ErrInvalid},
		"claimed type": {"methods", method.TranslationGroupID, SiteSectionSettings{TypeIDs: []uuid.UUID{researcherType}}, ErrConflict},
	} {
		if _, _, err := store.CreateSiteSection(ctx, contractSite, contractActor, check.key, check.root, version, check.in); !errors.Is(err, check.want) {
			t.Fatalf("%s returned %v", name, err)
		}
	}
	methods, next, err := store.CreateSiteSection(ctx, contractSite, contractActor, "methods", method.TranslationGroupID, version, SiteSectionSettings{TokenSet: "dark"})
	if err != nil {
		t.Fatal(err)
	}
	version = next
	if _, _, err := store.UpdateSiteSection(ctx, contractSite, contractActor, "hcr", hcrSection.Version+1, version, SiteSectionSettings{}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale section version returned %v", err)
	}
	if _, err := store.RemovePageTreeNode(ctx, contractSite, hcr.TranslationGroupID, version); !errors.Is(err, ErrSiteSectionRoot) {
		t.Fatalf("removing a section root returned %v", err)
	}

	// Public pages read their tree neighbourhood and inherited section values
	// in the gate's snapshot.
	publish(home, "/home")
	publish(hcr, "/hcr")
	publish(hcrUK, "/uk/hcr")
	publish(method, "/hcr/method")
	publish(faq, "/hcr/faq")
	publish(about, "/about")
	publish(profile, "/researchers/jane")
	read := func(path string) (PublicRenderGate, PublicPage) {
		t.Helper()
		gate, page, err := store.ReadPublicRender(ctx, contractSite, contractHost, path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		return gate, page
	}
	gate, page := read("/hcr/method")
	if s := gate.Section; s.Key != "methods" || s.Layout != "campaign" || s.TokenSet != "dark" || s.Navigation != SiteSectionNavigationTree || s.TreeGeneration != version {
		t.Fatalf("nested section placement = %+v", s)
	}
	if page.PageTree == nil || len(page.PageTree.Ancestors) != 2 || page.PageTree.Ancestors[0].Title != "Home" || len(page.PageTree.Siblings) != 2 ||
		page.PageTree.Siblings[1].Title != "Methodology" || !page.PageTree.Siblings[1].Current || page.PageTree.Siblings[0].Current ||
		!page.PageTree.Ancestors[1].Active || page.PageTree.Ancestors[1].URL != "/hcr/" {
		t.Fatalf("tree neighbourhood = %+v", page.PageTree)
	}
	if page.SiteSection == nil || page.SiteSection.Title != "Methodology" || page.SiteSection.URL != "/hcr/method/" || len(page.SiteSection.Pages) != 0 {
		t.Fatalf("nested section view = %+v", page.SiteSection)
	}
	faqGate, page := read("/hcr/faq")
	if page.SiteSection == nil || page.SiteSection.Key != "hcr" || page.SiteSection.Title != "Highly Cited Researchers" || len(page.SiteSection.Pages) != 2 ||
		len(page.SiteSection.Menu) != 2 || page.SiteSection.Menu[1].URL != "/hcr/method/" || !page.SiteSection.Pages[0].Current {
		t.Fatalf("section pages and tree menu = %+v", page.SiteSection)
	}
	gate, page = read("/researchers/jane")
	if gate.Section.Key != "hcr" || gate.Section.PageTree || page.PageTree != nil || page.SiteSection == nil || page.SiteSection.URL != "/hcr/" {
		t.Fatalf("claimed type placement = %+v, %+v", gate.Section, page.SiteSection)
	}
	gate, page = read("/uk/hcr")
	if gate.Section.Key != "hcr" || page.SiteSection.Title != "Найцитованіші дослідники" || len(page.SiteSection.Pages) != 0 || len(page.PageTree.Ancestors) != 0 {
		t.Fatalf("language of the shared tree = %+v, %+v", page.SiteSection, page.PageTree)
	}
	gate, page = read("/about")
	if gate.Section.Reads() || page.PageTree != nil || page.SiteSection != nil || gate.Section.TreeGeneration != 0 {
		t.Fatalf("a page outside the tree read it: %+v", gate.Section)
	}

	// With site sections off the tree stays, sections are ignored and kept.
	if _, err := store.SetModule(ctx, builtinmodules.Sections, false); err != nil {
		t.Fatal(err)
	}
	gate, page = read("/hcr/faq")
	if gate.Section.Key != "" || gate.Section.Layout != "" || page.SiteSection != nil || page.PageTree == nil || page.Modules.On(builtinmodules.Sections) || gate.Section.TreeGeneration == 0 {
		t.Fatalf("sections off = %+v, %+v", gate.Section, page.SiteSection)
	}
	if gate, _ = read("/researchers/jane"); gate.Section.Reads() {
		t.Fatalf("a claimed type read sections while they are off: %+v", gate.Section)
	}
	if _, _, view, err := store.PageTreeContext(ctx, contractSite, contractHost, faq.ContentID); err != nil || view != nil {
		t.Fatalf("a preview resolved a section while they are off: %+v, %v", view, err)
	}
	if _, err := store.SetModule(ctx, builtinmodules.Sections, true); err != nil {
		t.Fatal(err)
	}

	// A move and a section's menu reach the gate.
	place(faq, hcr.TranslationGroupID, 1)
	if gate, _ = read("/hcr/faq"); gate.Section.TreeGeneration == faqGate.Section.TreeGeneration {
		t.Fatal("a tree move kept the cached page's tree generation")
	}
	if _, err := store.SaveNavigationMenu(ctx, contractSite, contractActor, "en", "hcr-nav", 0, []NavigationEntry{{Label: "Custom", URL: "/hcr"}}); err != nil {
		t.Fatal(err)
	}
	if hcrSection, version, err = store.UpdateSiteSection(ctx, contractSite, contractActor, "hcr", hcrSection.Version, version,
		SiteSectionSettings{Layout: "campaign", Navigation: SiteSectionNavigationMenu, MenuKey: "hcr-nav", TypeIDs: []uuid.UUID{researcherType}}); err != nil || hcrSection.Version != version {
		t.Fatalf("update section = %+v, %v", hcrSection, err)
	}
	gate, page = read("/hcr/faq")
	if gate.Section.MenuGeneration == 0 || len(page.SiteSection.Menu) != 1 || page.SiteSection.Menu[0].Label != "Custom" || page.SiteSection.Pages[1].Title != "Questions" {
		t.Fatalf("section menu = %+v, %+v", gate.Section, page.SiteSection)
	}

	if _, _, err := store.UpdateSiteSection(ctx, contractSite, contractActor, "methods", methods.Version, version-1, SiteSectionSettings{}); !errors.Is(err, ErrSectionTreeChanged) {
		t.Fatalf("stale inherited settings: %v", err)
	}

	// The nested section inherits the key, but each language supplies its own links.
	publish(draft(pageType, method.TranslationGroupID, "fr", "Sommaire"), "/fr/methode")
	if _, err := store.SaveNavigationMenu(ctx, contractSite, contractActor, "fr", "sommaire", 0, []NavigationEntry{{Label: "Sommaire", URL: "/fr/methode"}}); err != nil {
		t.Fatal(err)
	}
	if _, version, err = store.UpdateSiteSection(ctx, contractSite, contractActor, "hcr", hcrSection.Version, version,
		SiteSectionSettings{Navigation: SiteSectionNavigationMenu, MenuKey: "sommaire"}); err != nil {
		t.Fatal(err)
	}
	_, page = read("/fr/methode")
	if page.SiteSection == nil || page.SiteSection.Key != "methods" || len(page.SiteSection.Menu) != 1 || page.SiteSection.Menu[0].Label != "Sommaire" {
		t.Fatalf("inherited French menu = %+v", page.SiteSection)
	}
	_, page = read("/hcr/method")
	if page.SiteSection == nil || len(page.SiteSection.Menu) != 0 {
		t.Fatalf("missing English menu = %+v", page.SiteSection)
	}

	// Removing a page lifts its children into its place; deleting a section
	// keeps its pages; purging a group's last language detaches it.
	if version, err = store.DeleteSiteSection(ctx, contractSite, "methods", methods.Version); err != nil {
		t.Fatal(err)
	}
	replacement, version, err := store.CreateSiteSection(ctx, contractSite, contractActor, "methods", faq.TranslationGroupID, version, SiteSectionSettings{TokenSet: "light"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.UpdateSiteSection(ctx, contractSite, contractActor, "methods", methods.Version, version, SiteSectionSettings{}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale replacement edit: %v", err)
	}
	if _, err := store.DeleteSiteSection(ctx, contractSite, "methods", methods.Version); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale replacement delete: %v", err)
	}
	current, err := store.SiteSection(ctx, contractSite, "methods")
	if err != nil || current.TokenSet != "light" || current.RootGroupID != faq.TranslationGroupID {
		t.Fatalf("replacement lost: %+v, %v", current, err)
	}
	if version, err = store.DeleteSiteSection(ctx, contractSite, "methods", replacement.Version); err != nil {
		t.Fatal(err)
	}
	place(chain[MaxPageTreeDepth], method.TranslationGroupID, 0)
	if version, err = store.RemovePageTreeNode(ctx, contractSite, method.TranslationGroupID, version); err != nil {
		t.Fatal(err)
	}
	tree, err = store.PageTree(ctx, contractSite)
	if err != nil {
		t.Fatal(err)
	}
	positions := map[uuid.UUID]PageTreeNode{}
	for _, node := range tree.Nodes {
		positions[node.GroupID] = node
	}
	if lifted := positions[chain[MaxPageTreeDepth].TranslationGroupID]; lifted.ParentID != hcr.TranslationGroupID || lifted.Ordinal != 0 ||
		positions[faq.TranslationGroupID].Ordinal != 1 || len(tree.Sections) != 1 {
		t.Fatalf("lifted child = %+v, faq = %+v", lifted, positions[faq.TranslationGroupID])
	}
	status, err := store.Trash(ctx, PublicationChange{SiteID: contractSite, ContentID: chain[MaxPageTreeDepth].ContentID, ActorID: contractActor, ExpectedVersion: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.PurgeTrashedContent(ctx, PurgeContentInput{SiteID: contractSite, ContentID: chain[MaxPageTreeDepth].ContentID,
		ActorID: contractActor, ExpectedVersion: status.Version}); err != nil {
		t.Fatal(err)
	}
	if tree, err = store.PageTree(ctx, contractSite); err != nil || tree.Version <= version {
		t.Fatalf("purge kept the tree version: %+v, %v", tree.Version, err)
	}
	for _, node := range tree.Nodes {
		if node.GroupID == chain[MaxPageTreeDepth].TranslationGroupID {
			t.Fatal("a purged group stayed in the tree")
		}
	}

	// Removing or purging a top-level page lifts its children to the root and
	// rewrites deeper descendants' ancestry in the same transaction.
	ancestryOf := func(group uuid.UUID) string {
		t.Helper()
		var got string
		if err := store.db.QueryRowContext(ctx, store.bind(`SELECT ancestry FROM page_tree WHERE site_id=? AND translation_group_id=?`),
			store.id(contractSite), store.id(group)).Scan(&got); err != nil {
			t.Fatalf("read ancestry for %s: %v", group, err)
		}
		return got
	}
	version = tree.Version
	for _, viaPurge := range []bool{false, true} {
		top := draft(pageType, uuid.Nil, "en", "Top root")
		childA := draft(pageType, uuid.Nil, "en", "Child A")
		childB := draft(pageType, uuid.Nil, "en", "Child B")
		grand := draft(pageType, uuid.Nil, "en", "Grandchild")
		place(top, uuid.Nil, 0)
		place(childA, top.TranslationGroupID, 0)
		place(childB, top.TranslationGroupID, 1)
		place(grand, childA.TranslationGroupID, 0)
		if viaPurge {
			trashed, err := store.Trash(ctx, PublicationChange{SiteID: contractSite, ContentID: top.ContentID, ActorID: contractActor, ExpectedVersion: top.Version})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.PurgeTrashedContent(ctx, PurgeContentInput{SiteID: contractSite, ContentID: top.ContentID, ActorID: contractActor, ExpectedVersion: trashed.Version}); err != nil {
				t.Fatal(err)
			}
			tree, err = store.PageTree(ctx, contractSite)
			if err != nil {
				t.Fatal(err)
			}
			version = tree.Version
		} else {
			version, err = store.RemovePageTreeNode(ctx, contractSite, top.TranslationGroupID, version)
			if err != nil {
				t.Fatal(err)
			}
			tree, err = store.PageTree(ctx, contractSite)
			if err != nil {
				t.Fatal(err)
			}
		}
		byGroup := map[uuid.UUID]PageTreeNode{}
		for _, n := range tree.Nodes {
			byGroup[n.GroupID] = n
		}
		if _, still := byGroup[top.TranslationGroupID]; still {
			t.Fatalf("viaPurge=%t: removed top node stayed in tree", viaPurge)
		}
		a, b, g := byGroup[childA.TranslationGroupID], byGroup[childB.TranslationGroupID], byGroup[grand.TranslationGroupID]
		if a.ParentID != uuid.Nil || a.Ordinal != 0 || b.ParentID != uuid.Nil || b.Ordinal != 1 || g.ParentID != childA.TranslationGroupID || g.Ordinal != 0 {
			t.Fatalf("viaPurge=%t: lifted hierarchy = a:%+v b:%+v g:%+v", viaPurge, a, b, g)
		}
		if gotA, gotB, gotG := ancestryOf(childA.TranslationGroupID), ancestryOf(childB.TranslationGroupID), ancestryOf(grand.TranslationGroupID); gotA != "/" || gotB != "/" || gotG != "/"+childA.TranslationGroupID.String()+"/" {
			t.Fatalf("viaPurge=%t: ancestries = %q, %q, %q", viaPurge, gotA, gotB, gotG)
		}
	}
}

// TestPageTreeMigrationContract checks that each downgrade of schemas 318–320
// refuses while its table holds rows and that the upgrades apply again.
func TestPageTreeMigrationContract(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	if _, err := store.SetModule(ctx, builtinmodules.Sections, true); err != nil {
		t.Fatal(err)
	}
	source, err := newCoreMigrationSource(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	run := func(version uint, read func(uint) (io.ReadCloser, string, error)) error {
		t.Helper()
		body, _, err := read(version)
		if err != nil {
			t.Fatal(err)
		}
		defer body.Close()
		statement, err := io.ReadAll(body)
		if err != nil {
			t.Fatal(err)
		}
		if engine != PostgreSQL && strings.HasPrefix(strings.TrimSpace(string(statement)), "-- ") {
			return (mysqlMigrationDriver{db: store.db, ctx: ctx}).Run(strings.NewReader(string(statement)))
		}
		_, err = store.db.ExecContext(ctx, string(statement))
		return err
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	pageType := uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: pageType, Namespace: "core", Key: "page", Label: "Page"}))
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "entry", Label: "Entry"}))
	page, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: pageType, OwnerID: contractActor, EditorID: contractActor,
		Locale: "en", Title: "Root", Slug: "root", Body: []byte(`[]`)})
	must(err)
	_, err = store.PlacePageTreeNode(ctx, contractSite, page.TranslationGroupID, uuid.Nil, 0, 1)
	must(err)
	_, _, err = store.CreateSiteSection(ctx, contractSite, contractActor, "root", page.TranslationGroupID, 2, SiteSectionSettings{TypeIDs: []uuid.UUID{contractType}})
	must(err)
	for _, step := range []struct {
		version uint
		table   string
	}{{320, "site_section_types"}, {319, "site_sections"}, {318, "page_tree"}} {
		if err := run(step.version, source.ReadDown); err == nil {
			t.Fatalf("downgraded below schema %d while %s holds rows", step.version, step.table)
		}
		_, err := store.db.ExecContext(ctx, "DELETE FROM "+step.table)
		must(err)
		must(run(step.version, source.ReadDown))
	}
	for _, version := range []uint{318, 319, 320, 406, 407, 408, 409, 458, 459, 460, 461, 462, 463, 464} {
		must(run(version, source.ReadUp))
	}
	version, err := store.PageTreeVersion(ctx, contractSite)
	must(err)
	if _, err := store.PlacePageTreeNode(ctx, contractSite, page.TranslationGroupID, uuid.Nil, 0, version); err != nil {
		t.Fatalf("the tree after upgrading again: %v", err)
	}
}
