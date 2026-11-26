package content

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"

	"github.com/google/uuid"
)

type listFingerprint [sha256.Size]byte

type importedListTree struct {
	id       uuid.UUID
	options  listFingerprint
	digest   listFingerprint
	items    []*importedListRow
	previous *importedListTree
}

type importedListRow struct {
	id       uuid.UUID
	inline   listFingerprint
	digest   listFingerprint
	child    *importedListTree
	parent   *importedListTree
	root     *importedListTree
	previous *importedListRow
	matched  bool
}

type importedListDocument struct {
	document
	roots []*importedListTree
	rows  []*importedListRow
	ids   map[uuid.UUID]bool
	slots []uuid.UUID
}

// ReconcileImportedLists carries forward identities where the last complete
// imported tree and the new WordPress source give an unambiguous match. The
// namespace identifies this import transition and must stay stable on retry.
func ReconcileImportedLists(previous, incoming json.RawMessage, namespace uuid.UUID) (json.RawMessage, error) {
	if len(bytes.TrimSpace(previous)) == 0 || bytes.Equal(previous, incoming) {
		return incoming, nil
	}
	after, err := indexImportedListDocument(incoming, false)
	if err != nil {
		return nil, fmt.Errorf("incoming imported lists: %w", err)
	}
	if len(after.roots) == 0 {
		return incoming, nil
	}
	before, err := indexImportedListDocument(previous, true)
	if err != nil {
		return nil, fmt.Errorf("previous imported lists: %w", err)
	}

	if slices.EqualFunc(before.roots, after.roots, func(a, b *importedListTree) bool { return a.digest == b.digest }) {
		// An unchanged tree cannot assign an ID to different content, even
		// when several rows or entire lists have indistinguishable values.
		for i, root := range after.roots {
			matchIdenticalList(before.roots[i], root)
		}
	} else {
		matchImportedLists(before, after)
	}

	return writeImportedListIDs(before, after, incoming, namespace)
}

func indexImportedListDocument(raw json.RawMessage, historical bool) (importedListDocument, error) {
	index := importedListDocument{}
	var marker struct {
		ListBlocks json.RawMessage `json:"list_blocks"`
	}
	if raw = bytes.TrimSpace(raw); len(raw) == 0 || raw[0] != '{' {
		return index, nil
	}
	if err := json.Unmarshal(raw, &marker); err != nil {
		return index, err
	}
	if marker.ListBlocks == nil {
		return index, nil
	}
	var retainImage func(uuid.UUID, json.RawMessage) bool
	if historical {
		retainImage = func(uuid.UUID, json.RawMessage) bool { return true }
	}
	blocks, _, err := ParseBlocksRetainingOpaqueImages(raw, retainImage)
	if err != nil {
		return index, err
	}
	if err := json.Unmarshal(raw, &index.document); err != nil {
		return index, err
	}
	index.ids = make(map[uuid.UUID]bool, len(index.Blocks))
	nativeIDs := make(map[uuid.UUID]bool)
	for _, block := range blocks {
		if block.List != nil {
			tree := index.indexList(block.List, nil)
			index.roots = append(index.roots, tree)
			nativeIDs[tree.id] = true
		}
	}
	for _, rawBlock := range index.Blocks {
		var identity struct {
			ID uuid.UUID `json:"id"`
		}
		if err := json.Unmarshal(rawBlock, &identity); err != nil {
			return index, err
		}
		index.ids[identity.ID] = true
		if nativeIDs[identity.ID] {
			index.slots = append(index.slots, uuid.Nil)
		} else {
			index.slots = append(index.slots, identity.ID)
		}
	}
	return index, nil
}

