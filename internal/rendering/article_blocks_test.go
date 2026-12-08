package rendering

import (
	"io"
	"strings"
	"testing"

	article "github.com/RCooLeR/Pressprout/internal/content"
)

func TestRenderBlocksEnforcesPageLimit(t *testing.T) {
	r, err := LoadEntries(map[string]string{"single.html": "{{renderBlocks .Content.Blocks}}"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	page := Page{PreparedBlocks: []article.Block{{Type: "paragraph", Text: strings.Repeat("&", maxPageBytes/5)}}}
	if err := r.Render(io.Discard, page); err == nil || !strings.Contains(err.Error(), "error calling renderBlocks: rendered page exceeds") {
		t.Fatalf("expected the block helper to reject oversized escaped HTML, got %v", err)
	}
}
