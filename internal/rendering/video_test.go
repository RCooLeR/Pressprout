package rendering

import (
	"bytes"
	"strings"
	"testing"

	article "github.com/RCooLeR/Pressprout/internal/content"
)

func TestVideoFieldThemeHelper(t *testing.T) {
	const entry = `{{with index .Content.Fields "film"}}{{renderField .}}{{end}}`
	theme, err := LoadEntries(map[string]string{"single.html": entry}, nil)
	if err != nil {
		t.Fatal(err)
	}
	const base = "/_media/video/page/film"
	for _, tt := range []struct {
		video article.BlockVideo
		want  string
	}{
		{article.BlockVideo{URL: base + ".mp4", Width: 1620, Height: 1080, PosterURL: base + "/poster.jpg", Subtitles: []article.VideoSubtitles{
			{URL: base + "/uk.vtt", Locale: "uk", Label: "Українська"}, {Kind: "captions", URL: base + "/en.vtt", Locale: "en", Label: `English "CC" <1>`}}},
			`<video controls playsinline preload="metadata" width="1620" height="1080" poster="/_media/video/page/film/poster.jpg" src="/_media/video/page/film.mp4">` +
				`<track kind="subtitles" src="/_media/video/page/film/uk.vtt" srclang="uk" label="Українська">` +
				`<track kind="captions" src="/_media/video/page/film/en.vtt" srclang="en" label="English &#34;CC&#34; &lt;1&gt;"></video>`},
		{article.BlockVideo{URL: base + ".mp4"}, `<video controls playsinline preload="metadata" src="/_media/video/page/film.mp4"></video>`},
		{article.BlockVideo{URL: "https://elsewhere.example/film.mp4"}, ""},
		{article.BlockVideo{URL: base + ".mp4", PosterURL: "https://elsewhere.example/p.jpg", Subtitles: []article.VideoSubtitles{{URL: "//elsewhere.example/a.vtt"}}},
			`<video controls playsinline preload="metadata" src="/_media/video/page/film.mp4"></video>`},
		{article.BlockVideo{URL: "/_media/video/page/a\"x.mp4"}, `<video controls playsinline preload="metadata" src="/_media/video/page/a&#34;x.mp4"></video>`},
	} {
		field := &article.ThemeField{Kind: "reference", State: "scalar", Value: tt.video}
		var buf bytes.Buffer
		err := theme.Render(&buf, Page{Fields: article.ThemeFields{"film": field}})
		if err != nil || strings.TrimSpace(buf.String()) != tt.want {
			t.Errorf("got %q, want %q (%v)", buf.String(), tt.want, err)
		}
		// A layout without its own partial shows the same player.
		if value := flexibleValue(field); tt.want != "" && (value == nil || string(value.Scalar) != tt.want) {
			t.Errorf("flexible row: %+v", value)
		}
	}
}
