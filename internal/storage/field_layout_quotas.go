package storage

import (
	"fmt"

	"github.com/google/uuid"
)

type layoutQuotaList struct {
	list    FieldDefinition
	layouts []FieldDefinition
}

func validateLayoutQuotas(fields []FieldDefinition, defs map[uuid.UUID]FieldDefinition) (map[uuid.UUID][]layoutQuotaList, error) {
	type limits struct {
		minimum, capacity int
		unbounded         bool
		layouts           []FieldDefinition
	}
	var bounded map[uuid.UUID]*limits
	for _, choice := range fields {
		minimum, maximum := choice.LayoutMinRows, choice.LayoutMaxRows
		if minimum == 0 && maximum == 0 {
			continue
		}
		if choice.Kind != "container" || !defs[choice.ParentID].OneLayout ||
			minimum < 0 || maximum < 0 || minimum > MaxFieldValues || maximum > MaxFieldValues ||
			(maximum > 0 && minimum > maximum) {
			return nil, fmt.Errorf("%w: invalid flexible layout row limits", ErrInvalid)
		}
		if bounded == nil {
			bounded = make(map[uuid.UUID]*limits)
		}
		if bounded[choice.ParentID] == nil {
			bounded[choice.ParentID] = &limits{}
		}
	}
	if len(bounded) == 0 {
		return nil, nil
	}
	for _, choice := range fields {
		parent := bounded[choice.ParentID]
		if parent == nil {
			continue
		}
		if choice.LayoutMinRows > 0 {
			parent.layouts = append(parent.layouts, choice)
			if choice.Conditions == "" {
				parent.minimum += choice.LayoutMinRows
			}
		}
		parent.capacity += choice.LayoutMaxRows
		parent.unbounded = parent.unbounded || choice.LayoutMaxRows == 0
	}
	byParent := make(map[uuid.UUID][]layoutQuotaList)
	for _, list := range fields {
		l := bounded[list.ID]
		if l == nil {
			continue
		}
		minimum := max(list.MinRows, l.minimum)
		if list.Required {
			minimum = max(minimum, 1)
		}
		if minimum > MaxFieldValues || (list.MaxRows > 0 && minimum > list.MaxRows) ||
			(!l.unbounded && minimum > l.capacity) {
			return nil, fmt.Errorf("%w: flexible layout quotas cannot meet the list row limits", ErrInvalid)
		}
		if len(l.layouts) > 0 {
			byParent[list.ParentID] = append(byParent[list.ParentID], layoutQuotaList{list, l.layouts})
		}
	}
	return byParent, nil
}

func countFlexibleLayouts(rows []uuid.UUID, values map[uuid.UUID]FieldValue, defs map[uuid.UUID]FieldDefinition, children map[uuid.UUID][]FieldValue) (map[fieldOccurrence]int, error) {
	var counts map[fieldOccurrence]int
	for _, id := range rows {
		selected := children[id]
		if len(selected) != 1 || selected[0].State != "container" {
			return nil, fmt.Errorf("%w: choose exactly one layout per flexible row", ErrInvalid)
		}
		layout := defs[selected[0].FieldID]
		if layout.LayoutMinRows == 0 && layout.LayoutMaxRows == 0 {
			continue
		}
		if counts == nil {
			counts = make(map[fieldOccurrence]int)
		}
		parent := uuid.Nil
		if enclosing := values[id].ParentID; enclosing != nil {
			parent = *enclosing
		}
		key := fieldOccurrence{parent, layout.ID}
		counts[key]++
		if layout.LayoutMaxRows > 0 && counts[key] > layout.LayoutMaxRows {
			return nil, fmt.Errorf("%w: flexible layout exceeds its maximum rows", ErrInvalid)
		}
	}
	return counts, nil
}
