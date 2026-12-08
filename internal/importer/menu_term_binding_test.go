package importer

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// A menu can link to an empty archive. Preparing a selected menu must find
// that term even when no article carries it and its definition follows the link.
func TestBindWordPressMenuOnlyTerms(t *testing.T) {
	const navigation = `<item xmlns:content="http://purl.org/rss/1.0/modules/content/"><wp:post_id>71</wp:post_id><wp:post_type>wp_navigation</wp:post_type><wp:status>publish</wp:status><content:encoded><![CDATA[<!-- wp:navigation-link {"kind":"taxonomy","type":"category","id":45,"label":"Empty archive"} /-->]]></content:encoded></item>`
	const slug = "caf%C3%A9"
	def := testTermDefinition("category", "45", slug, "Coffee", "")
	tag := testBindingItem(11, "post", "draft", `<category domain="post_tag" nicename="news">News</category>`)
	unrelated := testTermDefinition("category", "48", "", "Orphan metadata", "")
	makeSource := func(extra string) *strings.Reader { return testBindingExport(navigation, tag, unrelated, def, extra) }
	mapping := Mapping{SourceKey: "menu-terms", Types: map[string]TypeMapping{"post": {TypeID: uuid.New(), Locale: "en"}}}
	opts := TermBindingOptions{NavigationID: 71}
	store := &termBindingStore{terms: map[wxrTermKey]storage.TaxonomyTerm{}}
	site := uuid.New()
	_, report, err := BindWordPressTermsWithOptions(t.Context(), store, makeSource(""), mapping, site, "en", opts)
	if err != nil || report.Ready || report.Counts["missing"] != 2 || store.writes != 0 {
		t.Fatalf("menu and article preview: %+v, %v", report, err)
	}
	opts.CreateMissing = true
	badQuery := strings.Replace(navigation, `"label":"Empty archive"`, `"label":"Empty archive","url":"/?cat=999"`, 1)
	_, report, err = BindWordPressTermsWithOptions(t.Context(), store, testBindingExport(tag, def, badQuery), mapping, site, "en", opts)
	if !errors.Is(err, ErrUnreconciled) || report.Counts["review"] != 1 || store.writes != 0 {
		t.Fatalf("an inconsistent menu link created terms: %+v, %v", report, err)
	}
	for _, conflict := range []string{
		testTermDefinition("category", "45", "other", "Coffee", ""),
		testTermDefinition("category", "45", "café", "Coffee", ""),
		testTermDefinition("category", "46", slug, "Different category", ""),
		testTermDefinition("post_tag", "45", "drink", "Beverage", ""),
	} {
		_, report, err := BindWordPressTermsWithOptions(t.Context(), store, makeSource(conflict), mapping, site, "en", opts)
		if !errors.Is(err, ErrUnreconciled) || report.Counts["review"] == 0 || store.writes != 0 {
			t.Fatalf("ambiguous source registered terms: %+v, %v", report, err)
		}
	}
	bound, report, err := BindWordPressTermsWithOptions(t.Context(), store, makeSource(""), mapping, site, "en", opts)
	if err != nil || !report.Ready || report.Counts["created"] != 2 || store.writes != 2 {
		t.Fatalf("menu and article creation: %+v, %v", report, err)
	}
	id := bound.Taxonomies["category"].Locales["en"][slug]
	if id == uuid.Nil || bound.Taxonomies["post_tag"].Locales["en"]["news"] == uuid.Nil {
		t.Fatal("lost exact source slug or separately assigned article tag")
	}
	menu, err := CompileWordPressBlockMenu(t.Context(), makeSource(""), bound, site, "en", 71)
	if err != nil || len(menu) != 1 || menu[0].TermID == nil || *menu[0].TermID != id {
		t.Fatalf("emitted binding did not compile into the same term: %+v, %v", menu, err)
	}
}

// Core's exporter uses CDATA containing WordPress's already-escaped term
// name. An ordinary ampersand and a deliberately literal entity must survive
// as two different editor labels, including when a menu takes its fallback.
func TestWordPressTermDisplayNames(t *testing.T) {
	store := &termBindingStore{terms: map[wxrTermKey]storage.TaxonomyTerm{}}
	mapping := Mapping{SourceKey: "wp", Types: map[string]TypeMapping{"post": {TypeID: uuid.New(), Locale: "en"}}}
	site := uuid.New()
	const source = "Trail &amp; Stream &#038; &copy; &amp;amp; Notes"
	const visible = "Trail & Stream & © &amp; Notes"
	const cdata = "<![CDATA[" + source + "]]>"
	definition := testTermDefinition("post_tag", "44", "notes", cdata, "")
	post := testBindingItem(9, "post", "draft", `<category domain="post_tag" nicename="notes">`+cdata+`</category>`)
	const menu = `<item xmlns:content="http://purl.org/rss/1.0/modules/content/"><wp:post_id>71</wp:post_id><wp:post_type>wp_navigation</wp:post_type><wp:status>publish</wp:status><content:encoded><![CDATA[<!-- wp:navigation-link {"kind":"taxonomy","type":"post_tag","id":44} /-->]]></content:encoded></item>`
	input := func() *strings.Reader { return testBindingExport(post, definition, menu) }
	opts := TermBindingOptions{NavigationID: 71, CreateMissing: true}
	bound, report, err := BindWordPressTermsWithOptions(t.Context(), store, input(), mapping, site, "en", opts)
	if err != nil || !report.Ready || store.terms[wxrTermKey{"tag", "notes"}].Label != visible {
		t.Fatalf("archive label did not reproduce the WordPress display text: %+v, %v", report, err)
	}
	nav, err := CompileWordPressBlockMenu(t.Context(), input(), bound, site, "en", 71)
	if err != nil || len(nav) != 1 || nav[0].Label != visible {
		t.Fatalf("menu fallback disagreed with the term's display label: %+v, %v", nav, err)
	}
	_, replay, err := BindWordPressTermsWithOptions(t.Context(), store, input(), mapping, site, "en", opts)
	if err != nil || replay.Counts["existing"] != 1 || store.writes != 1 {
		t.Fatalf("decoded label failed to reconcile on retry: %+v, %v", replay, err)
	}
}
