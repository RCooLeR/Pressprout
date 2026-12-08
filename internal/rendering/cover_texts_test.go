package rendering_test

import (
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/rendering"
)

func TestThemesReadTheCoverAltAndCaption(t *testing.T) {
	theme, err := rendering.LoadEntries(map[string]string{
		"single.html": `{{with .Content.FeaturedImageURL}}<img src="{{.}}" alt="{{$.Content.FeaturedImageAlt}}">{{end}}` +
			`{{with .Content.FeaturedImageCaption}}<figcaption>{{.}}</figcaption>{{end}}`,
		"archive.html": `{{range .Archive.Items}}<img alt="{{.FeaturedImageAlt}}"><p>{{.FeaturedImageCaption}}</p>{{end}}`,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	page := rendering.Page{Body: []byte(`[]`), FeaturedImageURL: "/cover.jpg", FeaturedImageAlt: `A "dog" asleep`, FeaturedImageCaption: "Max <after> the walk"}
	if err := theme.Render(&out, page); err != nil {
		t.Fatal(err)
	}
	if want := `<img src="/cover.jpg" alt="A &#34;dog&#34; asleep"><figcaption>Max &lt;after&gt; the walk</figcaption>`; out.String() != want {
		t.Fatalf("rendered %q, want %q", out.String(), want)
	}
	out.Reset()
	if err := theme.Render(&out, rendering.Page{Body: []byte(`[]`), FeaturedImageURL: "/cover.jpg"}); err != nil || out.String() != `<img src="/cover.jpg" alt="">` {
		t.Fatalf("a cover without texts rendered %q: %v", out.String(), err)
	}
	out.Reset()
	items := []rendering.ArchiveItem{{Title: "Walk", URL: "/en/walk", FeaturedImageURL: "/cover.jpg", FeaturedImageAlt: "A dog", FeaturedImageCaption: "Max"}}
	if err := theme.RenderArchive(&out, rendering.ArchivePage{Items: items}); err != nil || !strings.Contains(out.String(), `<img alt="A dog"><p>Max</p>`) {
		t.Fatalf("archive item rendered %q: %v", out.String(), err)
	}
}