func (doc *importedListDocument) indexList(list *List, root *importedListTree) *importedListTree {
	tree := &importedListTree{options: fingerprintListOptions(list)}
	if root == nil {
		tree.id = uuid.MustParse(list.ID)
		root = tree
	}
	hash := sha256.New()
	hash.Write(tree.options[:])
	for _, item := range list.Items {
		row := &importedListRow{
			id: uuid.MustParse(item.ID), inline: fingerprintListRuns(item.Runs), root: root, parent: tree,
		}
		doc.rows = append(doc.rows, row)
		doc.ids[row.id] = true
		if item.List != nil {
			row.child = doc.indexList(item.List, root)
		}
		rowHash := sha256.New()
		rowHash.Write(row.inline[:])
		if row.child != nil {
			rowHash.Write(row.child.digest[:])
		}
		rowHash.Sum(row.digest[:0])
		hash.Write(row.digest[:])
		tree.items = append(tree.items, row)
	}
	hash.Sum(tree.digest[:0])
	return tree
}

func fingerprintListOptions(list *List) listFingerprint {
	data, _ := json.Marshal(struct {
		Ordered, Reversed bool
		Type              string
		Start             *int32
	}{list.Ordered, list.Reversed, list.Type, list.Start})
	return sha256.Sum256(data)
}

func fingerprintListRuns(runs []Run) listFingerprint {
	// A source can split text at markup boundaries or reorder its marks.
	// Prepared runs normalize mark order. Merge adjacent equal text marks
	// before hashing so those boundaries do not look like label edits.
	normalized := make([]Run, 0, len(runs))
	for start := 0; start < len(runs); {
		run := runs[start]
		if run.Break {
			normalized = append(normalized, run)
			start++
			continue
		}
		marks := run
		marks.Text = ""
		var text bytes.Buffer
		end := start
		for ; end < len(runs); end++ {
			next := runs[end]
			next.Text = ""
			if next != marks {
				break
			}
			text.WriteString(runs[end].Text)
		}
		run.Text = text.String()
		normalized = append(normalized, run)
		start = end
	}
	data, _ := json.Marshal(normalized)
	return sha256.Sum256(data)
}

func uniqueListFingerprints[T comparable](entries []T, key func(T) listFingerprint) map[listFingerprint]T {
	var ambiguous T
	index := make(map[listFingerprint]T, len(entries))
	for _, entry := range entries {
		id := key(entry)
		if _, exists := index[id]; exists {
			index[id] = ambiguous
		} else {
			index[id] = entry
		}
	}
	return index
}

func matchIdenticalList(before, after *importedListTree) {
	after.previous = before
	for i, row := range after.items {
		prior := before.items[i]
		row.previous, prior.matched = prior, true
		if row.child != nil {
			matchIdenticalList(prior.child, row.child)
		}
	}
}

func matchImportedLists(before, after importedListDocument) {
	oldTrees := groupListRoots(before.roots)
	newTrees := groupListRoots(after.roots)
	for key, roots := range newTrees {
		prior := oldTrees[key]
		if len(prior) == len(roots) {
			// Equal multiplicity allows pairing identical trees in occurrence
			// order, including when the group moved past other lists.
			for i, root := range roots {
				matchIdenticalList(prior[i], root)
			}
		}
	}

	inline := func(row *importedListRow) listFingerprint { return row.inline }
	oldInline := uniqueListFingerprints(before.rows, inline)
	newInline := uniqueListFingerprints(after.rows, inline)
	matchUniqueListRows(oldInline, newInline)
	digest := func(row *importedListRow) listFingerprint { return row.digest }
	matchUniqueListRows(uniqueListFingerprints(before.rows, digest), uniqueListFingerprints(after.rows, digest))
	matchListRootsByOverlap(after)
	if len(before.roots) == 1 && len(after.roots) == 1 && slices.Equal(before.slots, after.slots) {
		prior, root := before.roots[0], after.roots[0]
		if root.previous == nil && prior.options == root.options && len(prior.items) == 1 && len(root.items) == 1 {
			// A sole item has no neighboring row to anchor a rename. Use
			// its unchanged document slot and let the edit check verify
			// that no other parts of its row changed.
			matchEditedListRow(prior, root, oldInline, newInline)
			if root.items[0].previous == prior.items[0] {
				root.previous = prior
			}
		}
	}

	for _, root := range after.roots {
		if root.previous != nil {
			matchEditedListRow(root.previous, root, oldInline, newInline)
		}
	}
	// Rows are indexed parent-first, so a confidently matched edit can also
	// establish the parent of its child list.
	for _, row := range after.rows {
		if row.previous != nil && row.previous.child != nil && row.child != nil {
			matchEditedListRow(row.previous.child, row.child, oldInline, newInline)
		}
	}
}

