package content

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
)

// Expanding reusable sections rebuilds the body document: the article's design settings stay, a
// section's block settings follow its blocks to their expanded IDs, and the section block's own entry
// goes with the block it replaced.
func TestExpandedSectionsKeepDesignSettings(t *testing.T) {
	const (
		paragraph = "00000000-0000-4000-8000-000000000001"
		pin       = "00000000-0000-4000-8000-000000000002"
		section   = "00000000-0000-4000-8000-000000000003"
		row       = "00000000-0000-4000-8000-000000000004"
		inner     = "00000000-0000-4000-8000-000000000005"
	)
	document := `{"format":"pressprout.blocks","version":1,"blocks":[
		{"id":"` + paragraph + `","type":"core.paragraph","version":1,"attrs":{"text":"Intro"}},
		{"id":"` + pin + `","type":"core.section","version":1,"attrs":{"section_id":"` + section + `","revision":1}}],
		"design":{"` + paragraph + `":{"padding":{"top":"l"},"anchor":"intro"},"` + pin + `":{"margin":{"top":"xl"}},"` + row + `":{"padding":{"bottom":"m"}}}}`
	fragment := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[
		{"id":"` + inner + `","type":"core.paragraph","version":1,"attrs":{"text":"Contact"}}],
		"design":{"` + inner + `":{"background":{"color":"sand"},"anchor":"intro"}}}`)
	expanded, err := ExpandSections([]byte(document), uuid.New(), uuid.Nil, func(SectionPin) (json.RawMessage, error) { return fragment, nil })
	if err != nil {
		t.Fatal(err)
	}
	design := ReadDesign(expanded)
	blocks, _, err := ParseBlocks(expanded)
	if err != nil || len(blocks) != 2 {
		t.Fatalf("expanded blocks: %v %+v", err, blocks)
	}
	expandedInner := blocks[1].ID
	if design[paragraph].Anchor != "intro" || design[paragraph].Padding.Top != "l" || design[row].Padding.Bottom != "m" {
		t.Fatalf("article settings: %+v", design)
	}
	if _, kept := design[pin]; kept {
		t.Fatal("the section block's entry survived its block")
	}
	// The section's block keeps its background; its anchor repeats the article's, so it is dropped.
	if got := design[expandedInner]; got.Background == nil || got.Background.Color != "sand" || got.Anchor != "" || blocks[1].Settings.Background.Color != "sand" {
		t.Fatalf("section block settings under %s: %+v", expandedInner, design)
	}
	// A copy (detaching a section) takes the section's settings under the new IDs, not the article's.
	copied, err := ExpandSections(fragment, uuid.New(), uuid.New(), nil)
	if err != nil {
		t.Fatal(err)
	}
	copiedBlocks, _, err := ParseBlocks(copied)
	if err != nil || len(copiedBlocks) != 1 || copiedBlocks[0].ID == inner || copiedBlocks[0].Settings.Background.Color != "sand" || copiedBlocks[0].Settings.Anchor != "intro" {
		t.Fatalf("copied section: %v %+v", err, copiedBlocks)
	}
}
