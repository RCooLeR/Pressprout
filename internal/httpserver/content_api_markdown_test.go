package httpserver

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPublicMarkdownProjection(t *testing.T) {
	start := int32(0)
	detail := contentAPIDetail{
		contentAPIItem: contentAPIItem{Title: "Guide <script> & [title]", CanonicalURL: "https://public.example/uk/guide", Locale: "uk", Documentation: &contentAPIDocumentation{SoftwareRelease: "v0.1.0", TopicID: "guides.first"}},
		Body: contentAPIBody{Blocks: []contentAPIBlock{
			{Type: "heading", Level: 2, Text: "A # heading"},
			{Type: "paragraph", Text: "<script>alert(1)</script>\n![fake](javascript:evil)"},
			{Type: "rich-text", Paragraphs: [][]contentAPIRun{{{Text: "Exact `code`", Code: true}, {Break: true}, {Text: "Local", Href: "../next?q=1&copy=2#part"}, {Text: " bad", Href: "javascript:alert(1)"}}}},
			{Type: "blockquote", Paragraphs: [][]contentAPIRun{{{Text: "First"}}, {{Text: "Second"}}}},
			{Type: "list", List: &contentAPIList{Ordered: true, Reversed: true, Start: &start, Items: []contentAPIListItem{{Runs: []contentAPIRun{{Text: "Zero"}}, List: &contentAPIList{Items: []contentAPIListItem{{Runs: []contentAPIRun{{Text: "Nested"}}}}}}, {Runs: []contentAPIRun{{Text: "Negative"}}}}}},
			{Type: "image", Image: &contentAPIImage{URL: "https://public.example/_media/approved?q=1&copy=2", Width: 100, Height: 100}, Alt: "[image]", Caption: "A <caption>"},
			{Type: "field-row", Text: "DO-NOT-INFER-FIELD-ROW", Row: &contentAPIRow{Fields: map[string]contentAPIField{"html": {Value: "<iframe>NO-RAW-FIELDS</iframe>"}}}},
		}},
		Translations: []contentAPITranslation{{Locale: "ar", URL: "https://public.example/ar/guide"}},
	}
	raw, incomplete, err := publicMarkdown(detail)
	if err != nil || !incomplete {
		t.Fatalf("missing omission state: %v", err)
	}
	text := string(raw)
	for _, expected := range []string{
		`# Guide \<script\> \& \[title\]`, `Software release: v0.1.0`, `Topic: guides.first`,
		`## A \# heading`, `\<script\>alert(1)\</script\> !\[fake\](javascript:evil)`,
		"`` Exact `code` ``", `[Local](<https://public.example/next?q=1&amp;copy=2#part>)`,
		"> First\n> \n> Second", "- 0\\. Zero\n  - Nested\n- \\-1. Negative", `![\[image\]](<https://public.example/_media/approved?q=1&amp;copy=2>)`,
		`- [ar](<https://public.example/ar/guide>)`, "This text omits content or formatting",
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("missing %q in:\n%s", expected, text)
		}
	}
	for _, excluded := range []string{"<script>", "<iframe>", "NO-RAW-FIELDS", "DO-NOT-INFER-FIELD-ROW", "](<javascript:"} {
		if strings.Contains(text, excluded) {
			t.Fatalf("unsafe or unsupported presentation %q", excluded)
		}
	}
}

func TestPublicMarkdownPlainTextAndCode(t *testing.T) {
	for _, test := range []struct{ text, want string }{
		{"ordinary", "`ordinary`"}, {"`x`", "`` `x` ``"}, {"a``b", "```a``b```"},
		{" x ", "`  x  `"}, {"   ", "`   `"}, {"a\nb", "`a b`"}, {"<>&", "`<>&`"},
	} {
		if got := markdownCode(test.text); got != test.want {
			t.Fatalf("code %q: %q != %q", test.text, got, test.want)
		}
	}
	for _, test := range []struct{ text, want string }{
		{"[a]\n# b\x00\u2028<script> &copy;", `\[a\] \# b  \<script\> \&copy;`},
		// Block markers are escaped where the text may start a line.
		{"- item", `\- item`}, {"  + item", `  \+ item`}, {"\n* item", ` \* item`}, {"> quote", `\> quote`},
		{"12. item", `12\. item`}, {"3) item", `3\) item`}, {"---", `\---`}, {"===", `\===`}, {"## title ##", `\#\# title \#\#`},
		{"Look!", `Look\!`}, {"![x](y)", `!\[x\](y)`}, {"a *b* _c_ `d` |e| ~f~", "a \\*b\\* \\_c\\_ \\`d\\` \\|e\\| \\~f\\~"},
		// Ordinary prose keeps its punctuation.
		{"pressprout.org, read-only: limits (and pagination); 50% @ 1-2 \"q\" 'q' ok? 7.5/10! {x} $5 ^", `pressprout.org, read-only: limits (and pagination); 50% @ 1-2 "q" 'q' ok? 7.5/10! {x} $5 ^`},
		{"2026 - 1.0", "2026 - 1.0"}, {"v1.2", "v1.2"},
	} {
		if got := markdownText(test.text); got != test.want {
			t.Fatalf("text %q: %q != %q", test.text, got, test.want)
		}
	}
	base, _ := url.Parse("https://public.example/guide")
	for _, target := range []string{"javascript:alert(1)", "data:text/html,evil", "https://user:secret@example.test/", "/evil\nlink", "https://example.test/\\x"} {
		m := markdownProjection{base: base}
		if m.destination(target) != "" || !m.incomplete {
			t.Fatalf("accepted unsafe destination %q", target)
		}
	}
}

