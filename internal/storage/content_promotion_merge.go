package storage

import (
	"bytes"
	"cmp"
	"encoding/json"
	"maps"
	"slices"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

type contentPromotionMerge struct {
	// Documentation can explicitly reset a Desk-only edit to unchanged source.
	// Existing content promotion keeps this opt-in disabled.
	allowLocalReset bool
	includeExcerpts bool
	choices         map[string]string
	used            map[string]bool
	inherited       map[string]bool
	overrides       []string
	changes         []ContentPromotionChange
	conflicts       []string
}

func (merge *contentPromotionMerge) choose(path string, old, incoming, local json.RawMessage) json.RawMessage {
	sourceChanged, localChanged := !bytes.Equal(old, incoming), !bytes.Equal(old, local)
	if !sourceChanged && !localChanged {
		return local
	}
	resolution := "local"
	result := local
	switch {
	case merge.allowLocalReset && localChanged && merge.choices[path] == "source":
		merge.used[path] = true
		resolution, result = "source", incoming
	case sourceChanged && merge.choices[path] == "local":
		merge.used[path] = true
	case sourceChanged && merge.choices[path] == "source":
		merge.used[path] = true
		resolution, result = "source", incoming
	case sourceChanged && !localChanged:
		resolution, result = "source", incoming
	case sourceChanged && bytes.Equal(incoming, local):
		resolution = "same"
	case sourceChanged && merge.inherited[path]:
		// A previously accepted local override stays local until the
		// receiving editor explicitly elects to take the source change.
	case sourceChanged:
		resolution = "conflict"
		merge.conflicts = append(merge.conflicts, "concurrent_change:"+path)
	}
	if resolution == "local" && !bytes.Equal(result, incoming) {
		merge.overrides = append(merge.overrides, path)
	}
	change := ContentPromotionChange{Path: path, SourceChanged: sourceChanged, LocalChanged: localChanged, Resolution: resolution}
	if (merge.includeExcerpts || resolution == "conflict") && sourceChanged && !bytes.Equal(incoming, local) {
		left, right := promotionText(local), promotionText(incoming)
		start := 0
		for start < len(left) && start < len(right) && left[start] == right[start] {
			start++
		}
		// Include context on both sides of the first difference, aligned
		// to the same rune boundary even for multi-byte characters.
		for start > 0 && (start == len(left) || start == len(right) || left[start]&0xc0 == 0x80 || right[start]&0xc0 == 0x80) {
			start--
		}
		for count := 0; start > 0 && count < 100; start-- {
			if left[start-1]&0xc0 != 0x80 {
				count++
			}
		}
		change.LocalExcerpt = promotionExcerpt(left, start)
		change.IncomingExcerpt = promotionExcerpt(right, start)
	}
	merge.changes = append(merge.changes, change)
	return result
}

func promotionText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "null"
	}
	value := string(raw)
	if raw[0] == '"' {
		var decoded string
		if json.Unmarshal(raw, &decoded) == nil && decoded != "" {
			value = decoded
		}
	}
	return value
}

func promotionExcerpt(value string, start int) string {
	prefix := ""
	if start > 0 {
		prefix = "…"
		value = value[start:]
	}
	count := 0
	for i := range value {
		if count == 400 {
			return prefix + value[:i] + "\u2026"
		}
		count++
	}
	return prefix + value
}

func rawPromotionValue(value any) json.RawMessage {
	raw, _ := json.Marshal(value)
	return raw
}

func normalizePromotionDocument(doc ContentPromotionDocument) (ContentPromotionDocument, error) {
	if len(doc.Title) > 1024 || len(doc.Slug) > 512 || !portableText(doc.Title) || !portableText(doc.Slug) {
		return ContentPromotionDocument{}, ErrInvalid
	}
	body, err := validatedJSON(doc.Body)
	if err != nil {
		return ContentPromotionDocument{}, err
	}
	doc.Body = body
	return doc, nil
}

func (merge *contentPromotionMerge) documents(base, incoming, local ContentPromotionDocument, fields []FieldDefinition) (ContentPromotionDocument, error) {
	var result ContentPromotionDocument
	for _, part := range []struct {
		name                  string
		dst                   *string
		base, incoming, local string
	}{
		{"title", &result.Title, base.Title, incoming.Title, local.Title},
		{"slug", &result.Slug, base.Slug, incoming.Slug, local.Slug},
	} {
		selected := merge.choose(part.name, rawPromotionValue(part.base), rawPromotionValue(part.incoming), rawPromotionValue(part.local))
		if err := json.Unmarshal(selected, part.dst); err != nil {
			return ContentPromotionDocument{}, err
		}
	}
	result.Body = merge.bodies(base.Body, incoming.Body, local.Body)
	if incoming.Assignments != nil {
		if base.Assignments == nil {
			base.Assignments = &ContentPromotionAssignments{}
		}
		result.Assignments = new(ContentPromotionAssignments)
		featured := merge.choose("featured_image_version_id", rawPromotionValue(base.Assignments.FeaturedImage),
			rawPromotionValue(incoming.Assignments.FeaturedImage), rawPromotionValue(local.Assignments.FeaturedImage))
		if err := json.Unmarshal(featured, &result.Assignments.FeaturedImage); err != nil {
			return result, err
		}
		terms := merge.choose("term_ids", rawPromotionValue(base.Assignments.Terms), rawPromotionValue(incoming.Assignments.Terms),
			rawPromotionValue(local.Assignments.Terms))
		if err := json.Unmarshal(terms, &result.Assignments.Terms); err != nil {
			return result, err
		}
	}
	// A field's nested occurrences move together so a partial merge never
	// leaves a child referencing a deleted parent occurrence.
	root := promotionFieldRoots(fields)
	group := func(doc ContentPromotionDocument) map[uuid.UUID][]FieldValue {
		groups := make(map[uuid.UUID][]FieldValue)
		for _, value := range doc.Values {
			id := root[value.FieldID]
			groups[id] = append(groups[id], value)
		}
		return groups
	}
	before, next, current := group(base), group(incoming), group(local)
	for _, field := range fields {
		if field.ParentID != uuid.Nil {
			continue
		}
		old, source, here := before[field.ID], next[field.ID], current[field.ID]
		localValue := promotionFieldValue(here)
		selected := merge.choose("field."+field.ID.String(), promotionFieldValue(old), promotionFieldValue(source), localValue)
		if bytes.Equal(selected, localValue) {
			result.Values = append(result.Values, here...)
		} else {
			result.Values = append(result.Values, source...)
		}
	}
	rankPromotionRoots(result.Values, true)
	for _, path := range slices.Sorted(maps.Keys(merge.choices)) {
		if !merge.used[path] {
			merge.conflicts = append(merge.conflicts, "unknown_or_unchanged_choice:"+path)
		}
	}
	return result, nil
}

