package importer

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func blockMenuRecord(body string) string {
	return `<item xmlns:content="http://purl.org/rss/1.0/modules/content/"><wp:post_id>15</wp:post_id>
	<wp:post_type>wp_navigation</wp:post_type><wp:status>publish</wp:status>
	<content:encoded><![CDATA[` + body + `]]></content:encoded></item>`
}

func TestCompileWordPressBlockMenuPreservesStructureAndLinkSettings(t *testing.T) {
	const post = `<item><wp:post_id>7</wp:post_id><wp:post_type>page</wp:post_type><wp:status>publish</wp:status>
	<title>Guide</title><link>https://old.example/?page_id=7</link></item>`
	const body = `<!-- wp:navigation-submenu {"label":"Fields &amp; trails","isTopLevelItem":true} -->
<!-- wp:navigation-link {"label":"Guide","id":7,"type":"page","url":"https://old.example/?page_id=7"} /-->
<!-- wp:navigation-submenu {"label":"Exact hash","url":"#","kind":"custom"} -->
<!-- wp:navigation-link {"label":"External","kind":"custom","url":"https://example.test/?q=1#more","opensInNewTab":true,"rel":"external nofollow","title":"More details"} /-->
<!-- /wp:navigation-submenu -->
<!-- /wp:navigation-submenu -->
<!-- wp:core/navigation-link {"label":"Relative","url":"/en/guides"} /-->
<!-- wp:navigation-link {"kind":"post_type","type":"page","id":7,"url":"https://old.example/stale"} /-->`
	site := uuid.New()
	mapping := Mapping{SourceKey: "fixture", Types: map[string]TypeMapping{"page": {TypeID: uuid.New(), Locale: "uk"}},
		Items: map[string]ItemMapping{"7": {Locale: "en"}}}
	entries, err := CompileWordPressBlockMenu(t.Context(), menuWXR(post, blockMenuRecord(body)), mapping, site, "en", 15)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 || !entries[0].Group || entries[0].URL != "" || entries[0].Label != "Fields & trails" ||
		entries[1].URL != "/en/guides" || len(entries[0].Children) != 2 {
		t.Fatalf("structure or order changed: %+v", entries)
	}
	guide, submenu := entries[0].Children[0], entries[0].Children[1]
	if guide.ContentID == nil || *guide.ContentID != storage.WordPressContentID(site, mapping.SourceKey, 7) || guide.URL != "" {
		t.Fatalf("plain permalink did not resolve to the stable article: %+v", guide)
	}
	if fallback := entries[2]; fallback.ContentID == nil || *fallback.ContentID != *guide.ContentID || fallback.Label != "Guide" || fallback.URL != "" {
		t.Fatalf("legacy article lost its stable target or fallback title: %+v", fallback)
	}
	if submenu.Group || submenu.URL != "#" || len(submenu.Children) != 1 {
		t.Fatalf("literal hash link changed: %+v", submenu)
	}
	link := submenu.Children[0]
	if link.URL != "https://example.test/?q=1#more" || !link.NewTab || link.Rel != "external nofollow" || link.Title != "More details" {
		t.Fatalf("external link settings changed: %+v", link)
	}
}

func TestCompileWordPressBlockMenuRejectsLossyConversion(t *testing.T) {
	const valid = `<!-- wp:navigation-link {"label":"Home","url":"/"} /-->`
	const post = `<item><wp:post_id>7</wp:post_id><wp:post_type>page</wp:post_type><wp:status>publish</wp:status>
	<title>Guide</title><link>http://old.example/?page_id=7</link></item>`
	site := uuid.New()
	mapping := Mapping{SourceKey: "fixture", Types: map[string]TypeMapping{"page": {TypeID: uuid.New(), Locale: "en"}}}
	for _, tt := range []struct{ name, block, want string }{
		{"dynamic", `<!-- wp:page-list /-->`, "unsupported navigation block"},
		{"raw markup", `<a href="/">Raw</a>`, "raw markup"},
		{"style", `<!-- wp:navigation-link {"label":"Styled","url":"/","className":"extra a:hover"} /-->`, "plain class names"},
		{"duplicate", `<!-- wp:navigation-link {"label":"First","label":"Second","url":"/"} /-->`, "malformed"},
		{"null attribute", `<!-- wp:navigation-link {"label":"Home","id":null,"url":"/"} /-->`, "malformed"},
		{"inline html", `<!-- wp:navigation-link {"label":"<i>Label</i>","url":"/"} /-->`, "unsupported HTML"},
		{"missing taxonomy target", `<!-- wp:navigation-link {"label":"Category","id":7,"kind":"taxonomy","type":"category","url":"/cat"} /-->`, "taxonomy target 7"},
		{"conflicting ID", `<!-- wp:navigation-link {"label":"Custom","id":7,"kind":"custom","url":"/guide"} /-->`, "ambiguous"},
		{"type without ID", `<!-- wp:navigation-link {"label":"Unknown","type":"page","url":"/guide"} /-->`, "ambiguous"},
		{"post query", `<!-- wp:navigation-link {"label":"Guide","kind":"post-type","type":"page","id":7,"url":"/?page_id=7&utm_source=menu"} /-->`, "query cannot be preserved"},
		{"post fragment", `<!-- wp:navigation-link {"label":"Guide","kind":"post-type","type":"page","id":7,"url":"/guide#section"} /-->`, "fragments cannot be preserved"},
		{"unverified query", `<!-- wp:navigation-link {"label":"Guide","kind":"post-type","type":"page","id":7,"url":"http://other.example/?page_id=7"} /-->`, "does not match"},
		{"empty group", `<!-- wp:navigation-submenu {"label":"Group"} /-->`, "requires children"},
		{"malformed nesting", `<!-- wp:navigation-submenu {"label":"Group"} -->`, "missing closing"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			entries, err := CompileWordPressBlockMenu(t.Context(), menuWXR(post, blockMenuRecord(valid+"\n"+tt.block)), mapping, site, "en", 15)
			if entries != nil || err == nil || !strings.Contains(err.Error(), "navigation 15") ||
				(!strings.Contains(err.Error(), "block 2") && !strings.Contains(err.Error(), "menu item 2")) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("expected source-positioned error %q, got %+v (%v)", tt.want, entries, err)
			}
		})
	}
	selected := blockMenuRecord(valid)
	for _, record := range []string{
		strings.Replace(selected, "publish", "draft", 1),
		strings.Replace(selected, "</item>", "<wp:post_password>fixture</wp:post_password></item>", 1),
		strings.Replace(selected, "wp_navigation", "page", 1),
	} {
		if entries, err := CompileWordPressBlockMenu(t.Context(), menuWXR(record), mapping, site, "en", 15); entries != nil || err == nil {
			t.Fatal("invalid selected record was converted")
		}
	}
}
