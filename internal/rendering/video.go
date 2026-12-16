package rendering

import (
	"html"
	"html/template"
	"strconv"
	"strings"

	article "github.com/RCooLeR/Pressprout/internal/content"
)

// renderVideo returns the browser's own player. It never starts by itself and
// loads only the headers and the poster until the reader presses play. The
// size attributes reserve the space; a theme limits the width in its CSS.
func renderVideo(video article.BlockVideo) template.HTML {
	if !strings.HasPrefix(video.URL, article.VideoPrefix) {
		return ""
	}
	var out strings.Builder
	attribute := func(name, value string) {
		out.WriteString(" " + name + `="` + html.EscapeString(value) + `"`)
	}
	out.WriteString(`<video controls playsinline preload="metadata"`)
	if video.Width > 0 && video.Height > 0 {
		attribute("width", strconv.Itoa(video.Width))
		attribute("height", strconv.Itoa(video.Height))
	}
	if strings.HasPrefix(video.PosterURL, article.VideoPrefix) {
		attribute("poster", video.PosterURL)
	}
	attribute("src", video.URL)
	out.WriteString(">")
	for _, track := range video.Subtitles {
		if !strings.HasPrefix(track.URL, article.VideoPrefix) {
			continue
		}
		out.WriteString("<track")
		if track.Kind == "captions" {
			attribute("kind", "captions")
		} else {
			attribute("kind", "subtitles")
		}
		attribute("src", track.URL)
		attribute("srclang", track.Locale)
		attribute("label", track.Label)
		out.WriteString(">")
	}
	out.WriteString("</video>")
	return template.HTML(out.String())
}
