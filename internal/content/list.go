package content

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

const (
	maxListDepth = 8
	maxListItems = 1000
)

// List exposes the presentation of one level of a native list.
type List struct {
	ID       string
	Ordered  bool
	Start    *int32
	Reversed bool
	Type     string
	Items    []ListItem
}

type ListItem struct {
	ID   string
	Runs []Run
	List *List
}

type listDecoder struct {
	ids       map[uuid.UUID]bool
	remaining int
	text      strings.Builder
}

func readListSelection(body, marker json.RawMessage) (map[uuid.UUID]bool, error) {
	return readBlockSelection(body, marker, "list_blocks")
}

func readBlockSelection(body, marker json.RawMessage, selector string) (map[uuid.UUID]bool, error) {
	if marker == nil {
		return nil, nil
	}
	// Match the exact keys used by storage to detect opted-in documents.
	// Prior documents without the marker keep their original decoder behavior.
	if err := checkBlockSelectionKeys(body, selector); err != nil {
		return nil, err
	}
	var ids []uuid.UUID
	if err := json.Unmarshal(marker, &ids); err != nil || ids == nil || len(ids) > MaxConfigurableBlocks {
		return nil, fmt.Errorf("%s: expected an array of block IDs", selector)
	}
	selected := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		if id == uuid.Nil || selected[id] {
			return nil, fmt.Errorf("%s: expected unique nonzero block IDs", selector)
		}
		selected[id] = true
	}
	return selected, nil
}

func checkBlockSelectionKeys(body json.RawMessage, selector string) error {
	// Tokenize keys without materializing a second copy of the blocks or
	// the retained WordPress source. The decoder rejects duplicate names.
	decoder := jsontext.NewDecoder(bytes.NewBuffer(body))
	if token, err := decoder.ReadToken(); err != nil || token.Kind() != '{' {
		return fmt.Errorf("%s: expected an unambiguous document object", selector)
	}
	hasFormat, hasSelector := false, false
	for decoder.PeekKind() != '}' {
		name, err := decoder.ReadToken()
		if err != nil {
			return fmt.Errorf("%s: expected an unambiguous document object", selector)
		}
		key := name.String()
		switch {
		case key == "format":
			value, err := decoder.ReadToken()
			if err != nil || value.Kind() != '"' || value.String() != documentFormat {
				return fmt.Errorf("%s: expected the canonical format key", selector)
			}
			hasFormat = true
			continue
		case key == selector:
			hasSelector = true
		case strings.EqualFold(key, "format"), strings.EqualFold(key, selector):
			return fmt.Errorf("%s: expected canonical format and selector keys", selector)
		}
		if err := decoder.SkipValue(); err != nil {
			return fmt.Errorf("%s: expected an unambiguous document object", selector)
		}
	}
	if !hasFormat || !hasSelector {
		return fmt.Errorf("%s: expected canonical format and selector keys", selector)
	}
	return nil
}

func prepareListBlock(raw json.RawMessage) (Block, map[uuid.UUID]bool, int, error) {
	var envelope blockEnvelope
	if err := decodeObject(raw, &envelope); err != nil || envelope.Version != 1 || len(envelope.Children) != 0 {
		return Block{}, nil, 0, fmt.Errorf("expected a version 1 block without children")
	}
	decoder := listDecoder{ids: make(map[uuid.UUID]bool), remaining: maxRuns}
	list, err := decoder.prepareList(envelope.Attrs, 1)
	if err != nil {
		return Block{}, nil, 0, fmt.Errorf("attrs: %w", err)
	}
	list.ID = envelope.ID.String()
	return Block{ID: list.ID, Type: "list", Text: decoder.text.String(), List: list}, decoder.ids, maxRuns - decoder.remaining, nil
}

func checkListBudget(seen, itemIDs map[uuid.UUID]bool, itemCount, remaining, nodes int) error {
	if itemCount+len(itemIDs) > maxListItems {
		return fmt.Errorf("too many list items")
	}
	if nodes > remaining {
		return fmt.Errorf("too many rich-text nodes")
	}
	for id := range itemIDs {
		if seen[id] {
			return fmt.Errorf("duplicate block or list item ID")
		}
	}
	return nil
}

