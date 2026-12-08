package editorialmcp

import (
	"encoding/json"
	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/content"
	"strings"
	"unicode/utf8"
)

func TextLimit(value string, maxBytes int) string {
	if len(value) <= maxBytes {
		return value
	}
	for maxBytes > 0 && !utf8.RuneStart(value[maxBytes]) {
		maxBytes--
	}
	return value[:maxBytes]
}

func Paragraphs(body json.RawMessage) ([]string, bool) {
	paragraphs := []string{}
	// Project validated native text. Raw import data and block metadata stay
	// inside the saved revision, even when the editor shares text.
	blocks, _, err := content.ParseBlocksRetainingOpaqueImages(body, func(uuid.UUID, json.RawMessage) bool { return true })
	if err != nil {
		return paragraphs, false
	}
	truncated := false
	add := func(value string) bool {
		if strings.TrimSpace(value) == "" {
			return true
		}
		if len(paragraphs) == 16 {
			return false
		}
		excerpt := TextLimit(value, 1024)
		truncated = truncated || len(excerpt) < len(value)
		paragraphs = append(paragraphs, excerpt)
		return true
	}
	for _, block := range blocks {
		switch block.Type {
		case "paragraph":
			if !add(block.Text) {
				return paragraphs, true
			}
		case "rich-text":
			for _, paragraph := range block.Paragraphs {
				var text strings.Builder
				for _, run := range paragraph.Runs {
					if run.Break {
						text.WriteByte('\n')
					} else {
						text.WriteString(run.Text)
					}
				}
				if !add(text.String()) {
					return paragraphs, true
				}
			}
		}
	}
	return paragraphs, truncated
}
