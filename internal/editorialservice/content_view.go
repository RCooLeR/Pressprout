package editorialservice

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// ContentMatch locates one text occurrence inside an article for get_article(find=...).
type ContentMatch struct {
	ValueID  *uuid.UUID `json:"value_id,omitempty"`
	FieldID  *uuid.UUID `json:"field_id,omitempty"`
	FieldKey string     `json:"field_key,omitempty"`
	BlockID  *uuid.UUID `json:"block_id,omitempty"`
	Path     string     `json:"path"`
	Kind     string     `json:"kind"`
	Snippet  string     `json:"snippet"`
}

// BlockLookup holds one rendered block together with its list key and position.
type BlockLookup struct {
	FieldKey string
	Index    int
	Block    map[string]any
}

var reservedContentKeys = map[string]bool{
	"etag": true, "can_edit": true, "content_id": true, "type_id": true,
	"locale": true, "title": true, "slug": true, "body": true, "fields": true, "public_url": true,
	"draft_revision": true, "path": true, "published_revision": true, "term_ids": true,
}

type contentTree struct {
	defs     map[uuid.UUID]storage.FieldDefinition
	byID     map[uuid.UUID]storage.FieldValue
	children map[uuid.UUID][]storage.FieldValue
}

func newContentTree(defs []storage.FieldDefinition, values []storage.FieldValue) contentTree {
	tree := contentTree{
		defs:     make(map[uuid.UUID]storage.FieldDefinition, len(defs)),
		byID:     make(map[uuid.UUID]storage.FieldValue, len(values)),
		children: make(map[uuid.UUID][]storage.FieldValue),
	}
	for _, f := range defs {
		tree.defs[f.ID] = f
	}
	for _, v := range values {
		tree.byID[v.ID] = v
		parent := parentUUID(v.ParentID)
		tree.children[parent] = append(tree.children[parent], v)
	}
	for parent, list := range tree.children {
		slices.SortStableFunc(list, func(a, b storage.FieldValue) int {
			return cmp.Compare(a.Ordinal, b.Ordinal)
		})
		tree.children[parent] = list
	}
	return tree
}

func (t contentTree) fieldKey(fieldID uuid.UUID) string {
	if f, ok := t.defs[fieldID]; ok && f.Key != "" {
		return f.Key
	}
	return fieldID.String()
}

func renderScalarValue(v storage.FieldValue) map[string]any {
	out := map[string]any{"id": v.ID}
	if v.State == "null" {
		out["null"] = true
		return out
	}
	switch v.Kind {
	case "text":
		if v.Text != nil {
			out["text"] = *v.Text
		}
	case "integer":
		if v.Integer != nil {
			out["integer"] = *v.Integer
		}
	case "decimal":
		if v.Decimal != nil {
			out["decimal"] = *v.Decimal
		}
	case "price":
		if v.Decimal != nil {
			out["decimal"] = *v.Decimal
		}
		if v.Currency != nil {
			out["currency"] = *v.Currency
		}
	case "boolean":
		if v.Boolean != nil {
			out["boolean"] = *v.Boolean
		}
	case "date":
		if v.Date != nil {
			out["date"] = *v.Date
		}
	case "instant":
		if v.Instant != nil {
			out["instant"] = v.Instant.UTC().Format(time.RFC3339Nano)
		}
	case "reference":
		if v.Reference != nil {
			out["reference"] = *v.Reference
		}
	case "json":
		if len(v.JSON) > 0 {
			out["json"] = v.JSON
		}
	}
	return out
}

