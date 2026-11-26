package content

import (
	"encoding/json"
	"iter"
	"strings"
	"unicode/utf8"
)

// SyndicationText projects the same visible core block text used by search.
// Image descriptions, custom fields, SEO overrides and opaque module payloads
// have separate publication rules and never enter this projection.
func SyndicationText(body json.RawMessage, excerpt bool) string {
	blocks := PublicBlocks(body)
	if excerpt {
		return syndicationExcerpt(func(yield func(string) bool) {
			for _, block := range blocks {
				for word := range strings.FieldsSeq(block.Text) {
					if !yield(word) {
						return
					}
				}
			}
		})
	}
	var text strings.Builder
	for _, block := range blocks {
		line := strings.TrimSpace(block.Text)
		if line != "" {
			if text.Len() != 0 {
				text.WriteString("\n\n")
			}
			text.WriteString(line)
		}
	}
	return text.String()
}

// SyndicationExcerpt formats the short RSS description of a full-text item.
func SyndicationExcerpt(text string) string {
	return syndicationExcerpt(strings.FieldsSeq(text))
}

func syndicationExcerpt(words iter.Seq[string]) string {
	const maxWords, maxRunes = 55, 400
	var out strings.Builder
	count, remaining := 0, maxRunes
	for word := range words {
		if count == maxWords || remaining <= 1 && count > 0 {
			return out.String() + "…"
		}
		if count != 0 {
			out.WriteByte(' ')
			remaining--
		}
		// Stop on a rune boundary even for text without word separators.
		end := 0
		for end < len(word) && remaining > 0 {
			_, size := utf8.DecodeRuneInString(word[end:])
			end += size
			remaining--
		}
		out.WriteString(word[:end])
		if end < len(word) {
			return out.String() + "…"
		}
		count++
	}
	return out.String()
}