// A root occurrence's absolute ordinal includes other fields. Compare its rank
// within its own field so a previous merge does not create a local override.
func promotionFieldValue(values []FieldValue) json.RawMessage {
	group := slices.Clone(values)
	rankPromotionRoots(group, false)
	return rawPromotionValue(group)
}

// Only root siblings can collide across independently chosen field trees.
// Keep nested ordinals and break root ties in schema order.
func rankPromotionRoots(values []FieldValue, onlyCollisions bool) {
	var roots []int
	for i := range values {
		if values[i].ParentID == nil {
			roots = append(roots, i)
		}
	}
	slices.SortStableFunc(roots, func(i, j int) int { return cmp.Compare(values[i].Ordinal, values[j].Ordinal) })
	if onlyCollisions {
		collision := false
		for j := 1; j < len(roots); j++ {
			if values[roots[j]].Ordinal == values[roots[j-1]].Ordinal {
				collision = true
				break
			}
		}
		if !collision {
			return
		}
	}
	for rank, i := range roots {
		values[i].Ordinal = int64(rank)
	}
}

func promotionFieldRoots(fields []FieldDefinition) map[uuid.UUID]uuid.UUID {
	root := make(map[uuid.UUID]uuid.UUID, len(fields))
	parents := make(map[uuid.UUID]uuid.UUID, len(fields))
	for _, field := range fields {
		parents[field.ID] = field.ParentID
	}
	for _, field := range fields {
		id := field.ID
		for parent := parents[id]; parent != uuid.Nil; parent = parents[id] {
			id = parent
		}
		root[field.ID] = id
	}
	return root
}

type contentPromotionBlocks struct {
	meta   map[string]json.RawMessage
	blocks map[string]json.RawMessage
	order  []string
}

func splitPromotionBlocks(raw json.RawMessage) (contentPromotionBlocks, bool) {
	var view contentPromotionBlocks
	if json.Unmarshal(raw, &view.meta) != nil || string(view.meta["format"]) != "\"pressprout.blocks\"" {
		return view, false
	}
	var blocks []json.RawMessage
	if json.Unmarshal(view.meta["blocks"], &blocks) != nil || blocks == nil || len(blocks) > content.MaxConfigurableBlocks {
		return view, false
	}
	delete(view.meta, "blocks")
	view.blocks = make(map[string]json.RawMessage, len(blocks))
	view.order = make([]string, 0, len(blocks))
	for _, block := range blocks {
		var identity struct {
			ID uuid.UUID `json:"id"`
		}
		if json.Unmarshal(block, &identity) != nil || identity.ID == uuid.Nil {
			return view, false
		}
		id := identity.ID.String()
		if _, exists := view.blocks[id]; exists {
			return view, false
		}
		view.order = append(view.order, id)
		view.blocks[id] = block
	}
	return view, true
}

func (merge *contentPromotionMerge) bodies(base, incoming, local json.RawMessage) json.RawMessage {
	before, validBase := splitPromotionBlocks(base)
	next, validIncoming := splitPromotionBlocks(incoming)
	current, validLocal := splitPromotionBlocks(local)
	if !validBase || !validIncoming || !validLocal {
		return merge.choose("body", base, incoming, local)
	}
	ids := make(map[string]json.RawMessage, len(before.blocks)+len(next.blocks)+len(current.blocks))
	maps.Copy(ids, before.blocks)
	maps.Copy(ids, next.blocks)
	maps.Copy(ids, current.blocks)
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		ids[id] = merge.choose("body.blocks."+id, before.blocks[id], next.blocks[id], current.blocks[id])
	}
	var order []string
	_ = json.Unmarshal(merge.choose("body.order", rawPromotionValue(before.order), rawPromotionValue(next.order), rawPromotionValue(current.order)), &order)
	blocks := make([]json.RawMessage, 0, len(ids))
	for _, sequence := range [][]string{order, next.order, current.order} {
		for _, id := range sequence {
			if block := ids[id]; block != nil {
				blocks = append(blocks, block)
				delete(ids, id)
			}
		}
	}
	var meta map[string]json.RawMessage
	_ = json.Unmarshal(merge.choose("body.meta", rawPromotionValue(before.meta), rawPromotionValue(next.meta), rawPromotionValue(current.meta)), &meta)
	meta["blocks"] = rawPromotionValue(blocks)
	return rawPromotionValue(meta)
}
