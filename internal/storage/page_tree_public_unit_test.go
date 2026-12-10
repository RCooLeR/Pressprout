package storage

import (
	"fmt"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

func TestFilterPageTreeByLocale(t *testing.T) {
	enID := uuid.New()
	frID := uuid.New()
	enOnlyGroup := uuid.New()
	sharedGroup := uuid.New()

	tree := PageTree{
		Version: 7,
		Nodes: []PageTreeNode{
			{
				GroupID: sharedGroup,
				Items: []PageTreeItem{
					{ContentID: enID, Locale: "en", Title: "Secret English Draft", DraftRevision: 3, Scheduled: true},
					{ContentID: frID, Locale: "fr", Title: "Brouillon Francais", DraftRevision: 2},
				},
			},
			{
				GroupID: enOnlyGroup,
				Items: []PageTreeItem{
					{ContentID: uuid.New(), Locale: "en", Title: "Unpublished EN Only", Trashed: true},
				},
			},
		},
		Outside: []PageTreeNode{
			{
				GroupID: uuid.New(),
				Items: []PageTreeItem{
					{ContentID: uuid.New(), Locale: "en", Title: "Outside EN Draft"},
				},
			},
			{
				GroupID: uuid.New(),
				Items: []PageTreeItem{
					{ContentID: uuid.New(), Locale: "fr", Title: "Outside FR Draft"},
				},
			},
		},
	}

	// Site-wide grant (empty locale) sees everything.
	unrestricted := FilterPageTreeByLocale(tree, "")
	if len(unrestricted.Nodes[0].Items) != 2 || len(unrestricted.Outside) != 2 {
		t.Fatalf("site-wide tree should remain unfiltered: %+v", unrestricted)
	}

	// French-restricted reader keeps the shared tree structure but never sees English draft metadata.
	frOnly := FilterPageTreeByLocale(tree, "fr")
	if len(frOnly.Nodes) != 2 {
		t.Fatalf("shared hierarchy should preserve both tree nodes, got %d", len(frOnly.Nodes))
	}
	if len(frOnly.Nodes[0].Items) != 1 || frOnly.Nodes[0].Items[0].Locale != "fr" || frOnly.Nodes[0].Items[0].Title != "Brouillon Francais" {
		t.Fatalf("unexpected shared node items for fr reader: %+v", frOnly.Nodes[0].Items)
	}
	if len(frOnly.Nodes[1].Items) != 0 {
		t.Fatalf("en-only node leaked items to fr reader: %+v", frOnly.Nodes[1].Items)
	}
	if len(frOnly.Outside) != 1 || len(frOnly.Outside[0].Items) != 1 || frOnly.Outside[0].Items[0].Locale != "fr" {
		t.Fatalf("outside nodes leaked non-fr drafts: %+v", frOnly.Outside)
	}
}

func buildSyntheticSectionRows(n int) (map[uuid.UUID]publicTreeRow, SiteSectionPlacement) {
	root := uuid.New()
	placement := SiteSectionPlacement{RootGroupID: root, RootAncestry: "/"}
	rows := make(map[uuid.UUID]publicTreeRow, n)
	rows[root] = publicTreeRow{group: root, ancestry: "/", ordinal: 0, title: "Root", url: "/root"}

	// Create a mix of published ancestors and unpublished intermediate gaps.
	unpublishedGap := uuid.New()
	gapAncestry := "/" + root.String() + "/" + unpublishedGap.String() + "/"
	parentAncestries := []string{"/" + root.String() + "/", gapAncestry}
	for i := 1; i < n; i++ {
		id := uuid.New()
		anc := parentAncestries[i%len(parentAncestries)]
		rows[id] = publicTreeRow{
			group:    id,
			ancestry: anc,
			ordinal:  i,
			title:    fmt.Sprintf("Page %d", i),
			url:      fmt.Sprintf("/root/page-%d", i),
		}
		if len(parentAncestries) < 64 {
			parentAncestries = append(parentAncestries, anc+id.String()+"/")
		}
	}
	return rows, placement
}

func TestSectionPagesLinearHandlesUnpublishedIntermediateAncestors(t *testing.T) {
	root := uuid.New()
	hiddenParent := uuid.New()
	visibleChild := uuid.New()
	visibleGrandchild := uuid.New()

	rows := map[uuid.UUID]publicTreeRow{
		root: {group: root, ancestry: "/", ordinal: 0, title: "Docs", url: "/docs"},
		visibleChild: {
			group:    visibleChild,
			ancestry: "/" + root.String() + "/" + hiddenParent.String() + "/",
			ordinal:  1,
			title:    "Guide",
			url:      "/docs/guide",
		},
		visibleGrandchild: {
			group:    visibleGrandchild,
			ancestry: "/" + root.String() + "/" + hiddenParent.String() + "/" + visibleChild.String() + "/",
			ordinal:  0,
			title:    "Intro",
			url:      "/docs/guide/intro",
		},
	}
	placement := SiteSectionPlacement{RootGroupID: root, RootAncestry: "/"}
	links := sectionPages(rows, placement, func(r publicTreeRow) content.PageTreeLink {
		return content.PageTreeLink{Title: r.title, URL: r.url}
	})
	if len(links) != 1 || links[0].Title != "Guide" || len(links[0].Children) != 1 || links[0].Children[0].Title != "Intro" {
		t.Fatalf("unexpected sectionPages output: %+v", links)
	}
}

func BenchmarkSectionPages(b *testing.B) {
	for _, size := range []int{100, 1000, 2000} {
		rows, placement := buildSyntheticSectionRows(size)
		link := func(r publicTreeRow) content.PageTreeLink {
			return content.PageTreeLink{Title: r.title, URL: r.url}
		}
		b.Run(fmt.Sprintf("nodes_%d", size), func(b *testing.B) {
			b.ResetTimer()
			for range b.N {
				_ = sectionPages(rows, placement, link)
			}
		})
	}
}
