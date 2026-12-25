package storage

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/google/uuid"
)

// Check the minimum occurrence count when accepting a definition. Retained
// schemas must still be readable so operators can correct an old definition.
func validateNewFields(fields []FieldDefinition) error {
	if err := validateFields(fields); err != nil {
		return err
	}
	children := make(map[uuid.UUID][]FieldDefinition)
	for _, field := range fields {
		children[field.ParentID] = append(children[field.ParentID], field)
	}
	if minimumFieldValues(children, uuid.Nil) > MaxFieldValues {
		return fmt.Errorf("%w: required fields exceed the limit of %d values per draft", ErrInvalid, MaxFieldValues)
	}
	return nil
}

// Count only unconditional branches. Row limits have already been checked
// against MaxFieldValues. Saturate every subtree so a deep product cannot
// overflow, even on 32-bit platforms.
func minimumFieldValues(children map[uuid.UUID][]FieldDefinition, parent uuid.UUID) int {
	total := 0
	for _, field := range children[parent] {
		if field.Conditions != "" {
			continue
		}
		rows := field.MinRows
		if field.Required {
			rows = max(1, rows)
		}
		if rows == 0 {
			continue
		}
		if field.OneLayout {
			total += minimumFlexibleValues(children, field.ID, rows)
		} else {
			total += rows * (1 + minimumFieldValues(children, field.ID))
		}
		if total > MaxFieldValues {
			return MaxFieldValues + 1
		}
	}
	return total
}

func minimumFlexibleValues(children map[uuid.UUID][]FieldDefinition, list uuid.UUID, rows int) int {
	type option struct{ cost, capacity int }
	var options []option
	total := 0
	for _, layout := range children[list] {
		// A flexible row consumes the row itself and its layout wrapper.
		cost, required := 2, 0
		if layout.Conditions == "" {
			cost += minimumFieldValues(children, layout.ID)
			required = layout.LayoutMinRows
		}
		total += required * cost
		if total > MaxFieldValues {
			return MaxFieldValues + 1
		}
		rows -= required
		capacity := layout.LayoutMaxRows
		if capacity == 0 {
			capacity = MaxFieldValues
		}
		options = append(options, option{cost, capacity - required})
	}
	// Meet the remaining list minimum with the least expensive layouts first.
	slices.SortFunc(options, func(a, b option) int { return cmp.Compare(a.cost, b.cost) })
	for _, layout := range options {
		if rows <= 0 {
			break
		}
		count := min(rows, layout.capacity)
		rows -= count
		total += count * layout.cost
		if total > MaxFieldValues {
			return MaxFieldValues + 1
		}
	}
	return total
}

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
		row := values[id]
		rowDef := defs[row.FieldID]
		parent := uuid.Nil
		if row.ParentID != nil {
			parent = *row.ParentID
		}
		if len(selected) != 1 || selected[0].State != "container" {
			return nil, fieldValidationError(id, rowDef.ID, rowDef.Key, parent, "choose exactly one layout per flexible row")
		}
		layout := defs[selected[0].FieldID]
		if layout.LayoutMinRows == 0 && layout.LayoutMaxRows == 0 {
			continue
		}
		if counts == nil {
			counts = make(map[fieldOccurrence]int)
		}
		key := fieldOccurrence{parent, layout.ID}
		counts[key]++
		if layout.LayoutMaxRows > 0 && counts[key] > layout.LayoutMaxRows {
			return nil, fieldValidationError(selected[0].ID, layout.ID, layout.Key, parent, fmt.Sprintf("flexible layout exceeds maximum of %d rows", layout.LayoutMaxRows))
		}
	}
	return counts, nil
}
