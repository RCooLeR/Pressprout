package content

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const (
	secondListID = "019ab080-0000-7000-8000-000000000002"
	firstItemID  = "019ab080-0000-7000-8000-000000000003"
	secondItemID = "019ab080-0000-7000-8000-000000000004"
)

func listTestBlock(id, attrs string) string {
	return fmt.Sprintf(`{"id":%q,"type":"core.list","version":1,"attrs":%s}`, id, attrs)
}

func listTestDocument(selection string, blocks ...string) json.RawMessage {
	return json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[` + strings.Join(blocks, ",") + "]" + selection + "}")
}

func TestListSelectionAndVisibleText(t *testing.T) {
	const selection = `,"list_blocks":["` + blockID + `"]`
	const attrs = `{"ordered":true,"start":0,"reversed":true,"type":"I","items":[
		{"id":"` + firstItemID + `","content":[{"type":"text","text":"Visible","marks":[{"type":"bold"}]},{"type":"hardBreak"},{"type":"text","text":"again"}],
		 "list":{"ordered":false,"items":[{"id":"` + secondItemID + `","content":[{"type":"text","text":"Nested"}]}]}}]}`
	// An exact schema match, including shared IDs, is still opaque without selection.
	legacy := listTestBlock(secondListID, strings.Replace(attrs, "Visible", "Private", 1))
	doc := listTestDocument(selection, legacy, listTestBlock(blockID, attrs))
	blocks, native, err := ParseBlocks(doc)
	if err != nil || !native || len(blocks) != 1 {
		t.Fatalf("expected only the selected list, got %v, %v", blocks, err)
	}
	list := blocks[0].List
	if blocks[0].Text != "Visible\nagain\nNested" || list == nil || list.Start == nil ||
		*list.Start != 0 || !list.Reversed || list.Type != "I" ||
		list.Items[0].ID != firstItemID || !list.Items[0].Runs[0].Bold ||
		list.Items[0].List.Items[0].ID != secondItemID {
		t.Fatalf("unexpected list presentation: %+v", blocks[0])
	}
	if got := PublicBlocks(doc); len(got) != 1 || got[0].Text != blocks[0].Text {
		t.Fatalf("public text differs from validated text: %v", got)
	}
	if got := PublicBlocks(listTestDocument("", legacy)); len(got) != 0 {
		t.Fatalf("unselected historical text exposed: %v", got)
	}
}

func TestListItemIdentitiesFollowReorderedContent(t *testing.T) {
	const selection = `,"list_blocks":["` + blockID + `"]`
	first := fmt.Sprintf(`{"id":%q,"content":[{"type":"text","text":"First"}]}`, firstItemID)
	second := fmt.Sprintf(`{"id":%q,"content":[{"type":"text","text":"Second"}]}`, secondItemID)
	for _, order := range []struct{ items, firstID, text string }{
		{first + "," + second, firstItemID, "First\nSecond"},
		{second + "," + first, secondItemID, "Second\nFirst"},
	} {
		list := listTestBlock(blockID, `{"ordered":false,"items":[`+order.items+`]}`)
		blocks := PublicBlocks(listTestDocument(selection, list))
		if len(blocks) != 1 || blocks[0].Text != order.text || blocks[0].List.Items[0].ID != order.firstID {
			t.Fatalf("reordering changed item identity or visible order: %v", blocks)
		}
	}
}

func TestListValidation(t *testing.T) {
	const selection = `,"list_blocks":["` + blockID + `"]`
	item := `{"id":"` + firstItemID + `","content":[]}`
	valid := listTestBlock(blockID, `{"ordered":false,"items":[`+item+`]}`)
	paragraph := `{"id":"` + firstItemID + `","type":"core.paragraph","version":1,"attrs":{"text":"Neighbor"}}`
	for _, tc := range []struct {
		name string
		doc  json.RawMessage
	}{
		{"duplicate selection", listTestDocument(`,"list_blocks":["`+blockID+`","`+blockID+`"]`, valid)},
		{"noncanonical selector key", listTestDocument(strings.Replace(selection, "list_blocks", "LIST_BLOCKS", 1), valid)},
		{"duplicate selector key", listTestDocument(selection+selection, valid)},
		{"noncanonical format key", json.RawMessage(strings.Replace(string(listTestDocument(selection, valid)), `"format"`, `"Format"`, 1))},
		{"missing selection target", listTestDocument(selection, paragraph)},
		{"unsupported version", listTestDocument(selection, strings.Replace(valid, `"version":1`, `"version":2`, 1))},
		{"item and block ID collision", listTestDocument(selection, valid, paragraph)},
		{"duplicate items", listTestDocument(selection, listTestBlock(blockID, `{"ordered":false,"items":[`+item+","+item+`]}`))},
		{"unordered options", listTestDocument(selection, strings.Replace(valid, `"ordered":false`, `"ordered":false,"type":"1"`, 1))},
		{"start overflow", listTestDocument(selection, strings.Replace(valid, `"ordered":false`, `"ordered":true,"start":2147483648`, 1))},
		{"unsupported marker", listTestDocument(selection, strings.Replace(valid, `"ordered":false`, `"ordered":true,"type":"z"`, 1))},
		{"null content", listTestDocument(selection, strings.Replace(valid, `"content":[]`, `"content":null`, 1))},
		{"invalid link", listTestDocument(selection, strings.Replace(valid, `"content":[]`, `"content":[{"type":"text","text":"bad","marks":[{"type":"link","attrs":{"href":"javascript:alert(1)"}}]}]`, 1))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := ParseBlocks(tc.doc); err == nil {
				t.Fatal("invalid selected list accepted")
			}
		})
	}
	if got := PublicBlocks(listTestDocument(selection, valid, paragraph)); len(got) != 1 || got[0].Text != "Neighbor" {
		t.Fatalf("invalid list hid a valid sibling: %v", got)
	}
	for _, marker := range []string{strings.Replace(selection, "list_blocks", "LIST_BLOCKS", 1), selection + selection} {
		body := listTestDocument(marker, valid, strings.Replace(paragraph, firstItemID, secondItemID, 1))
		if got := PublicBlocks(body); len(got) != 1 || got[0].Text != "Neighbor" {
			t.Fatalf("ambiguous opt-in did not fail closed: %v", got)
		}
	}
}

func TestListDocumentBudgets(t *testing.T) {
	selection := fmt.Sprintf(`,"list_blocks":[%q,%q]`, blockID, secondListID)
	items := make([]string, maxListItems)
	for i := range items {
		items[i] = fmt.Sprintf(`{"id":"019ab080-0000-7000-8000-%012x","content":[]}`, 100+i)
	}
	list := func(id string, items []string) string {
		return listTestBlock(id, `{"ordered":false,"items":[`+strings.Join(items, ",")+`]}`)
	}
	second := list(secondListID, items[maxListItems-1:])
	if _, _, err := ParseBlocks(listTestDocument(selection, list(blockID, items[:maxListItems-1]), second)); err != nil {
		t.Fatalf("exact list item limit rejected: %v", err)
	}
	extra := `{"id":"` + firstItemID + `","content":[]}`
	if _, _, err := ParseBlocks(listTestDocument(selection, list(blockID, append(items[:maxListItems-1:maxListItems-1], extra)), second)); err == nil || !strings.Contains(err.Error(), "too many list items") {
		t.Fatalf("document-wide list item overflow: %v", err)
	}

	selection = fmt.Sprintf(`,"list_blocks":[%q]`, blockID)
	item := func(i int, tail string) string {
		return fmt.Sprintf(`{"ordered":false,"items":[{"id":"019ab080-0000-7000-8000-%012x","content":[]%s}]}`, 100+i, tail)
	}
	attrs := item(maxListDepth, "")
	for i := maxListDepth - 1; i > 0; i-- {
		attrs = item(i, `,"list":`+attrs)
	}
	if _, _, err := ParseBlocks(listTestDocument(selection, listTestBlock(blockID, attrs))); err != nil {
		t.Fatalf("exact depth limit rejected: %v", err)
	}
	if _, _, err := ParseBlocks(listTestDocument(selection, listTestBlock(blockID, item(0, `,"list":`+attrs)))); err == nil || !strings.Contains(err.Error(), "list depth") {
		t.Fatalf("depth overflow: %v", err)
	}

	const run = `{"type":"text","text":"a"}`
	rich := fmt.Sprintf(`{"id":%q,"type":"core.rich-text","version":1,"attrs":{"document":{"type":"doc","content":[{"type":"paragraph","content":[%s]}]}}}`,
		secondListID, strings.Repeat(run+",", maxRuns-2)+run)
	if _, _, err := ParseBlocks(listTestDocument(selection, list(blockID, []string{extra}), rich)); err == nil || !strings.Contains(err.Error(), "too many rich-text nodes") {
		t.Fatalf("shared rich-text budget overflow: %v", err)
	}
}
