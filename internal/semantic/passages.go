package semantic

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/RCooLeR/Pressprout/internal/content"
)

// Changing the projected text requires a new index profile before ranked search can serve it.
const passageFormat = "public-excerpt-block-placed-field-text-title-prefix-2048-bytes-v3"
const maxTitlePrefixBytes = 512

// ArticlePassages returns bounded passages in source order. It indexes only
// text in the published revision itself. Callers must supply a public revision.
func ArticlePassages(title string, body json.RawMessage) []string {
	return articleSearchPassages(title, body, "")
}

func articleSearchPassages(title string, body json.RawMessage, fieldText string) []string {
	title = passageText(title)
	prefix := title[:utf8Boundary(title, maxTitlePrefixBytes)]
	if prefix != "" {
		prefix += "\n\n"
	}
	limit := maxInputBytes - len(prefix)
	var passages []string
	var chunk strings.Builder
	flush := func() {
		if chunk.Len() != 0 {
			passages = append(passages, prefix+chunk.String())
			chunk.Reset()
		}
	}
	add := func(text string) {
		text = passageText(text)
		for text != "" {
			if chunk.Len() > 0 && chunk.Len()+1+len(text) > limit {
				flush()
			}
			if len(text) <= limit {
				if chunk.Len() != 0 {
					chunk.WriteByte('\n')
				}
				chunk.WriteString(text)
				break
			}
			end := utf8Boundary(text, limit)
			if wordEnd := strings.LastIndexByte(text[:end], ' '); wordEnd >= limit/2 {
				end = wordEnd
			}
			chunk.WriteString(text[:end])
			flush()
			text = strings.TrimLeft(text[end:], " ")
		}
	}
	if len(title) > maxTitlePrefixBytes {
		add(title)
	}
	publicText, _ := content.SearchText(body)
	for text := range publicText {
		add(text)
	}
	add(fieldText)
	flush()
	if len(passages) == 0 && title != "" {
		passages = append(passages, title)
	}
	return passages
}

func passageText(text string) string {
	return strings.Join(strings.FieldsFunc(text, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}), " ")
}

func utf8Boundary(text string, limit int) int {
	end := min(len(text), limit)
	for end < len(text) && !utf8.RuneStart(text[end]) {
		end--
	}
	return end
}
