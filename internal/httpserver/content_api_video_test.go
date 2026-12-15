package httpserver

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

func TestContentAPIVideoField(t *testing.T) {
	origin, _ := url.Parse("https://public.example")
	api := ContentAPI{origin: *origin, images: true}
	article, film, poster, captions := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	video := content.BlockVideo{URL: content.VideoPath(article, film), Width: 1620, Height: 1080, Duration: 849 * time.Second,
		PosterURL: content.VideoPosterPath(article, film, poster, content.JPEGRendition),
		Subtitles: []content.VideoSubtitles{{URL: content.VideoSubtitlesPath(article, film, captions), Locale: "uk", Label: "Українська"}}}
	encode := func(video content.BlockVideo) string {
		t.Helper()
		raw, err := json.Marshal(api.fields(content.ThemeFields{"film": {Kind: "reference", State: "scalar", Value: video}}))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	base := "https://public.example/_media/video/" + article.String() + "/" + film.String()
	want := `{"film":{"kind":"reference","state":"scalar","value":{"url":"` + base + `.mp4","width":1620,"height":1080,"duration_ms":849000,"poster_url":"` + base + `/` + poster.String() +
		`.jpg","subtitles":[{"url":"` + base + `/` + captions.String() + `.vtt","locale":"uk","label":"Українська"}]}}}`
	if got := encode(video); got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
	if got := encode(content.BlockVideo{URL: video.URL, Width: 1, Height: 1}); !strings.Contains(got, `"subtitles":[]`) || strings.Contains(got, "poster_url") {
		t.Fatal(got)
	}
	api.images = false
	if got := encode(video); got != "{}" {
		t.Fatalf("a node without private files offered %s", got)
	}
	var spec struct {
		Components struct {
			Schemas map[string]struct{ Properties map[string]json.RawMessage }
		}
	}
	if err := json.Unmarshal(contentAPIOpenAPI, &spec); err != nil {
		t.Fatal(err)
	}
	if len(spec.Components.Schemas["Video"].Properties) != 6 || !strings.Contains(string(spec.Components.Schemas["Field"].Properties["value"]), "schemas/Video") {
		t.Fatal("the public OpenAPI document does not describe video fields")
	}
}