func TestPublicMarkdownAdjacentCodeLeaves(t *testing.T) {
	base, _ := url.Parse("https://public.example/guide")
	for _, test := range []struct {
		runs []contentAPIRun
		want string
	}{
		{[]contentAPIRun{{Text: "a", Code: true}, {Text: "b", Code: true, Bold: true}}, "`ab`"},
		{[]contentAPIRun{{Text: "a`", Code: true}, {}, {Text: "`b", Code: true, Italic: true}}, "```a``b```"},
		{[]contentAPIRun{{Text: "a", Code: true, Href: "#part"}, {Text: "b", Code: true, Href: "https://public.example/guide#part"}}, "[`ab`](<https://public.example/guide#part>)"},
		{[]contentAPIRun{{Text: "a", Code: true}, {Text: "b", Code: true, Href: "#part"}, {Text: "c", Code: true}}, "`a`[`b`](<https://public.example/guide#part>)`c`"},
		{[]contentAPIRun{{Text: "a", Code: true}, {Text: "b", Code: true, Href: "javascript:alert(1)"}}, "`ab`"},
		{[]contentAPIRun{{Text: "a", Code: true}, {Break: true}, {Text: "b", Code: true}}, "`a`  \n`b`"},
	} {
		m := markdownProjection{base: base}
		if got := m.runs(test.runs); got != test.want {
			t.Fatalf("adjacent code leaves: got %q, want %q", got, test.want)
		}
	}
}

func TestContentAPIMarkdownHeadersAndEligibility(t *testing.T) {
	body := `{"format":"pressprout.blocks","version":1,"blocks":[{"id":"00000000-0000-4000-8000-000000000001","type":"core.paragraph","version":1,"attrs":{"text":"Published text"}}]}`
	fixture := &contentAPIFixture{epoch: uuid.New(), page: storage.PublicPage{PublishedArticle: storage.PublishedArticle{PublishedItem: storage.PublishedItem{Path: "/guide", Title: "Public guide", Locale: "en", PublishedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}, Body: json.RawMessage(body)}}}
	api, err := NewContentAPI(uuid.New(), uuid.New(), "https://public.example", fixture, false, "")
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, query, tag string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://public.example"+ContentAPIPath+query, nil)
		r.Header.Set("If-None-Match", tag)
		out := httptest.NewRecorder()
		api.ServeHTTP(out, r)
		if out.Code != status {
			t.Fatalf("%s returned %d: %s", query, out.Code, out.Body)
		}
		return out
	}
	const query = "/content/resolve?path=%2Fguide&format=markdown"
	first := request("GET", query, "", 200)
	tag := first.Header().Get("ETag")
	if !strings.Contains(first.Body.String(), "Published text") || first.Header().Get("Content-Type") != "text/markdown; charset=utf-8" || first.Header().Get("Link") != `<https://public.example/guide>; rel="canonical"` || first.Header().Get("Content-Language") != "en" || first.Header().Get("X-Pressprout-Markdown-Incomplete") != "false" || first.Header().Get("X-Robots-Tag") != "noindex" || tag == "" {
		t.Fatalf("missing Markdown contract: %v %s", first.Header(), first.Body)
	}
	head := request("HEAD", query, "", 200)
	if head.Body.Len() != 0 || head.Header().Get("ETag") != tag || head.Header().Get("Content-Length") != first.Header().Get("Content-Length") {
		t.Fatal("Markdown HEAD differs from GET")
	}
	request("GET", query, tag, 304)
	jsonResponse := request("GET", "/content/resolve?path=%2Fguide", tag, 200)
	if jsonResponse.Header().Get("ETag") == tag || !strings.Contains(jsonResponse.Body.String(), `"markdown_url":`) {
		t.Fatal("JSON/Markdown validators collided or discovery missing")
	}
	fixture.epoch = uuid.New()
	request("GET", query, tag, 200)
	redirect := request("GET", "/content/resolve?path=%2Fold&format=markdown", "", 308)
	if redirect.Header().Get("Location") != api.representationURL("/guide", "markdown") {
		t.Fatal("canonical redirect lost requested format")
	}
	fixture.err = storage.ErrNotFound
	missing := request("GET", query, tag, 404)
	if missing.Header().Get("ETag") != "" || missing.Header().Get("Cache-Control") != "no-store" || missing.Header().Get("Content-Type") != "application/problem+json; charset=utf-8" {
		t.Fatal("withdrawal retained public response headers")
	}
	for _, invalid := range []string{"/content/resolve?path=%2Fguide&format=html", "/content/resolve?path=%2Fguide&format=markdown&format=json", "/content/resolve?path=%2Fguide&format=", "/content?locale=en&format=markdown", "/documentation/releases?locale=en&format=markdown"} {
		request("GET", invalid, "", 400)
	}
}

func TestContentAPIMarkdownBoundAndDevelopment(t *testing.T) {
	detail := contentAPIDetail{contentAPIItem: contentAPIItem{Title: strings.Repeat("<", maxContentAPIBytes/2), CanonicalURL: "https://public.example/guide", Locale: "en"}}
	if _, _, err := publicMarkdown(detail); err == nil {
		t.Fatal("oversized escaped Markdown response accepted")
	}
	detail.Title = "Development"
	detail.Documentation = &contentAPIDocumentation{SoftwareRelease: "next", TopicID: "guides.first", Development: true}
	raw, incomplete, err := publicMarkdown(detail)
	if err != nil || incomplete || !strings.Contains(string(raw), "Development documentation; not a stable software release.") {
		t.Fatal("next documentation lost development identity")
	}
}
