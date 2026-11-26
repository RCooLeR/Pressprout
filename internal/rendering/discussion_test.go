package rendering

import (
	"strings"
	"testing"
)

func TestDiscussionDiscoveryLinks(t *testing.T) {
	theme, err := LoadEntries(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	const thread = "https://example.com/_pressprout/discussion/article"
	const permalink = thread + "/comments/comment"
	const feed = thread + "/feed.rss"
	render := func(theme *Renderer, page DiscussionPage) string {
		t.Helper()
		var out strings.Builder
		if err := theme.RenderDiscussion(&out, page); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	const discovery = `rel="alternate" type="application/rss+xml" href="` + feed + `"`
	item := DiscussionItem{ID: "comment", URL: permalink, Body: "Public comment"}
	for _, language := range []struct {
		locale, feedLabel, permalinkLabel, threadLabel string
	}{
		{"en", "Discussion RSS feed", "Comment permalink", "All comments"},
		{"uk", "RSS-стрічка обговорення", "Постійне посилання на коментар", "Усі коментарі"},
	} {
		t.Run(language.locale, func(t *testing.T) {
			page := DiscussionPage{Locale: language.locale, Title: "Example", CanonicalURL: permalink,
				ThreadURL: thread, FeedURL: feed, Items: []DiscussionItem{item}}
			markup := render(theme, page)
			head, _, ok := strings.Cut(markup, "</head>")
			if !ok || !strings.Contains(head, discovery) {
				t.Fatal("RSS discovery is missing from the document head")
			}
			for _, want := range []string{
				`href="` + thread + `">` + language.threadLabel + `</a>`,
				`href="` + feed + `">` + language.feedLabel + `</a>`,
				`href="` + permalink + `">` + language.permalinkLabel + `</a>`,
			} {
				if !strings.Contains(markup, want) {
					t.Errorf("missing visible link %q", want)
				}
			}
			page.FeedURL, page.ThreadURL, page.Items[0].URL = "", "", ""
			markup = render(theme, page)
			for _, hidden := range []string{discovery, language.threadLabel, language.feedLabel, language.permalinkLabel} {
				if strings.Contains(markup, hidden) {
					t.Errorf("rendered a link without a URL: %q", hidden)
				}
			}
		})
	}
	custom, err := LoadEntries(map[string]string{"discussion.html": `<head>{{.Head}}</head>{{range .Discussion.Items}}<a href="{{.URL}}">{{.ID}}</a>{{end}}`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	markup := render(custom, DiscussionPage{Locale: "en", Title: "Example", CanonicalURL: thread,
		FeedURL: feed, Items: []DiscussionItem{item}})
	if !strings.Contains(markup, discovery) || !strings.Contains(markup, `href="`+permalink+`">comment</a>`) {
		t.Fatalf("custom theme discovery markup: %s", markup)
	}
}