func groupListRoots(roots []*importedListTree) map[listFingerprint][]*importedListTree {
	groups := make(map[listFingerprint][]*importedListTree, len(roots))
	for _, root := range roots {
		groups[root.digest] = append(groups[root.digest], root)
	}
	return groups
}

func matchUniqueListRows(before, after map[listFingerprint]*importedListRow) {
	for key, row := range after {
		old := before[key]
		if row != nil && row.previous == nil && old != nil && !old.matched {
			row.previous, old.matched = old, true
		}
	}
}

func matchListRootsByOverlap(after importedListDocument) {
	priorRoots := make(map[*importedListTree]bool)
	for _, root := range after.roots {
		if root.previous != nil {
			priorRoots[root.previous] = true
		}
	}
	forward := make(map[*importedListTree]*importedListTree)
	reverse := make(map[*importedListTree]*importedListTree)
	add := func(matches map[*importedListTree]*importedListTree, root, other *importedListTree) {
		if existing, exists := matches[root]; exists && existing != other {
			matches[root] = nil
		} else {
			matches[root] = other
		}
	}
	candidate := func(row *importedListRow) bool {
		return row.previous != nil && row.root.previous == nil && !priorRoots[row.previous.root]
	}
	for _, row := range after.rows {
		if !candidate(row) || row.parent != row.root || row.previous.parent != row.previous.root {
			continue
		}
		add(forward, row.root, row.previous.root)
		add(reverse, row.previous.root, row.root)
	}
	// Direct labels identify a root more reliably than a moved descendant.
	// Only fall back to descendants where both roots lack direct evidence.
	nestedForward := make(map[*importedListTree]*importedListTree)
	nestedReverse := make(map[*importedListTree]*importedListTree)
	for _, row := range after.rows {
		if !candidate(row) {
			continue
		}
		_, hasDirect := forward[row.root]
		_, previousHasDirect := reverse[row.previous.root]
		if !hasDirect && !previousHasDirect {
			add(nestedForward, row.root, row.previous.root)
			add(nestedReverse, row.previous.root, row.root)
		}
	}
	for root, prior := range forward {
		if prior != nil && reverse[prior] == root {
			root.previous = prior
		}
	}
	for root, prior := range nestedForward {
		if prior != nil && nestedReverse[prior] == root {
			root.previous = prior
		}
	}
}

func matchEditedListRow(before, after *importedListTree, oldInline, newInline map[listFingerprint]*importedListRow) {
	if before.options != after.options || len(before.items) != len(after.items) {
		return
	}
	oldGap, newGap := -1, -1
	for i, row := range before.items {
		if !row.matched {
			if oldGap >= 0 {
				return
			}
			oldGap = i
		}
	}
	for i, row := range after.items {
		if row.previous != nil {
			if row.previous.parent != before {
				return
			}
			continue
		}
		if newGap >= 0 {
			return
		}
		newGap = i
	}
	if oldGap < 0 || newGap < 0 || !hasSameListAnchors(before.items, oldGap, after.items, newGap) {
		return
	}
	prior, row := before.items[oldGap], after.items[newGap]
	if _, exists := oldInline[row.inline]; exists {
		return
	}
	if _, exists := newInline[prior.inline]; exists {
		return
	}
	if oldInline[prior.inline] != prior || newInline[row.inline] != row {
		return
	}
	if (prior.child == nil) != (row.child == nil) || (row.child != nil && prior.child.digest != row.child.digest) {
		return
	}
	row.previous, prior.matched = prior, true
}

