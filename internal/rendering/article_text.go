package rendering

import (
	"encoding/json"
	"strings"
)

// ArticleText extracts the same validated plain text blocks public HTML uses.
func ArticleText(body json.RawMessage) string {
	var text strings.Builder
	for _, block := range prepareBlocks(body) {
		// Image descriptions are authorized with their rendition when
		// rendering HTML. Text-only feeds do not load those approvals.
		if block.Type == "image" || block.Type == "field-row" {
			continue
		}
		if text.Len() != 0 {
			text.WriteByte('\n')
		}
		text.WriteString(block.Text)
	}
	return text.String()
}
