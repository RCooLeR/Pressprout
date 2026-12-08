package rendering

import (
	"encoding/json"

	"github.com/google/uuid"

	article "github.com/RCooLeR/Pressprout/internal/content"
)

// BodyImage resolves an image block's media version to a public file and its size. ok is
// false for an image the caller cannot publish; the block is then left out.
type BodyImage func(version uuid.UUID) (image article.BlockImage, ok bool)

// BodyHTML renders an article body's blocks with the built-in theme's block markup, outside
// any theme or page: paragraphs, headings, lists, quotes, links and the images image resolves.
// Field rows need the article's typed fields and are left out. Exports use it.
func BodyHTML(body json.RawMessage, image BodyImage) (string, error) {
	prepared := prepareBlocks(body)
	blocks := make([]block, 0, len(prepared))
	for _, b := range prepared {
		switch b.Type {
		case "field-row":
			continue
		case "image":
			if image == nil {
				continue
			}
			resolved, ok := image(b.ImageVersionID)
			if !ok {
				continue
			}
			b.Image = &resolved
		}
		blocks = append(blocks, block{Block: b})
	}
	html, err := renderBlocks(blocks)
	return string(html), err
}
