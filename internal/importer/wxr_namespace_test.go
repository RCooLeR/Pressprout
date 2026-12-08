package importer

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestOfficialWXRNamespaceAliases(t *testing.T) {
	site := uuid.New()
	mapping := Mapping{SourceKey: "fixture", Types: map[string]TypeMapping{"page": {TypeID: uuid.New(), Locale: "en"}}}
	for _, scheme := range []string{"http", "https"} {
		t.Run(scheme, func(t *testing.T) {
			source := fmt.Sprintf(`<rss xmlns:wp="%[1]s://wordpress.org/export/1.2/" xmlns:excerpt="%[1]s://wordpress.org/export/1.2/excerpt/">
				<channel><language>en</language><wp:wxr_version>1.2</wp:wxr_version>
				<wp:author/><wp:term/><wp:category/>
				<item><title>Guide</title><wp:post_id>7</wp:post_id><wp:post_type>page</wp:post_type><wp:status>publish</wp:status>
				<wp:post_name>guide</wp:post_name><excerpt:encoded>Short description</excerpt:encoded>
				<category domain="category" nicename="example">Example</category><wp:comment/>%s</item>%s
				</channel></rss>`, scheme, menuMeta("fixture", "value"),
				wxrMenuItem(8, 0, "1", "primary", "", "post_type", "page", "7", ""))
			inventory := newInventory()
			err := walkWXR(strings.NewReader(source), &inventory, func(id int64, item sourceItem) error {
				if id == 7 && (item.Type != "page" || item.Status != "publish" || item.Slug != "guide" ||
					item.Excerpt != "Short description" || len(item.Terms) != 1 || item.Terms[0].Key != "example" ||
					len(item.Meta) != 1 || item.Meta[0].Key != "fixture" || item.Meta[0].Value != "value") {
					t.Fatal("namespace alias lost article data")
				}
				return nil
			})
			if err != nil || inventory.Items != 2 || inventory.Unsupported["author_accounts"] != 1 ||
				inventory.Unsupported["taxonomy_definitions"] != 2 || inventory.Unsupported["comments"] != 1 {
				t.Fatalf("unexpected inventory with official namespace: %+v, %v", inventory, err)
			}
			menu, err := CompileWordPressMenu(t.Context(), strings.NewReader(source), mapping, site, "en", "primary")
			target := storage.WordPressContentID(site, "fixture", 7)
			if err != nil || len(menu) != 1 || menu[0].Label != "Guide" || menu[0].ContentID == nil || *menu[0].ContentID != target {
				t.Fatalf("namespace alias lost the menu's article identity: %v, %v", menu, err)
			}
		})
	}
}

func TestWXRNamespaceAliasesDoNotWidenParsing(t *testing.T) {
	const valid = `<rss xmlns:wp="https://wordpress.org/export/1.2/" xmlns:other="https://example.test/export/1.2/">
		<channel><wp:wxr_version>1.2</wp:wxr_version><item>
		<wp:post_id>7</wp:post_id><wp:post_type>page</wp:post_type><wp:status>publish</wp:status>
		<title>Guide</title></item></channel></rss>`
	for _, test := range []struct{ name, xml, want string }{
		{"foreign namespace", strings.Replace(valid, "https://wordpress.org", "https://unrelated.example", 1), "preceding version"},
		{"incompatible namespace", strings.Replace(valid, "wordpress.org/export/1.2/", "wordpress.org/export/1.1/", 1), "preceding version"},
		{"incompatible version", strings.Replace(valid, ">1.2<", ">1.1<", 1), "expected WordPress WXR version 1.2"},
		{"foreign item identity", strings.ReplaceAll(valid, "wp:post_id", "other:post_id"), "missing or duplicate identity"},
		{"oversized item", strings.Replace(valid, "Guide", strings.Repeat("x", maxItemBytes), 1), "item 1 exceeds import size limits"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := Inspect(strings.NewReader(test.xml), nil)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected %q, got %v", test.want, err)
			}
		})
	}
}

func TestWXRDuplicateInventoryAndStrictConsumers(t *testing.T) {
	const record = `<item><title>Fixture</title><wp:post_id>%d</wp:post_id><wp:post_type>post</wp:post_type><wp:status>draft</wp:status></item>`
	const repeats = maxDuplicatePostIDExamples + 3
	mapping := Mapping{SourceKey: "fixture", Types: map[string]TypeMapping{"post": {TypeID: uuid.New(), Locale: "en"}}}
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New()}
	for _, scheme := range []string{"http", "https"} {
		t.Run(scheme, func(t *testing.T) {
			var xml strings.Builder
			fmt.Fprintf(&xml, `<rss xmlns:wp="%s://wordpress.org/export/1.2/"><channel><wp:wxr_version>1.2</wp:wxr_version>`, scheme)
			fmt.Fprintf(&xml, record, 6)
			for range repeats + 1 {
				fmt.Fprintf(&xml, record, 7)
			}
			fmt.Fprintf(&xml, record, 8)
			xml.WriteString("</channel></rss>")
			input := xml.String()
			got, err := Inspect(strings.NewReader(input), nil)
			if !errors.Is(err, ErrDuplicatePostIDs) || got.Items != repeats+3 || got.Types["post"] != repeats+3 ||
				got.Unsupported["duplicate_post_ids"] != repeats || len(got.DuplicatePostIDExamples) != maxDuplicatePostIDExamples {
				t.Fatalf("duplicate inventory was incomplete or unbounded: items=%d extras=%d examples=%d error=%v",
					got.Items, got.Unsupported["duplicate_post_ids"], len(got.DuplicatePostIDExamples), err)
			}
			for index, example := range got.DuplicatePostIDExamples {
				if example != (DuplicatePostID{PostID: 7, FirstRecord: 2, RepeatedRecord: index + 3}) {
					t.Fatalf("duplicate example %d did not preserve the first and repeated record: %+v", index, example)
				}
			}
			target := newFakeTarget(mapping)
			report, err := Apply(t.Context(), target, strings.NewReader(input), nil, mapping, opts)
			if !errors.Is(err, ErrDuplicatePostIDs) || report.Complete || len(target.items) != 0 {
				t.Fatalf("duplicate apply must fail before writes: %+v, %v", report, err)
			}
			if _, err := ListWordPressMenus(t.Context(), strings.NewReader(input)); !errors.Is(err, ErrDuplicatePostIDs) {
				t.Fatalf("menu inventory accepted duplicate IDs: %v", err)
			}
			if _, err := CompileWordPressMenu(t.Context(), strings.NewReader(input), mapping, opts.SiteID, "en", "primary"); !errors.Is(err, ErrDuplicatePostIDs) {
				t.Fatalf("menu compiler accepted duplicate IDs: %v", err)
			}
			malformed := input + "<trailing"
			if _, err := Inspect(strings.NewReader(malformed), nil); err == nil || errors.Is(err, ErrDuplicatePostIDs) {
				t.Fatalf("malformed XML must take precedence over the duplicate receipt: %v", err)
			}
		})
	}
}
