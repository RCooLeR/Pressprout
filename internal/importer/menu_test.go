package importer

import (
	"fmt"
	"html"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func menuWXR(items ...string) *strings.Reader {
	return strings.NewReader(`<rss xmlns:wp="http://wordpress.org/export/1.2/"><channel><wp:wxr_version>1.2</wp:wxr_version>` +
		strings.Join(items, "") + `</channel></rss>`)
}

func TestWordPressMenuPlainLabels(t *testing.T) {
	for source, want := range map[string]string{
		"Research &amp; development": "Research & development",
		"2 < 5":                      "2 < 5",
		"Use &lt;main&gt;":           "Use <main>",
		"Questions &#38; answers":    "Questions & answers",
	} {
		got, err := wordPressMenuLabel(source)
		if err != nil || got != want {
			t.Errorf("menu label %q became %q, want %q: %v", source, got, want, err)
		}
	}
	for _, source := range []string{"Read <em>more</em>", "Read <em", strings.Repeat("а", 161)} {
		if _, err := wordPressMenuLabel(source); err == nil {
			t.Errorf("accepted unrepresentable menu label %q", source)
		}
	}
}

func menuMeta(key, value string) string {
	return `<wp:postmeta><wp:meta_key>` + html.EscapeString(key) +
		`</wp:meta_key><wp:meta_value>` + html.EscapeString(value) + `</wp:meta_value></wp:postmeta>`
}

func wxrMenuItem(id, parent int, order, menu, title, kind, object, objectID, link string) string {
	return fmt.Sprintf(`<item><title>%s</title><wp:post_id>%d</wp:post_id><wp:post_type>nav_menu_item</wp:post_type>
		<wp:status>publish</wp:status><wp:menu_order>%s</wp:menu_order><category domain="nav_menu" nicename="%s">Menu</category>%s</item>`,
		html.EscapeString(title), id, order, menu,
		menuMeta("_menu_item_type", kind)+menuMeta("_menu_item_menu_item_parent", fmt.Sprint(parent))+
			menuMeta("_menu_item_object", object)+menuMeta("_menu_item_object_id", objectID)+menuMeta("_menu_item_url", link)+
			menuMeta("_menu_item_classes", `a:1:{i:0;s:0:"";}`))
}

func TestCompileWordPressMenuOrderLocaleAndStableIdentity(t *testing.T) {
	site := uuid.New()
	mapping := Mapping{SourceKey: "fixture", Types: map[string]TypeMapping{"page": {TypeID: uuid.New(), Locale: "en"}},
		Items: map[string]ItemMapping{"7": {Locale: "uk-UA"}}}
	const target = `<item><title>Маршрут</title><wp:post_id>7</wp:post_id><wp:post_type>page</wp:post_type><wp:status>publish</wp:status>
		<link>https://old.example/guide</link></item>`
	items := menuWXR(
		target,
		wxrMenuItem(30, 0, "10", "primary", "Last", "custom", "custom", "30", "/last"),
		wxrMenuItem(21, 20, "5", "primary", "", "post_type", "page", "7", ""),
		wxrMenuItem(20, 0, "2", "primary", "External", "custom", "custom", "20", "https://example.test/guide"),
		wxrMenuItem(19, 0, "2", "primary", "First", "custom", "custom", "19", "/first"),
		wxrMenuItem(31, 0, "-1", "primary", "Early", "custom", "custom", "31", "/early"),
		wxrMenuItem(40, 0, "1", "other", "Not selected", "taxonomy", "category", "1", ""),
	)
	got, err := CompileWordPressMenu(t.Context(), items, mapping, site, "uk-ua", "primary")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || got[0].URL != "/early" || got[1].URL != "/first" || got[2].URL != "https://example.test/guide" || got[3].URL != "/last" || len(got[2].Children) != 1 {
		t.Fatalf("menu order or nesting differs: %+v", got)
	}
	child := got[2].Children[0]
	if child.Label != "Маршрут" || child.ContentID == nil || *child.ContentID != storage.WordPressContentID(site, mapping.SourceKey, 7) || child.URL != "" {
		t.Fatalf("post-type link did not retain only stable target and fallback label: %+v", child)
	}
}

func TestCompileWordPressMenuRejectsUnsupportedAndIncompleteGraphs(t *testing.T) {
	custom := func(id, parent int) string {
		return wxrMenuItem(id, parent, "2", "primary", "Link", "custom", "custom", fmt.Sprint(id), "/safe")
	}
	current := custom(10, 0)
	post := wxrMenuItem(10, 0, "1", "primary", "Guide", "post_type", "page", "7", "")
	const target = `<item><title>Guide</title><wp:post_id>7</wp:post_id><wp:post_type>page</wp:post_type><wp:status>publish</wp:status></item>`
	inject := func(xml string, suffix string) string { return strings.Replace(xml, "</item>", suffix+"</item>", 1) }
	site := uuid.New()
	mapping := Mapping{SourceKey: "fixture", Types: map[string]TypeMapping{"page": {TypeID: uuid.New(), Locale: "en"}}}
	for _, tt := range []struct {
		name, want string
		items      []string
	}{
		{"missing menu", "no exported items", []string{target}},
		{"malformed order", "invalid menu order", []string{strings.Replace(current, ">2</wp:menu_order>", ">2.1</wp:menu_order>", 1)}},
		{"protected menu item", "unprotected", []string{inject(current, `<wp:post_password>secret</wp:post_password>`)}},
		{"draft menu item", "unprotected", []string{strings.Replace(current, ">publish</wp:status>", ">draft</wp:status>", 1)}},
		{"metadata duplicate", "duplicate menu item metadata", []string{inject(current, menuMeta("_menu_item_url", "/other"))}},
		{"metadata unknown", "unrecognized link metadata", []string{inject(current, menuMeta("_custom_icon", "icon"))}},
		{"named frame", "unsupported browsing context", []string{inject(current, menuMeta("_menu_item_target", "workspace"))}},
		{"invalid link relation", "link attributes", []string{inject(current, menuMeta("_menu_item_xfn", "friend,\"met\""))}},
		{"link classes", "unsupported CSS classes", []string{strings.Replace(current, "s:0:", "s:1:", 1)}},
		{"unsafe URL", "portable URL", []string{strings.Replace(current, "/safe", "javascript:alert(1)", 1)}},
		{"missing taxonomy target", "taxonomy target 7", []string{wxrMenuItem(10, 0, "2", "primary", "Tag", "taxonomy", "post_tag", "7", "")}},
		{"orphan", "orphaned", []string{custom(10, 999)}},
		{"cycle", "parent cycle", []string{custom(10, 11), custom(11, 10)}},
		{"depth", "depth limit", []string{custom(10, 0), custom(11, 10), custom(12, 11), custom(13, 12), custom(14, 13)}},
		{"duplicate identity", "duplicate identity", []string{current, current}},
		{"membership", "ambiguous menu membership", []string{inject(current, `<category domain="nav_menu" nicename="other">Other</category>`)}},
		{"missing target", "absent WXR target", []string{post}},
		{"inaccessible target", "inaccessible", []string{post, strings.Replace(target, ">publish</wp:status>", ">private</wp:status>", 1)}},
		{"mismatched type", "mismatched post-type", []string{strings.Replace(post, ">page</wp:meta_value>", ">post</wp:meta_value>", 1), target}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := CompileWordPressMenu(t.Context(), menuWXR(tt.items...), mapping, site, "en", "primary")
			if got != nil || err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %+v (%v), want failure %q", got, err, tt.want)
			}
		})
	}
	if _, err := CompileWordPressMenu(t.Context(), menuWXR(post, target), mapping, site, "uk", "primary"); err == nil {
		t.Fatal("cross-locale target was accepted")
	}
	tooMany := make([]string, storage.MaxNavigationEntries+1)
	for i := range tooMany {
		tooMany[i] = custom(100+i, 0)
	}
	if _, err := CompileWordPressMenu(t.Context(), menuWXR(tooMany...), mapping, site, "en", "primary"); err == nil || !strings.Contains(err.Error(), "entry limit") {
		t.Fatalf("oversized menu: %v", err)
	}
}

func TestWordPressMenuClasses(t *testing.T) {
	for raw, want := range map[string]string{
		"":                                       "",
		"a:0:{}":                                 "",
		`a:1:{i:0;s:0:"";}`:                      "",
		`a:2:{i:0;s:8:"menu-cta";i:1;s:0:"";}`:   "menu-cta",
		`a:2:{i:0;s:9:"a b  menu";i:1;s:1:"a";}`: "a b menu",
	} {
		if got, err := wordPressMenuClasses(raw); err != nil || got != want {
			t.Errorf("%q: got %q, %v", raw, got, err)
		}
	}
	for _, raw := range []string{`a:1:{i:0;s:6:"a:b{c}";}`, `O:8:"stdClass":0:{}`, `a:1:{i:0;s:3:"1st";}`} {
		if _, err := wordPressMenuClasses(raw); err == nil {
			t.Errorf("%q accepted", raw)
		}
	}
}
