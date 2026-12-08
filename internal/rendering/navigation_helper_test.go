package rendering

import (
	"bytes"
	"strings"
	"testing"

	article "github.com/RCooLeR/Pressprout/internal/content"
)

func TestThemeNavigationHelper(t *testing.T) {
	items := []article.NavigationLink{{Label: "Topics <&>", Group: true, Children: []article.NavigationLink{
		{Label: "Deep", Group: true, Children: []article.NavigationLink{{Label: "Article", URL: "/uk/article", NewTab: true, Rel: "nofollow", Title: `A "title"`, Class: "article-link"}}},
	}}}
	html, err := renderNavigation(items, `Site "navigation"`)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`aria-label="Site &#34;navigation&#34;"`, "Topics &lt;&amp;&gt;", `href="/uk/article"`, `rel="nofollow noopener"`, `class="article-link"`, `title="A &#34;title&#34;"`} {
		if !strings.Contains(string(html), want) {
			t.Fatalf("missing %s in %s", want, html)
		}
	}
	if strings.Count(string(html), "<ul>") != 3 {
		t.Fatal("nested menu lost")
	}
	empty, err := renderNavigation(nil, "Site")
	if err != nil || strings.TrimSpace(string(empty)) != "" {
		t.Fatal("empty menu should be omitted", err)
	}
	// A shared partial can call the host helper without template recursion.
	renderer, err := LoadLocalizedTheme(map[string]string{"single.html": `{{template "partials/menu.html" .}}{{.Content.Title}}`}, map[string]string{"menu.html": `{{renderNavigation .Navigation "Site"}}`}, nil, "", nil, ThemeOptions{Navigation: map[string]string{"single.html": "primary"}})
	if err != nil {
		t.Fatal(err)
	}
	var result bytes.Buffer
	if err := renderer.Render(&result, Page{Title: "Example", Locale: "en", Navigation: items}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.String(), `href="/uk/article"`) {
		t.Fatal("helper not available in shared partial")
	}
}