func hasSameListAnchors(before []*importedListRow, oldGap int, after []*importedListRow, newGap int) bool {
	// Check the immediate siblings on both sides. Reordering unaffected
	// rows elsewhere is safe when the edited row stays in the same gap.
	for _, offset := range [...]int{-1, 1} {
		oldAt, newAt := oldGap+offset, newGap+offset
		oldEdge := oldAt < 0 || oldAt == len(before)
		newEdge := newAt < 0 || newAt == len(after)
		if oldEdge != newEdge || (!oldEdge && after[newAt].previous != before[oldAt]) {
			return false
		}
	}
	return true
}

type importedListAttributes struct {
	Ordered  bool               `json:"ordered"`
	Start    json.RawMessage    `json:"start,omitempty"`
	Reversed json.RawMessage    `json:"reversed,omitempty"`
	Type     json.RawMessage    `json:"type,omitempty"`
	Items    []importedListItem `json:"items"`
}

type importedListItem struct {
	ID      uuid.UUID               `json:"id"`
	Content json.RawMessage         `json:"content"`
	List    *importedListAttributes `json:"list,omitempty"`
}

func (list *importedListAttributes) rewriteIDs(ids map[uuid.UUID]uuid.UUID) {
	for i := range list.Items {
		row := &list.Items[i]
		row.ID = ids[row.ID]
		if row.List != nil {
			row.List.rewriteIDs(ids)
		}
	}
}

func writeImportedListIDs(before, after importedListDocument, incoming json.RawMessage, namespace uuid.UUID) (json.RawMessage, error) {
	protected := make(map[uuid.UUID]bool, len(after.ids))
	reserved := make(map[uuid.UUID]bool, len(before.ids)+len(after.ids))
	for id := range before.ids {
		reserved[id] = true
	}
	for id := range after.ids {
		protected[id], reserved[id] = true, true
	}
	state := sha256.New()
	for _, root := range before.roots {
		state.Write(root.id[:])
		state.Write(root.digest[:])
	}
	for _, row := range before.rows {
		state.Write(row.id[:])
	}
	for _, root := range after.roots {
		delete(protected, root.id)
		state.Write(root.digest[:])
	}
	for _, row := range after.rows {
		delete(protected, row.id)
	}
	freshNamespace := uuid.NewSHA1(namespace, state.Sum(nil))
	replacements := make(map[uuid.UUID]uuid.UUID, len(after.roots)+len(after.rows))
	changed, sequence := false, 0
	assign := func(id, prior uuid.UUID) {
		for prior == uuid.Nil || protected[prior] {
			prior = uuid.NewSHA1(freshNamespace, strconv.AppendInt(nil, int64(sequence), 10))
			sequence++
			if reserved[prior] {
				prior = uuid.Nil
			}
		}
		reserved[prior], protected[prior] = true, true
		replacements[id] = prior
		changed = changed || id != prior
	}
	for _, root := range after.roots {
		var previous uuid.UUID
		if root.previous != nil {
			previous = root.previous.id
		}
		assign(root.id, previous)
	}
	for _, row := range after.rows {
		var previous uuid.UUID
		if row.previous != nil {
			previous = row.previous.id
		}
		assign(row.id, previous)
	}
	if !changed {
		return incoming, nil
	}

	var selected []uuid.UUID
	if err := json.Unmarshal(after.ListBlocks, &selected); err != nil {
		return nil, err
	}
	for i, id := range selected {
		selected[i] = replacements[id]
	}
	after.ListBlocks, _ = json.Marshal(selected)
	for i, raw := range after.Blocks {
		var envelope blockEnvelope
		if err := json.Unmarshal(raw, &envelope); err != nil {
			return nil, err
		}
		id, selected := replacements[envelope.ID]
		if !selected {
			continue
		}
		var attrs importedListAttributes
		if err := json.Unmarshal(envelope.Attrs, &attrs); err != nil {
			return nil, err
		}
		envelope.ID = id
		attrs.rewriteIDs(replacements)
		envelope.Attrs, _ = json.Marshal(attrs)
		after.Blocks[i], _ = json.Marshal(envelope)
	}
	return json.Marshal(after.document)
}
