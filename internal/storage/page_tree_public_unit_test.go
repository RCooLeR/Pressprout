package storage

import (
	"testing"

	"github.com/google/uuid"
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
