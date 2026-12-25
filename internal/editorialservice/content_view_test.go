package editorialservice

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestContentViewBlockFindAndRoundTrip(t *testing.T) {
	f := newPatchFixture(t, 3, 5)
	// Add an empty optional group to ensure view=content omits empty containers.
	emptyGroupDef := storage.FieldDefinition{ID: uuid.New(), Key: "empty_group", Kind: "container", Layout: "group", MaxRows: 1}
	f.defs = append(f.defs, emptyGroupDef)
	emptyGroupID, emptyGroupRowID := uuid.New(), uuid.New()
	groupLayout := "group"
	f.values = append(f.values, storage.FieldValue{
		ID: emptyGroupID, FieldID: emptyGroupDef.ID, RowID: &emptyGroupRowID, Ordinal: 99,
		State: "container", Kind: "container", Layout: &groupLayout,
	})

	draft := storage.EditorialDraftResult{
		CanEdit: true,
		Status:  storage.ContentStatus{ContentID: uuid.New(), TypeID: uuid.New(), Locale: "en", Version: 7, DraftRevision: 7},
		Snapshot: storage.Snapshot{
			Title:  "Funding Overview — 5 million awards",
			Slug:   "funding-overview",
			Body:   json.RawMessage(`[]`),
			Values: f.values,
		},
		Fields: f.defs,
	}

	canEdit := true
	contentView := BuildContentView(`"7"`, &canEdit, draft)
	if _, hasBody := contentView["body"]; hasBody {
		t.Fatal("empty [] body should be omitted from view=content")
	}
	if _, hasEmpty := contentView["empty_group"]; hasEmpty {
		t.Fatal("empty optional container should be omitted from view=content")
	}
	blocks, ok := contentView["blocks"].([]map[string]any)
	if !ok || len(blocks) != 3 {
		t.Fatalf("expected 3 compact blocks, got %#v", contentView["blocks"])
	}
	if blocks[1]["id"] != f.blockLayouts[1] || blocks[1]["layout"] != "statement" {
		t.Fatalf("unexpected block[1]: %#v", blocks[1])
	}
	titleMap, ok := blocks[1]["title"].(map[string]any)
	if !ok || titleMap["id"] != f.blockTitleIDs[1] || titleMap["text"] != "Statement 1 with 5 million grants" {
		t.Fatalf("unexpected block[1].title: %#v", blocks[1]["title"])
	}

	// Round-trip: take ID straight from view=content and apply set_values without any other call.
	extractedID := titleMap["id"].(uuid.UUID)
	patch := decodePatch(t, fmt.Sprintf(`{"set_values":[{"value_id":"%s","text_value":"Statement 1 with 6 million grants"}]}`, extractedID))
	patched, err := ApplyValuePatch(draft.Fields, draft.Snapshot.Values, patch, "/changes")
	if err != nil {
		t.Fatalf("round-trip ApplyValuePatch failed: %v", err)
	}
	foundUpdated := false
	for _, v := range patched.Values {
		if v.ID == extractedID && v.Text != nil && *v.Text == "Statement 1 with 6 million grants" {
			foundUpdated = true
		}
	}
	if !foundUpdated {
		t.Fatal("round-trip set_values did not update target field")
	}

	// BuildBlockView works with both layout wrapper ID and enclosing row ID.
	bByLayout, ok := BuildBlockView(draft, f.blockLayouts[1])
	if !ok || bByLayout.FieldKey != "blocks" || bByLayout.Index != 1 || bByLayout.Block["id"] != f.blockLayouts[1] {
		t.Fatalf("BuildBlockView by layout ID failed: %+v %v", bByLayout, ok)
	}
	bByRow, ok := BuildBlockView(draft, f.blockRows[1])
	if !ok || bByRow.Index != 1 || bByRow.Block["id"] != f.blockLayouts[1] {
		t.Fatalf("BuildBlockView by row ID failed: %+v %v", bByRow, ok)
	}
	if _, ok := BuildBlockView(draft, uuid.New()); ok {
		t.Fatal("BuildBlockView accepted unknown block ID")
	}

	// FindInDraft finds title + all 3 blocks case-insensitively.
	matches, ok := FindInDraft(draft, "5 MILLION", nil)
	if !ok || len(matches) != 4 {
		t.Fatalf("expected 4 matches (title + 3 blocks), got %d: %+v", len(matches), matches)
	}
	if matches[0].Kind != "title" || matches[1].ValueID == nil || *matches[1].ValueID != f.blockTitleIDs[0] || matches[1].BlockID == nil || *matches[1].BlockID != f.blockLayouts[0] {
		t.Fatalf("unexpected matches: %+v", matches)
	}

	// Scoped find within a single block returns only that block's matches.
	scoped, ok := FindInDraft(draft, "5 million", &f.blockLayouts[2])
	if !ok || len(scoped) != 1 || scoped[0].ValueID == nil || *scoped[0].ValueID != f.blockTitleIDs[2] {
		t.Fatalf("unexpected scoped matches: %+v %v", scoped, ok)
	}

	// Multi-byte UTF-8 text (Japanese/Ukrainian) never splits a code point in snippets.
	jpText := strings.Repeat("助成金", 40) + "500万件の研究" + strings.Repeat("データ", 40)
	draft.Snapshot.Values[0].Text = &jpText
	utfMatches, ok := FindInDraft(draft, "500万件", nil)
	if !ok || len(utfMatches) != 1 || !strings.Contains(utfMatches[0].Snippet, "500万件") {
		t.Fatalf("unexpected UTF-8 match: %+v", utfMatches)
	}
}

func TestContentViewSizeReduction(t *testing.T) {
	f := newPatchFixture(t, 95, 0) // ~390 values, comparable to a large product page
	draft := storage.EditorialDraftResult{
		CanEdit: true,
		Status:  storage.ContentStatus{ContentID: uuid.New(), TypeID: uuid.New(), Locale: "en", Version: 7, DraftRevision: 7},
		Snapshot: storage.Snapshot{
			Title:  "Product page",
			Slug:   "product-page",
			Body:   json.RawMessage(`[]`),
			Values: f.values,
		},
		Fields: f.defs,
	}
	fullJSON, err := json.Marshal(View(draft.Status, draft.Snapshot))
	if err != nil {
		t.Fatal(err)
	}
	canEdit := true
	compactJSON, err := json.Marshal(BuildContentView(`"7"`, &canEdit, draft))
	if err != nil {
		t.Fatal(err)
	}
	if len(compactJSON) >= len(fullJSON)/2 {
		t.Fatalf("expected >50%% shrinkage: full=%d bytes, content=%d bytes", len(fullJSON), len(compactJSON))
	}
}
