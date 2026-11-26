package content

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

type importedTestRow struct {
	text     string
	children []importedTestRow
}

func testRows(labels ...string) []importedTestRow {
	rows := make([]importedTestRow, 0, len(labels))
	for _, label := range labels {
		rows = append(rows, importedTestRow{text: label})
	}
	return rows
}

func testImportedLists(t testing.TB, namespace uuid.UUID, groups ...[]importedTestRow) json.RawMessage {
	t.Helper()
	var build func(uuid.UUID, []importedTestRow) map[string]any
	build = func(parent uuid.UUID, rows []importedTestRow) map[string]any {
		items := make([]map[string]any, 0, len(rows))
		for i, row := range rows {
			id := uuid.NewSHA1(parent, fmt.Appendf(nil, "row:%d", i))
			item := map[string]any{"id": id, "content": []map[string]string{{"type": "text", "text": row.text}}}
			if len(row.children) != 0 {
				item["list"] = build(id, row.children)
			}
			items = append(items, item)
		}
		return map[string]any{"ordered": false, "items": items}
	}
	blocks := make([]map[string]any, 0, len(groups)+2)
	ids := make([]uuid.UUID, 0, len(groups))
	for i, rows := range groups {
		id := uuid.NewSHA1(namespace, fmt.Appendf(nil, "list:%d", i))
		ids = append(ids, id)
		blocks = append(blocks, map[string]any{"id": id, "type": "core.list", "version": 1, "attrs": build(id, rows)})
	}
	blocks = append(blocks,
		map[string]any{"id": blockID, "type": "wordpress.source", "version": 1, "attrs": map[string]any{"opaque": []int{3, 1}}},
		map[string]any{"id": secondListID, "type": "core.list", "version": 1, "attrs": build(uuid.MustParse(secondListID), testRows("Historical"))},
	)
	raw, err := json.Marshal(map[string]any{"format": documentFormat, "version": 1, "blocks": blocks, "list_blocks": ids})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func reconcileTestLists(t *testing.T, prior, incoming json.RawMessage) json.RawMessage {
	t.Helper()
	result, err := ReconcileImportedLists(prior, incoming, uuid.MustParse(firstItemID))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ParseBlocks(result); err != nil {
		t.Fatalf("reconciliation generated an invalid document: %v", err)
	}
	return result
}

func testListRows(body json.RawMessage) map[string]string {
	found := make(map[string]string)
	var visit func(*List)
	visit = func(list *List) {
		for _, item := range list.Items {
			found[item.Runs[0].Text] = item.ID
			if item.List != nil {
				visit(item.List)
			}
		}
	}
	for _, block := range PublicBlocks(body) {
		visit(block.List)
	}
	return found
}

func TestReconcileImportedListReordersAndMoves(t *testing.T) {
	ns := uuid.New()
	prior := testImportedLists(t, ns,
		[]importedTestRow{{text: "Alpha", children: testRows("Nested")}, {text: "Beta"}},
		testRows("One", "Two"),
	)
	incoming := testImportedLists(t, ns,
		testRows("Two", "One"),
		[]importedTestRow{{text: "Beta", children: testRows("Nested")}, {text: "Alpha"}},
	)
	result := reconcileTestLists(t, prior, incoming)
	old, current := PublicBlocks(prior), PublicBlocks(result)
	if len(current) != 2 || current[0].ID != old[1].ID || current[1].ID != old[0].ID ||
		current[1].List.Items[0].List.Items[0].ID != old[0].List.Items[0].List.Items[0].ID {
		t.Fatalf("root or nested item did not follow its content: %+v", current)
	}
	want := testListRows(prior)
	for label, id := range testListRows(result) {
		if id != want[label] {
			t.Fatalf("%q has ID %s, want %s", label, id, want[label])
		}
	}
	var initial, rewritten document
	if err := json.Unmarshal(incoming, &initial); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(result, &rewritten); err != nil {
		t.Fatal(err)
	}
	for i := 2; i < len(initial.Blocks); i++ {
		if !bytes.Equal(initial.Blocks[i], rewritten.Blocks[i]) {
			t.Fatalf("opaque block %d changed: %s", i, rewritten.Blocks[i])
		}
	}
}

func TestReconcileImportedListSingleEditAndAmbiguity(t *testing.T) {
	ns := uuid.New()
	prior := testImportedLists(t, ns, testRows("Stable A", "Before"), testRows("Stable B", "Old B1", "Old B2"))
	incoming := testImportedLists(t, ns, testRows("Stable B", "New B1", "New B2"), testRows("Stable A", "After"))
	result := reconcileTestLists(t, prior, incoming)
	if !bytes.Equal(result, reconcileTestLists(t, prior, incoming)) {
		t.Fatal("retry generated different identities")
	}
	oldRows, newRows := testListRows(prior), testListRows(result)
	if newRows["After"] != oldRows["Before"] || newRows["Stable A"] != oldRows["Stable A"] || newRows["Stable B"] != oldRows["Stable B"] {
		t.Fatalf("retained row ID missing: %v", newRows)
	}
	for _, ambiguous := range []string{"New B1", "New B2"} {
		for _, oldID := range oldRows {
			if newRows[ambiguous] == oldID {
				t.Fatalf("old row ID reassigned to ambiguous content %q", ambiguous)
			}
		}
	}
}

func TestReconcileImportedListDuplicatesAndLegacy(t *testing.T) {
	ns := uuid.New()
	prior := testImportedLists(t, ns, testRows("Duplicate", "Anchor", "Duplicate"), testRows("Same"), testRows("Same"))
	replayed := testImportedLists(t, uuid.New(), testRows("Duplicate", "Anchor", "Duplicate"), testRows("Same"), testRows("Same"))
	if got := reconcileTestLists(t, prior, replayed); !bytes.Equal(got, prior) {
		var want, result any
		if err := json.Unmarshal(prior, &want); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(got, &result); err != nil {
			t.Fatal(err)
		}
		a, _ := json.Marshal(want)
		b, _ := json.Marshal(result)
		if !bytes.Equal(a, b) {
			t.Fatal("unchanged duplicate tree did not retain identities")
		}
	}
	changed := testImportedLists(t, ns, testRows("Same"), testRows("Anchor", "Duplicate", "Duplicate"), testRows("Same"))
	old, current := PublicBlocks(prior), PublicBlocks(reconcileTestLists(t, prior, changed))
	if current[1].List.Items[0].ID != old[0].List.Items[1].ID {
		t.Fatal("unique anchor did not retain its ID")
	}
	if current[0].ID != old[1].ID || current[2].ID != old[2].ID {
		t.Fatal("identical root group did not retain IDs after reorder")
	}
	for _, item := range current[1].List.Items[1:] {
		if item.ID == old[0].List.Items[0].ID || item.ID == old[0].List.Items[2].ID {
			t.Fatal("reordered duplicate silently inherited an ambiguous ID")
		}
	}
	if got := reconcileTestLists(t, nil, changed); !bytes.Equal(got, changed) {
		t.Fatal("first native import changed converter IDs")
	}
}

func TestReconcileImportedListAfterCompleteRemoval(t *testing.T) {
	ns := uuid.New()
	prior := testImportedLists(t, ns, testRows("Before removal"))
	for _, withoutLists := range []json.RawMessage{
		testImportedLists(t, ns),
		[]byte(`[{"type":"paragraph","text":"Legacy"}]`),
	} {
		removed := reconcileTestLists(t, prior, withoutLists)
		incoming := testImportedLists(t, ns, testRows("Unrelated newcomer"))
		after := reconcileTestLists(t, removed, incoming)
		old, current := PublicBlocks(prior), PublicBlocks(after)
		if current[0].ID == old[0].ID || current[0].List.Items[0].ID == old[0].List.Items[0].ID {
			t.Fatal("reintroduction reused retired list identities")
		}
	}
}

func TestReconcileImportedListSoleItemRename(t *testing.T) {
	ns := uuid.New()
	prior := testImportedLists(t, ns, testRows("Old label"))
	incoming := testImportedLists(t, ns, testRows("New label"))
	old, current := PublicBlocks(prior), PublicBlocks(reconcileTestLists(t, prior, incoming))
	if current[0].ID != old[0].ID || current[0].List.Items[0].ID != old[0].List.Items[0].ID {
		t.Fatal("sole list with unchanged neighbors lost its identity on a label edit")
	}
}

func TestReconcileImportedListEditInAnchoredGap(t *testing.T) {
	ns := uuid.New()
	prior := testImportedLists(t, ns, testRows("Outside", "Left", "Old label", "Right"))
	oldID := testListRows(prior)["Old label"]
	for _, tc := range []struct {
		labels []importedTestRow
		match  bool
	}{
		{testRows("Left", "New label", "Right", "Outside"), true},
		{testRows("Left", "New label", "Outside", "Right"), false},
	} {
		body := testImportedLists(t, ns, tc.labels)
		id := testListRows(reconcileTestLists(t, prior, body))["New label"]
		if (id == oldID) != tc.match {
			t.Fatalf("row identity did not respect its gap anchors: %v", tc.labels)
		}
	}
}

func TestReconcileImportedListAvoidsOtherBlockIDs(t *testing.T) {
	prior := testImportedLists(t, uuid.New(), testRows("Referenced"))
	incoming := testImportedLists(t, uuid.New(), testRows("Referenced"))
	oldID := testListRows(prior)["Referenced"]
	incoming = bytes.Replace(incoming, []byte(blockID), []byte(oldID), 1)
	result := reconcileTestLists(t, prior, incoming)
	if got := testListRows(result)["Referenced"]; got == oldID || got == testListRows(incoming)["Referenced"] {
		t.Fatalf("row ID should be fresh after collision with an immutable block, got %s", got)
	}
	if !bytes.Contains(result, []byte(`"id":"`+oldID+`","type":"wordpress.source"`)) {
		t.Fatal("other block's ID changed")
	}
}

func TestReconcileImportedListNormalizesRunsForMatching(t *testing.T) {
	prior := testImportedLists(t, uuid.New(), testRows("Formatted label", "Neighbor"))
	incoming := testImportedLists(t, uuid.New(), testRows("Neighbor", "Formatted label"))
	prior = bytes.Replace(prior, []byte(`{"text":"Formatted label","type":"text"}`),
		[]byte(`{"text":"Formatted label","type":"text","marks":[{"type":"bold"},{"type":"italic"}]}`), 1)
	incoming = bytes.Replace(incoming, []byte(`{"text":"Formatted label","type":"text"}`),
		[]byte(`{"text":"Formatted ","type":"text","marks":[{"type":"italic"},{"type":"bold"}]},
		{"text":"label","type":"text","marks":[{"type":"bold"},{"type":"italic"}]}`), 1)
	before, after := PublicBlocks(prior), PublicBlocks(reconcileTestLists(t, prior, incoming))
	if len(after) != 1 || after[0].List.Items[1].ID != before[0].List.Items[0].ID {
		t.Fatal("equivalent run formatting changed identity")
	}
}

func BenchmarkReconcileImportedLists(b *testing.B) {
	items := make([]importedTestRow, maxListItems)
	for i := range items {
		items[i] = importedTestRow{text: fmt.Sprintf("Item %d", i)}
	}
	ns := uuid.New()
	before := testImportedLists(b, ns, items)
	slices.Reverse(items)
	after := testImportedLists(b, ns, items)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := ReconcileImportedLists(before, after, ns); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPublicNativeListWithRetainedSource(b *testing.B) {
	items := make([]importedTestRow, maxListItems)
	for i := range items {
		items[i] = importedTestRow{text: fmt.Sprintf("Item %d", i)}
	}
	body := testImportedLists(b, uuid.New(), items)
	body = bytes.Replace(body, []byte(`"opaque":[3,1]`), []byte(`"opaque":"`+strings.Repeat("retained", (1<<20)/len("retained"))+`"`), 1)
	b.ReportAllocs()
	for b.Loop() {
		if blocks := PublicBlocks(body); len(blocks) != 1 {
			b.Fatal("native list did not render")
		}
	}
}
