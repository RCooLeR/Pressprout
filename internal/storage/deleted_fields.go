package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// Deleting a field takes it out of a type and out of every revision that is
// saved from then on. Earlier revisions keep its values: each names the version
// of the type that it was saved with, and those versions stay. They also show
// which identifiers were in use, so a deleted one never gets another meaning.

// deletionConflicts explains why fields cannot be deleted. The deletion itself
// changes no page: whatever visitors, filters or the search could still see has
// to be switched off first, and that can be undone.
func deletionConflicts(base, target []FieldDefinition, deleted []uuid.UUID) error {
	fields := make(map[uuid.UUID]FieldDefinition, len(base))
	for _, field := range base {
		fields[field.ID] = field
	}
	kept := make(map[uuid.UUID]bool, len(target))
	for _, field := range target {
		kept[field.ID] = true
	}
	for _, id := range deleted {
		field, exists := fields[id]
		switch {
		case !exists:
			return fmt.Errorf("%w: a field to delete is not part of this type", ErrInvalid)
		case kept[id]:
			return fmt.Errorf("%w: field %q is both kept and deleted", ErrInvalid, field.Key)
		case !field.Retired:
			return fmt.Errorf("%w: retire field %q before deleting it", ErrInvalid, field.Key)
		}
	}
	for _, field := range base {
		if kept[field.ID] {
			continue
		}
		root, visible := field, field.VisibleInTheme()
		for !slices.Contains(deleted, root.ID) {
			parent, nested := fields[root.ParentID]
			if !nested {
				return nil // Not deleted: fieldConflicts reports it as removed.
			}
			root, visible = parent, visible && parent.VisibleInTheme()
		}
		for parent, nested := fields[root.ParentID]; nested; parent, nested = fields[parent.ParentID] {
			visible = visible && parent.VisibleInTheme()
		}
		switch {
		case visible:
			return fmt.Errorf("%w: make field %q private before deleting it, because pages may still show it", ErrInvalid, field.Key)
		case field.Filterable || field.Searchable:
			return fmt.Errorf("%w: turn the filter and the search of field %q off before deleting it", ErrInvalid, field.Key)
		}
	}
	return nil
}

// withoutDeleted removes the reports about fields that are deleted on purpose,
// together with everything inside them.
func withoutDeleted(conflicts []SchemaConflict, base []FieldDefinition, deleted []uuid.UUID) []SchemaConflict {
	parents := make(map[uuid.UUID]uuid.UUID, len(base))
	for _, field := range base {
		parents[field.ID] = field.ParentID
	}
	return slices.DeleteFunc(conflicts, func(conflict SchemaConflict) bool {
		if conflict.Code != "field_removed" || conflict.FieldID == nil {
			return false
		}
		for id := *conflict.FieldID; id != uuid.Nil; id = parents[id] {
			if slices.Contains(deleted, id) {
				return true
			}
		}
		return false
	})
}

// checkFieldIdentifiers refuses a new field with the identifier of a deleted
// one, and the deletion of a field that a form still asks for.
func (s *Store) checkFieldIdentifiers(ctx context.Context, tx *sql.Tx, def TypeDefinition, base []FieldDefinition) error {
	current := make(map[uuid.UUID]bool, len(base))
	for _, field := range base {
		current[field.ID] = true
	}
	next := make(map[uuid.UUID]bool, len(def.Fields))
	for _, field := range def.Fields {
		next[field.ID] = true
		if current[field.ID] {
			continue
		}
		used, err := s.fieldWasUsed(ctx, tx, def.TypeID, field.ID)
		if err != nil {
			return err
		}
		if used {
			return fmt.Errorf("%w: new field %q has the identifier of a deleted field; give it a new one", ErrInvalid, field.Key)
		}
	}
	for _, field := range base {
		if next[field.ID] {
			continue
		}
		var form string
		err := tx.QueryRowContext(ctx, s.bind("SELECT form_key FROM public_forms WHERE site_id=? AND type_id=? AND "+s.jsonText("definition")+" LIKE ? ORDER BY form_key LIMIT 1"),
			s.id(def.SiteID), s.id(def.TypeID), "%"+field.ID.String()+"%").Scan(&form)
		if err == nil {
			return fmt.Errorf("%w: the form %q still asks for field %q", ErrInvalid, form, field.Key)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	return nil
}

// jsonText reads a JSON column as text on every engine.
func (s *Store) jsonText(column string) string {
	if s.engine == PostgreSQL {
		return column + "::text"
	}
	return "CAST(" + column + " AS CHAR)"
}

func (s *Store) fieldWasUsed(ctx context.Context, tx *sql.Tx, typeID, fieldID uuid.UUID) (bool, error) {
	var used bool
	err := tx.QueryRowContext(ctx, s.bind("SELECT EXISTS (SELECT 1 FROM schema_versions WHERE type_id=? AND "+s.jsonText("definition")+" LIKE ?)"),
		s.id(typeID), "%"+fieldID.String()+"%").Scan(&used)
	return used, err
}

// dropDeletedValues leaves out the values of fields that were deleted from the
// type since the caller read the article, and names those fields. A value of a
// field that the type never had stays and fails the validation.
func (s *Store) dropDeletedValues(ctx context.Context, tx *sql.Tx, typeID uuid.UUID, fields []FieldDefinition, values []FieldValue) ([]FieldValue, []uuid.UUID, error) {
	known := make(map[uuid.UUID]FieldDefinition, len(fields))
	for _, field := range fields {
		known[field.ID] = field
	}
	var deleted []uuid.UUID
	for _, value := range values {
		if _, exists := known[value.FieldID]; exists || slices.Contains(deleted, value.FieldID) {
			continue
		}
		used, err := s.fieldWasUsed(ctx, tx, typeID, value.FieldID)
		if err != nil {
			return nil, nil, err
		}
		if !used {
			return values, nil, nil
		}
		deleted = append(deleted, value.FieldID)
	}
	if len(deleted) == 0 {
		return values, nil, nil
	}
	byID := make(map[uuid.UUID]FieldValue, len(values))
	for _, value := range values {
		byID[value.ID] = value
	}
	gone := make(map[uuid.UUID]bool)
	for _, value := range values {
		if _, exists := known[value.FieldID]; exists {
			continue
		}
		gone[value.ID] = true
		// A flexible row consists of its layout. Without it, nothing is left.
		if value.ParentID != nil && known[byID[*value.ParentID].FieldID].OneLayout {
			gone[*value.ParentID] = true
		}
	}
	kept := make([]FieldValue, 0, len(values))
	for _, value := range values {
		drop := gone[value.ID]
		for parent, depth := value.ParentID, 0; !drop && parent != nil && depth <= MaxNestingDepth; depth++ {
			drop = gone[*parent]
			parent = byID[*parent].ParentID
		}
		if !drop {
			kept = append(kept, value)
		}
	}
	slices.SortFunc(deleted, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	return rebaseOrdinals(kept), deleted, nil
}
