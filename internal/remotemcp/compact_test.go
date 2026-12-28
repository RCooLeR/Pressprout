package remotemcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/contentservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestCompactArticles(t *testing.T) {
	garden, other := uuid.New(), uuid.New()
	item := func(garden uuid.UUID, locale, path, public string, published int64, visibility string) storage.EditorialItem {
		status := storage.ContentStatus{ContentID: uuid.New(), TypeID: uuid.New(), GardenID: garden, Locale: locale, Version: 4, DraftRevision: 3, PublicURL: public}
		if path != "" {
			status.Path, status.PublishedRevision, status.Visibility = &path, &published, &visibility
		}
		return storage.EditorialItem{ContentStatus: status, TypeKey: "page", Title: "Title"}
	}
	page := compactArticles(contentservice.ListResult{Keyset: &contentservice.KeysetPage{Items: []storage.EditorialItem{
		item(garden, "en", "/a", "https://x.example/north/a/", 3, "public"),
		item(garden, "en", "/b", "https://x.example/north/b", 2, "public"),
		item(garden, "zh-Hant-TW", "/zh-Hant-TW/a", "https://x.example/north/zh/a/", 3, "public"),
		item(other, "en", "/", "https://x.example/", 3, "private"),
		item(other, "en", "", "", 0, ""),
		item(garden, "en", "/closed", "", 3, "public"),
	}}}, true)
	if page.PublicURLs[garden] != "https://x.example/north" || page.PublicURLs[other] != "https://x.example" {
		t.Fatalf("public addresses: %v", page.PublicURLs)
	}
	states, urls := []string{}, []string{}
	for _, row := range page.Items {
		states, urls = append(states, row.State), append(urls, row.PublicURL)
	}
	if got := strings.Join(states, "|"); got != "|published, newer draft||private|draft|published, but no visitor can open it" {
		t.Errorf("states: %s", got)
	}
	if got := strings.Join(urls, "|"); got != "||https://x.example/north/zh/a/|||" {
		t.Errorf("addresses of their own: %s", got)
	}
}

func TestLiftCommon(t *testing.T) {
	body := `{"items":[{"id":1,"garden":"g","n":1.50,"on":true},{"id":2,"garden":"g","n":1.5,"on":true},{"id":3,"garden":"g","n":1.50,"on":true}],"next":"x"}`
	lifted, ok := liftCommon([]byte(body))
	want := `{"every_item":{"garden":"g","on":true},"items":[{"id":1,"n":1.50},{"id":2,"n":1.5},{"id":3,"n":1.50}],"next":"x"}`
	if !ok || string(lifted) != want {
		t.Fatalf("lifted %v\n%s\nwant\n%s", ok, lifted, want)
	}
	for _, same := range []string{`{"items":[]}`, `{"items":[{"a":1},{"a":1}]}`, `{"items":[{"a":1},{"a":2},{"a":3}]}`, `{"items":[{"a":1},{"a":1},{"a":1}]}`,
		`{"items":[1,2,3]}`, `{"items":[{"a":1},{"b":1},{"a":1}]}`, `[1]`, `{"every_item":{},"items":[{"a":1,"b":1},{"a":1,"b":2},{"a":1,"b":3}]}`} {
		if got, ok := liftCommon([]byte(same)); ok {
			t.Errorf("%s became %s", same, got)
		}
	}
	if !json.Valid(lifted) {
		t.Fatal("the shortened list is not JSON")
	}
}

func TestCompactTree(t *testing.T) {
	id := func(n byte) uuid.UUID { return uuid.UUID{15: n} }
	node := func(group, parent byte, title, path string, locales ...string) storage.PageTreeNode {
		row := storage.PageTreeNode{GroupID: id(group), ParentID: id(parent)}
		for _, locale := range locales {
			item := storage.PageTreeItem{Locale: locale, Title: title + " " + locale, Path: path}
			if path != "" {
				item.PublishedRevision = 2
			}
			row.Items = append(row.Items, item)
		}
		return row
	}
	tree := storage.PageTree{Version: 7, Nodes: []storage.PageTreeNode{
		node(1, 0, "Home", "/", "en", "ja"), node(2, 1, "About", "/about", "en"), node(3, 2, "Team", "", "en"), node(4, 99, "Orphan", "/orphan", "en"),
	}, Outside: []storage.PageTreeNode{node(5, 0, "Loose", "/loose", "en")}}
	short, ok := compactTree(tree, uuid.Nil)
	want := "Home en / en,ja " + id(1).String() + "\n About en /about en " + id(2).String() + "\n  Team en en " + id(3).String() + " draft\nOrphan en /orphan en " + id(4).String()
	if !ok || short.Nodes != want || short.Outside != "Loose en /loose en "+id(5).String() || short.Version != 7 {
		t.Fatalf("tree %v\n%s\nwant\n%s\noutside %s", ok, short.Nodes, want, short.Outside)
	}
	if branch, ok := compactTree(tree, id(2)); !ok || !strings.HasPrefix(branch.Nodes, "Team") {
		t.Errorf("branch: %v %q", ok, branch.Nodes)
	}
	if _, ok := compactTree(tree, id(77)); ok {
		t.Error("an unknown branch was read")
	}
	for i := range maxOpenTreeNodes {
		tree.Nodes = append(tree.Nodes, storage.PageTreeNode{GroupID: uuid.UUID{0: 1, 15: byte(i)}, ParentID: id(3), Items: []storage.PageTreeItem{{Locale: "en", Title: "Deep"}}})
	}
	large, _ := compactTree(tree, uuid.Nil)
	if strings.Contains(large.Nodes, "Team") || !strings.Contains(large.Nodes, id(2).String()+" +121") {
		t.Errorf("a large tree is closed below two levels:\n%.400s", large.Nodes)
	}
}
