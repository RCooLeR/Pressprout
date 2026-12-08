package rendering

import (
	"bytes"
	"strings"
	"testing"

	article "github.com/RCooLeR/Pressprout/internal/content"
)

func TestFlexibleRowFallbackRendersApprovedValues(t *testing.T) {
	r, err := LoadEntries(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	row := article.FlexibleRow{Key: "feature_card", Label: "Card & links", Fields: article.ThemeFields{
		"article": {Kind: "reference", State: "scalar", Value: []article.ArticleLink{
			{Title: "Related <article>", URL: "/uk/related"},
		}},
		"gallery": {Kind: "reference", State: "scalar", Value: []article.BlockImage{
			{URL: "/media/signed", Width: 640, Height: 480},
		}},
		"missing": {Kind: "text", State: "null"},
		"nested": {Kind: "container", State: "container", Value: []article.ThemeRow{
			{Fields: article.ThemeFields{"price": {Kind: "price", State: "scalar", Value: article.ThemePrice{Amount: "10.001", Currency: "UAH"}}}},
			{Fields: article.ThemeFields{"available": {Kind: "boolean", State: "scalar", Value: false}}},
		}},
		"rich": {Kind: "text", State: "scalar", Value: "<p>Supported <strong>markup</strong></p>", RichText: true},
		"text": {Kind: "text", State: "scalar", Value: "<script>alert(1)</script>"},
	}}
	var out bytes.Buffer
	if err := r.RenderFlexibleRow(&out, "uk", row); err != nil {
		t.Fatal(err)
	}
	page := out.String()
	offset := 0
	for _, want := range []string{
		`<html lang="uk">`, "<h1>Card &amp; links</h1>", "<dt>article</dt>",
		`<a href="/uk/related">Related &lt;article&gt;</a>`, "<dt>gallery</dt>",
		`<img src="/media/signed" alt="" width="640" height="480">`, "<dt>nested</dt>",
		"10.001 UAH", "false", "<p>Supported <strong>markup</strong></p>", "&lt;script&gt;alert(1)&lt;/script&gt;",
	} {
		next := strings.Index(page[offset:], want)
		if next < 0 {
			t.Fatalf("expected %q after offset %d in %s", want, offset, page)
		}
		offset += next + len(want)
	}
	if strings.Contains(page, "<dt>missing</dt>") || strings.Contains(page, "<script>") {
		t.Fatalf("unexpected field output: %s", page)
	}
}

func TestFlexiblePartialBindingUsesExactKey(t *testing.T) {
	r, err := LoadComposition(nil, map[string]string{
		"layout-feature-card.html": "hyphenated",
		"layout-feature_card.html": "underscored",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"feature-card": "hyphenated", "feature_card": "underscored", "../feature_card": "<h1>../feature_card</h1>",
	} {
		var out bytes.Buffer
		if err := r.RenderFlexibleRow(&out, "en", article.FlexibleRow{Key: key}); err != nil || !strings.Contains(out.String(), want) {
			t.Fatalf("%q rendered %q, want %q, err=%v", key, &out, want, err)
		}
	}
	if IsPartialName("other_thing.html") || IsPartialName("layout-../feature_card.html") {
		t.Fatal("unexpected partial filename allowed")
	}
}
