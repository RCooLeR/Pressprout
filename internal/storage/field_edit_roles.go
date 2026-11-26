package storage

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"slices"

	"github.com/google/uuid"
)

const maxFieldEditRoles = 256

// FieldEditRoles stores a canonical role set so field definitions remain
// comparable. The zero value leaves editing subject to ancestor restrictions.
type FieldEditRoles string

func NewFieldEditRoles(roles []string) (FieldEditRoles, error) {
	if len(roles) == 0 {
		return "", nil
	}
	if len(roles) > maxFieldEditRoles {
		return "", fmt.Errorf("%w: too many field edit roles", ErrInvalid)
	}
	canonical := slices.Clone(roles)
	slices.Sort(canonical)
	for i, role := range canonical {
		if _, _, err := persistedRole(role); err != nil || i > 0 && role == canonical[i-1] {
			return "", fmt.Errorf("%w: field edit roles must be distinct role IDs", ErrInvalid)
		}
	}
	raw, err := json.Marshal(canonical)
	return FieldEditRoles(raw), err
}

func (r FieldEditRoles) MarshalJSON() ([]byte, error) {
	if r == "" {
		return []byte("null"), nil
	}
	return []byte(r), nil
}

func (r *FieldEditRoles) UnmarshalJSON(raw []byte) error {
	var roles []string
	if len(raw) > 6*maxFieldEditRoles*50 || json.Unmarshal(raw, &roles) != nil || len(roles) == 0 {
		return fmt.Errorf("%w: edit_roles must be a nonempty array of role IDs", ErrInvalid)
	}
	canonical, err := NewFieldEditRoles(roles)
	if err == nil {
		*r = canonical
	}
	return err
}

func (r FieldEditRoles) Roles() ([]string, error) {
	if r == "" {
		return nil, nil
	}
	var roles []string
	if len(r) > maxFieldEditRoles*50 || json.Unmarshal([]byte(r), &roles) != nil {
		return nil, fmt.Errorf("%w: invalid field edit roles", ErrInvalid)
	}
	canonical, err := NewFieldEditRoles(roles)
	if err != nil || canonical != r {
		return nil, fmt.Errorf("%w: field edit roles must use canonical encoding", ErrInvalid)
	}
	return roles, nil
}

func restrictedEditFields(fields []FieldDefinition, role string) map[uuid.UUID]bool {
	return fieldRoleRestrictions(fields, role, false)
}

// HiddenEditorialFields identifies field definitions excluded from the editing
// workspace. An excluded container also excludes its descendants.
func HiddenEditorialFields(fields []FieldDefinition, role string) map[uuid.UUID]bool {
	return fieldRoleRestrictions(fields, role, true)
}

func fieldRoleRestrictions(fields []FieldDefinition, role string, hiddenOnly bool) map[uuid.UUID]bool {
	if role == "admin" {
		return nil
	}
	var denied map[uuid.UUID]bool
	for _, field := range fields {
		if field.EditRoles == "" || hiddenOnly && !field.HideWhenRestricted {
			continue
		}
		roles, err := field.EditRoles.Roles()
		if err != nil || !slices.Contains(roles, role) {
			if denied == nil {
				denied = make(map[uuid.UUID]bool)
			}
			denied[field.ID] = true
		}
	}
	if len(denied) == 0 {
		return nil
	}
	parents := make(map[uuid.UUID]uuid.UUID, len(fields))
	for _, field := range fields {
		parents[field.ID] = field.ParentID
	}
	for _, field := range fields {
		for parent, depth := field.ParentID, 0; parent != uuid.Nil && depth < MaxNestingDepth; parent, depth = parents[parent], depth+1 {
			if denied[parent] {
				denied[field.ID] = true
				break
			}
		}
	}
	return denied
}