func (t contentTree) renderChildrenMap(parentID uuid.UUID, reserved map[string]bool) map[string]any {
	siblings := t.children[parentID]
	if len(siblings) == 0 {
		return nil
	}
	// Group siblings by FieldID while preserving first-seen ordinal order.
	var order []uuid.UUID
	grouped := make(map[uuid.UUID][]storage.FieldValue)
	for _, v := range siblings {
		if _, seen := grouped[v.FieldID]; !seen {
			order = append(order, v.FieldID)
		}
		grouped[v.FieldID] = append(grouped[v.FieldID], v)
	}
	out := make(map[string]any)
	var extra map[string]any
	put := func(key string, val any) {
		if reserved[key] {
			if extra == nil {
				extra = make(map[string]any)
			}
			extra[key] = val
			return
		}
		out[key] = val
	}
	for _, fid := range order {
		items := grouped[fid]
		def := t.defs[fid]
		key := t.fieldKey(fid)
		switch {
		case def.Kind == "container" && def.OneLayout:
			var blocks []map[string]any
			for _, row := range items {
				if row.State != "container" {
					continue
				}
				if rendered := t.renderFlexibleRow(row); rendered != nil {
					blocks = append(blocks, rendered)
				}
			}
			if len(blocks) > 0 {
				put(key, blocks)
			}
		case def.Kind == "container" && def.MaxRows == 1:
			for _, row := range items {
				if row.State != "container" {
					continue
				}
				if rendered := t.renderContainer(row, false); rendered != nil {
					put(key, rendered)
					break
				}
			}
		case def.Kind == "container":
			var rows []map[string]any
			for _, row := range items {
				if row.State != "container" {
					continue
				}
				if rendered := t.renderContainer(row, false); rendered != nil {
					rows = append(rows, rendered)
				}
			}
			if len(rows) > 0 {
				put(key, rows)
			}
		case def.ReferenceList:
			var refs []map[string]any
			for _, item := range items {
				if item.State == "null" {
					continue
				}
				refs = append(refs, renderScalarValue(item))
			}
			if len(refs) > 0 {
				put(key, refs)
			}
		default:
			if len(items) == 1 {
				put(key, renderScalarValue(items[0]))
			} else if len(items) > 1 {
				arr := make([]map[string]any, 0, len(items))
				for _, item := range items {
					arr = append(arr, renderScalarValue(item))
				}
				put(key, arr)
			}
		}
	}
	if len(extra) > 0 {
		out["fields"] = extra
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (t contentTree) renderFlexibleRow(row storage.FieldValue) map[string]any {
	layouts := t.children[row.ID]
	if len(layouts) != 1 || layouts[0].State != "container" {
		return t.renderContainer(row, true)
	}
	layoutVal := layouts[0]
	return t.renderContainer(layoutVal, true)
}

func (t contentTree) renderContainer(c storage.FieldValue, keepEmpty bool) map[string]any {
	reserved := map[string]bool{"id": true, "layout": true, "fields": true}
	childFields := t.renderChildrenMap(c.ID, reserved)
	if len(childFields) == 0 && !keepEmpty {
		return nil
	}
	obj := make(map[string]any, len(childFields)+2)
	obj["id"] = c.ID
	if c.Layout != nil && *c.Layout != "" {
		obj["layout"] = *c.Layout
	}
	for k, v := range childFields {
		obj[k] = v
	}
	return obj
}

func hasNonEmptyBody(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("[]")) || bytes.Equal(trimmed, []byte("{}")) {
		return false
	}
	var doc struct {
		Format string            `json:"format"`
		Blocks []json.RawMessage `json:"blocks"`
		SEO    json.RawMessage   `json:"seo"`
		Sticky bool              `json:"sticky"`
	}
	if json.Unmarshal(trimmed, &doc) == nil && doc.Format == "pressprout.blocks" {
		if len(doc.Blocks) == 0 && !doc.Sticky && (len(bytes.TrimSpace(doc.SEO)) == 0 || bytes.Equal(bytes.TrimSpace(doc.SEO), []byte("null")) || bytes.Equal(bytes.TrimSpace(doc.SEO), []byte("{}"))) {
			return false
		}
	}
	return true
}

// BuildContentView renders an article in the compact view=content shape:
// field keys from the active schema, IDs only where editable/targetable, and no empty containers.
func BuildContentView(etag string, canEdit *bool, result storage.EditorialDraftResult) map[string]any {
	tree := newContentTree(result.Fields, result.Snapshot.Values)
	out := map[string]any{
		"etag":       etag,
		"content_id": result.Status.ContentID,
		"type_id":    result.Status.TypeID,
		"locale":     result.Status.Locale,
		"title":      result.Snapshot.Title,
		"slug":       result.Snapshot.Slug,
	}
	if canEdit != nil {
		out["can_edit"] = *canEdit
	}
	if result.Status.PublicURL != "" {
		out["public_url"] = result.Status.PublicURL
	}
	// What a request to publish needs, so that it takes no second read.
	out["draft_revision"] = result.Status.DraftRevision
	if result.Status.Path != nil {
		out["path"] = *result.Status.Path
	}
	if result.Status.PublishedRevision != nil {
		out["published_revision"] = *result.Status.PublishedRevision
	}
	if len(result.Snapshot.TermIDs) > 0 {
		out["term_ids"] = result.Snapshot.TermIDs
	}
	if hasNonEmptyBody(result.Snapshot.Body) {
		out["body"] = result.Snapshot.Body
	}
	for k, v := range tree.renderChildrenMap(uuid.Nil, reservedContentKeys) {
		out[k] = v
	}
	return out
}

// BuildBlockView extracts one rendered block container by its ID (matching either
// a OneLayout's layout wrapper ID or its enclosing row ID, or any container ID).
func BuildBlockView(result storage.EditorialDraftResult, blockID uuid.UUID) (BlockLookup, bool) {
	tree := newContentTree(result.Fields, result.Snapshot.Values)
	v, ok := tree.byID[blockID]
	if !ok || v.State != "container" {
		return BlockLookup{}, false
	}
	target := v
	rowForIndex := v
	def := tree.defs[v.FieldID]
	if def.OneLayout {
		// Caller passed the enclosing flexible row ID; unwrap to its layout child.
		layouts := tree.children[v.ID]
		if len(layouts) == 1 && layouts[0].State == "container" {
			target = layouts[0]
		}
	} else if v.ParentID != nil {
		if parentVal, ok := tree.byID[*v.ParentID]; ok && tree.defs[parentVal.FieldID].OneLayout {
			rowForIndex = parentVal
		}
	}
	listKey := tree.fieldKey(rowForIndex.FieldID)
	listParent := parentUUID(rowForIndex.ParentID)
	idx := 0
	for _, sib := range tree.children[listParent] {
		if sib.FieldID != rowForIndex.FieldID {
			continue
		}
		if sib.ID == rowForIndex.ID {
			break
		}
		idx++
	}
	return BlockLookup{
		FieldKey: listKey,
		Index:    idx,
		Block:    tree.renderContainer(target, true),
	}, true
}

// FindInDraft performs a case-insensitive substring search across title, slug,
// native body, and custom field values, optionally narrowed to one block subtree.
func FindInDraft(result storage.EditorialDraftResult, query string, scopeBlock *uuid.UUID) ([]ContentMatch, bool) {
	needle := strings.ToLower(query)
	tree := newContentTree(result.Fields, result.Snapshot.Values)

	var matches []ContentMatch
	var allowed map[uuid.UUID]bool
	if scopeBlock != nil {
		v, ok := tree.byID[*scopeBlock]
		if !ok || v.State != "container" {
			return nil, false
		}
		allowed = make(map[uuid.UUID]bool)
		stack := []uuid.UUID{v.ID}
		for len(stack) > 0 {
			curr := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			allowed[curr] = true
			for _, ch := range tree.children[curr] {
				stack = append(stack, ch.ID)
			}
		}
	}

	if scopeBlock == nil {
		if snippet, ok := matchSnippet(result.Snapshot.Title, needle); ok {
			matches = append(matches, ContentMatch{Path: "title", Kind: "title", Snippet: snippet})
		}
		if snippet, ok := matchSnippet(result.Snapshot.Slug, needle); ok {
			matches = append(matches, ContentMatch{Path: "slug", Kind: "slug", Snippet: snippet})
		}
		if hasNonEmptyBody(result.Snapshot.Body) {
			var doc any
			if json.Unmarshal(result.Snapshot.Body, &doc) == nil {
				searchJSONStrings(doc, "body", needle, &matches)
			}
		}
	}

	var walk func(parentID uuid.UUID, prefix string, topBlock *uuid.UUID)
	walk = func(parentID uuid.UUID, prefix string, topBlock *uuid.UUID) {
		siblings := tree.children[parentID]
		counts := make(map[uuid.UUID]int)
		for _, v := range siblings {
			def := tree.defs[v.FieldID]
			key := tree.fieldKey(v.FieldID)
			idx := counts[v.FieldID]
			counts[v.FieldID] = idx + 1

			if v.State == "container" {
				if def.OneLayout {
					layouts := tree.children[v.ID]
					if len(layouts) == 1 && layouts[0].State == "container" {
						lv := layouts[0]
						layoutName := tree.fieldKey(lv.FieldID)
						if lv.Layout != nil && *lv.Layout != "" {
							layoutName = *lv.Layout
						}
						nextPath := joinPath(prefix, fmt.Sprintf("%s[%d].%s", key, idx, layoutName))
						blockRef := topBlock
						if blockRef == nil {
							id := lv.ID
							blockRef = &id
						}
						walk(lv.ID, nextPath, blockRef)
						continue
					}
				}
				segment := key
				if def.MaxRows != 1 {
					segment = fmt.Sprintf("%s[%d]", key, idx)
				}
				nextPath := joinPath(prefix, segment)
				blockRef := topBlock
				if blockRef == nil {
					id := v.ID
					blockRef = &id
				}
				walk(v.ID, nextPath, blockRef)
				continue
			}

			if allowed != nil && !allowed[v.ID] {
				continue
			}
			text := scalarSearchText(v)
			if text == "" {
				continue
			}
			if snippet, ok := matchSnippet(text, needle); ok {
				segment := key
				if def.ReferenceList {
					segment = fmt.Sprintf("%s[%d]", key, idx)
				}
				vid := v.ID
				fid := v.FieldID
				matches = append(matches, ContentMatch{
					ValueID:  &vid,
					FieldID:  &fid,
					FieldKey: key,
					BlockID:  cloneUUIDPtr(topBlock),
					Path:     joinPath(prefix, segment),
					Kind:     v.Kind,
					Snippet:  snippet,
				})
			}
		}
	}
	walk(uuid.Nil, "", nil)
	if matches == nil {
		matches = []ContentMatch{}
	}
	return matches, true
}

func joinPath(prefix, segment string) string {
	if prefix == "" {
		return segment
	}
	return prefix + "." + segment
}

func scalarSearchText(v storage.FieldValue) string {
	if v.State != "scalar" {
		return ""
	}
	switch v.Kind {
	case "text":
		if v.Text != nil {
			return *v.Text
		}
	case "integer":
		if v.Integer != nil {
			return strconv.FormatInt(*v.Integer, 10)
		}
	case "decimal":
		if v.Decimal != nil {
			return *v.Decimal
		}
	case "price":
		if v.Decimal != nil && v.Currency != nil {
			return *v.Decimal + " " + *v.Currency
		}
		if v.Decimal != nil {
			return *v.Decimal
		}
	case "boolean":
		if v.Boolean != nil {
			return strconv.FormatBool(*v.Boolean)
		}
	case "date":
		if v.Date != nil {
			return *v.Date
		}
	case "instant":
		if v.Instant != nil {
			return v.Instant.UTC().Format(time.RFC3339Nano)
		}
	case "reference":
		if v.Reference != nil {
			return v.Reference.String()
		}
	case "json":
		return string(v.JSON)
	}
	return ""
}

func searchJSONStrings(node any, path, needle string, matches *[]ContentMatch) {
	switch val := node.(type) {
	case string:
		if snippet, ok := matchSnippet(val, needle); ok {
			*matches = append(*matches, ContentMatch{Path: path, Kind: "body", Snippet: snippet})
		}
	case []any:
		for i, item := range val {
			searchJSONStrings(item, fmt.Sprintf("%s[%d]", path, i), needle, matches)
		}
	case map[string]any:
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			searchJSONStrings(val[k], path+"."+k, needle, matches)
		}
	}
}

// matchSnippet returns a rune-safe window around the first case-insensitive match.
func matchSnippet(text, lowerNeedle string) (string, bool) {
	if lowerNeedle == "" || text == "" {
		return "", false
	}
	lowerText := strings.ToLower(text)
	byteIdx := strings.Index(lowerText, lowerNeedle)
	if byteIdx < 0 {
		return "", false
	}
	// Map byte offset in lowerText to rune index so Unicode case folding never
	// slices in the middle of a UTF-8 code point in the original text.
	matchRuneStart := utf8.RuneCountInString(lowerText[:byteIdx])
	matchRuneLen := utf8.RuneCountInString(lowerNeedle)
	runes := []rune(text)
	if matchRuneStart > len(runes) {
		matchRuneStart = len(runes)
	}
	const contextRunes = 60
	start := max(0, matchRuneStart-contextRunes)
	end := min(len(runes), matchRuneStart+matchRuneLen+contextRunes)
	var b strings.Builder
	if start > 0 {
		b.WriteString("…")
	}
	b.WriteString(string(runes[start:end]))
	if end < len(runes) {
		b.WriteString("…")
	}
	return b.String(), true
}