func (d *listDecoder) prepareList(raw json.RawMessage, depth int) (*List, error) {
	if depth > maxListDepth {
		return nil, fmt.Errorf("list depth exceeds %d", maxListDepth)
	}
	var attrs struct {
		Ordered  *bool             `json:"ordered"`
		Start    json.RawMessage   `json:"start"`
		Reversed json.RawMessage   `json:"reversed"`
		Type     json.RawMessage   `json:"type"`
		Items    []json.RawMessage `json:"items"`
	}
	if err := decodeObject(raw, &attrs); err != nil || attrs.Ordered == nil || attrs.Items == nil {
		return nil, fmt.Errorf("expected an ordered boolean and items array")
	}
	if len(attrs.Items) > maxListItems-len(d.ids) {
		return nil, fmt.Errorf("too many list items")
	}
	if !*attrs.Ordered && (attrs.Start != nil || attrs.Reversed != nil || attrs.Type != nil) {
		return nil, fmt.Errorf("start, reversed and type apply only to ordered lists")
	}
	list := &List{Ordered: *attrs.Ordered, Items: make([]ListItem, 0, len(attrs.Items))}
	if attrs.Start != nil {
		if err := json.Unmarshal(attrs.Start, &list.Start); err != nil || list.Start == nil {
			return nil, fmt.Errorf("start: expected a signed 32-bit integer")
		}
	}
	if attrs.Reversed != nil {
		var reversed *bool
		if err := json.Unmarshal(attrs.Reversed, &reversed); err != nil || reversed == nil {
			return nil, fmt.Errorf("reversed: expected a boolean")
		}
		list.Reversed = *reversed
	}
	if attrs.Type != nil {
		if err := json.Unmarshal(attrs.Type, &list.Type); err != nil {
			return nil, fmt.Errorf("type: invalid ordered list marker")
		}
		switch list.Type {
		case "1", "a", "A", "i", "I":
		default:
			return nil, fmt.Errorf("type: invalid ordered list marker")
		}
	}
	for index, rawItem := range attrs.Items {
		item, err := d.prepareItem(rawItem, depth)
		if err != nil {
			return nil, fmt.Errorf("items[%d]: %w", index, err)
		}
		list.Items = append(list.Items, item)
	}
	return list, nil
}

func (d *listDecoder) prepareItem(raw json.RawMessage, depth int) (ListItem, error) {
	var node struct {
		ID      uuid.UUID         `json:"id"`
		Content []json.RawMessage `json:"content"`
		List    json.RawMessage   `json:"list"`
	}
	if err := decodeObject(raw, &node); err != nil || node.ID == uuid.Nil || node.Content == nil {
		return ListItem{}, fmt.Errorf("expected a nonzero UUID and content array")
	}
	if d.ids[node.ID] {
		return ListItem{}, fmt.Errorf("duplicate list item ID")
	}
	if len(d.ids) == maxListItems {
		return ListItem{}, fmt.Errorf("too many list items")
	}
	if d.remaining == 0 {
		return ListItem{}, fmt.Errorf("too many rich-text nodes")
	}
	d.ids[node.ID] = true
	d.remaining--

	if len(d.ids) > 1 {
		d.text.WriteByte('\n')
	}
	runs, err := prepareRuns(node.Content, &d.remaining, &d.text)
	if err != nil {
		return ListItem{}, err
	}
	item := ListItem{ID: node.ID.String(), Runs: runs}
	if node.List != nil {
		if d.remaining == 0 {
			return ListItem{}, fmt.Errorf("too many rich-text nodes")
		}
		d.remaining--
		item.List, err = d.prepareList(node.List, depth+1)
		if err != nil {
			return ListItem{}, fmt.Errorf("list: %w", err)
		}
	}
	return item, nil
}