// mergeEditableFieldValues protects existing occurrences using the locked
// revision. The caller validates the result against the current field schema.
func mergeEditableFieldValues(fields []FieldDefinition, role string, prior, submitted []FieldValue) ([]FieldValue, error) {
	restricted := restrictedEditFields(fields, role)
	if len(restricted) == 0 {
		return submitted, nil
	}
	if len(submitted) > MaxFieldValues {
		return nil, fmt.Errorf("%w: too many field values", ErrInvalid)
	}
	previous := make(map[uuid.UUID]FieldValue, len(prior))
	for _, value := range prior {
		previous[value.ID] = value
	}
	anchors := make(map[uuid.UUID]bool)
	for _, value := range prior {
		if !restricted[value.FieldID] {
			continue
		}
		for parent, depth := value.ParentID, 0; parent != nil && depth < MaxNestingDepth && !anchors[*parent]; depth++ {
			anchors[*parent] = true
			parent = previous[*parent].ParentID
		}
	}
	seen := make(map[uuid.UUID]bool, len(submitted))
	submittedPositions := make(map[siblingPosition]bool, len(submitted))
	merged := make([]FieldValue, 0, len(submitted))
	for _, value := range submitted {
		priorValue, exists := previous[value.ID]
		if restricted[value.FieldID] || exists && restricted[priorValue.FieldID] {
			if !exists || !sameRestrictedFieldValue(priorValue, value) {
				return nil, ErrForbidden
			}
		} else {
			if anchors[value.ID] && !sameFieldValueAnchor(priorValue, value) {
				return nil, ErrForbidden
			}
			merged = append(merged, value)
		}
		position := editFieldPosition(value)
		if seen[value.ID] || value.Ordinal < 0 || submittedPositions[position] {
			return nil, fmt.Errorf("%w: invalid submitted value identity or sibling order", ErrInvalid)
		}
		seen[value.ID] = true
		submittedPositions[position] = true
	}
	for id := range anchors {
		value := previous[id]
		if !restricted[value.FieldID] && !seen[id] {
			return nil, ErrForbidden
		}
	}
	reserved := make(map[siblingPosition]bool)
	for _, value := range prior {
		if restricted[value.FieldID] {
			reserved[editFieldPosition(value)] = true
			merged = append(merged, value)
		}
	}
	if len(merged) > MaxFieldValues {
		return nil, fmt.Errorf("%w: too many merged field values", ErrInvalid)
	}
	repairEditFieldOrdinals(merged, restricted, reserved)
	return merged, nil
}

// Omitted values still reserve their original slots. Reassign conflicting
// editable positions while preserving the submitted order within each parent.
func repairEditFieldOrdinals(values []FieldValue, restricted map[uuid.UUID]bool, reserved map[siblingPosition]bool) {
	var collisions map[uuid.UUID][]*FieldValue
	for _, value := range values {
		position := editFieldPosition(value)
		if reserved[position] && !restricted[value.FieldID] {
			if collisions == nil {
				collisions = make(map[uuid.UUID][]*FieldValue)
			}
			collisions[position.Parent] = nil
		}
	}
	if len(collisions) == 0 {
		return
	}
	for i := range values {
		value := &values[i]
		position := editFieldPosition(*value)
		if siblings, affected := collisions[position.Parent]; affected && !restricted[value.FieldID] {
			collisions[position.Parent] = append(siblings, value)
		}
	}
	for parent, siblings := range collisions {
		slices.SortFunc(siblings, func(a, b *FieldValue) int { return cmp.Compare(a.Ordinal, b.Ordinal) })
		position := siblingPosition{Parent: parent}
		for i, value := range siblings {
			position.Ordinal = max(position.Ordinal, value.Ordinal)
			// When the proposed positions leave no room, use the lowest free
			// positions for the whole group in the same submitted order.
			if position.Ordinal >= math.MaxInt64-int64(len(values)) {
				position.Ordinal = 0
				for _, sibling := range siblings {
					for reserved[position] {
						position.Ordinal++
					}
					sibling.Ordinal = position.Ordinal
					position.Ordinal++
				}
				break
			}
			for reserved[position] {
				position.Ordinal++
			}
			value.Ordinal = position.Ordinal
			if i < len(siblings)-1 {
				position.Ordinal++
			}
		}
	}
}

func editFieldPosition(value FieldValue) siblingPosition {
	position := siblingPosition{Ordinal: value.Ordinal}
	if value.ParentID != nil {
		position.Parent = *value.ParentID
	}
	return position
}

func sameFieldValueAnchor(a, b FieldValue) bool {
	return a.FieldID == b.FieldID && a.Kind == b.Kind && a.State == b.State &&
		sameProjectionPointer(a.ParentID, b.ParentID) &&
		sameProjectionPointer(a.RowID, b.RowID) &&
		sameProjectionPointer(a.Layout, b.Layout)
}

func sameRestrictedFieldValue(a, b FieldValue) bool {
	if a.Ordinal != b.Ordinal || !sameFieldValueAnchor(a, b) || !sameProjectionPointer(a.Decimal, b.Decimal) {
		return false
	}
	if !bytes.Equal(a.JSON, b.JSON) {
		prior, priorErr := validatedJSON(a.JSON)
		submitted, err := validatedJSON(b.JSON)
		if priorErr != nil || err != nil || !bytes.Equal(prior, submitted) {
			return false
		}
		a.JSON, b.JSON = prior, submitted
	}
	return sameProjectionPayload(a, b)
}
