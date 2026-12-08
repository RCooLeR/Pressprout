// Package resourcetools supplies the compiled resource tools.
package resourcetools

import (
	"context"
	"embed"
	"encoding/json"
	"unicode"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

//go:embed module.json migrations
var files embed.FS

const ReadingTime = "library.resource-tools.reading-time"
const Projection = "library.resource-tools.project"
const Summary = "library.resource-summary"

func Register(registry *extension.Builder) error {
	return registry.ModuleWithHandlers(files, extension.Handlers{
		Actions:   map[string]extension.Action{ReadingTime: readingTime},
		Consumers: map[string]extension.Consumer{Projection: projectPublished},
		Renderers: map[string]extension.BlockRenderer{Summary: renderSummary},
	})
}

func readingTime(ctx context.Context, article extension.Article) (json.RawMessage, error) {
	return estimate(ctx, article.Text)
}

func projectPublished(ctx context.Context, event extension.Publication) (json.RawMessage, error) {
	if !event.Public {
		return nil, nil
	}
	return estimate(ctx, event.Text)
}

func estimate(ctx context.Context, text string) (json.RawMessage, error) {
	const wordsPerMinute = 200
	words := 0
	word := false
	nextCheck := 0
	for index, char := range text {
		if index >= nextCheck {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			nextCheck = index + 4096
		}
		inWord := unicode.IsLetter(char) || unicode.IsNumber(char) ||
			word && (unicode.IsMark(char) || char == '\'' || char == '’')
		if inWord && !word {
			words++
		}
		word = inWord
	}
	return json.Marshal(struct {
		Words   int `json:"words"`
		Minutes int `json:"minutes"`
	}{words, max(1, (words+wordsPerMinute-1)/wordsPerMinute)})
}
