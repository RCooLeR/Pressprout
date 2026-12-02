package storage

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"github.com/google/uuid"
)

// VisibleEditorialValues applies today's field policy to both current drafts
// and immutable historical revisions. Field IDs and parentage survive schema
// updates. Types without policies need only a lookup of their active version.
func (s *Store) VisibleEditorialValues(ctx context.Context, site, typ uuid.UUID, role string, values []FieldValue) ([]FieldValue, error) {
	return s.visibleEditorialValues(ctx, s.db, site, typ, role, values)
}

func (s *Store) visibleEditorialValues(ctx context.Context, q rowQueryer, site, typ uuid.UUID, role string, values []FieldValue) ([]FieldValue, error) {
	if len(values) == 0 || role == "admin" {
		return values, nil
	}
	var raw []byte
	err := q.QueryRowContext(ctx, s.bind(`SELECT CASE WHEN v.has_editorial_field_roles THEN v.definition END
		FROM content_types t JOIN schema_versions v
		ON v.type_id=t.type_id AND v.schema_version=t.active_schema_version
		WHERE t.site_id=? AND t.type_id=?`), s.id(site), s.id(typ)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return values, nil
	}
	fields, err := decodeSchemaDefinition(raw)
	if err != nil {
		return nil, err
	}
	hidden := HiddenEditorialFields(fields, role)
	if len(hidden) == 0 {
		return values, nil
	}
	visible := make([]FieldValue, 0, len(values))
	for _, v := range values {
		if !hidden[v.FieldID] {
			visible = append(visible, v)
		}
	}
	return visible, nil
}

type EditorialFieldAccess struct {
	Hidden              bool        `json:"hidden"`
	RestrictedStructure []uuid.UUID `json:"restricted_structure,omitempty"`
}

// ProjectEditorialSchema omits hidden definitions and tells the desk which
// visible containers might hold protected descendants. That hint depends
// only on the schema, so it reveals no hidden row identities or occurrences.
func ProjectEditorialSchema(fields []FieldDefinition, role string) ([]FieldDefinition, *EditorialFieldAccess) {
	hidden := HiddenEditorialFields(fields, role)
	if len(hidden) == 0 {
		return fields, nil
	}
	parents := make(map[uuid.UUID]uuid.UUID, len(fields))
	for _, f := range fields {
		parents[f.ID] = f.ParentID
	}
	protected := make(map[uuid.UUID]bool)
	for id := range hidden {
		for ancestor := parents[id]; ancestor != uuid.Nil && !protected[ancestor]; ancestor = parents[ancestor] {
			protected[ancestor] = true
		}
	}
	access := &EditorialFieldAccess{Hidden: true}
	visible := make([]FieldDefinition, 0, len(fields)-len(hidden))
	for _, f := range fields {
		if hidden[f.ID] {
			continue
		}
		if protected[f.ID] {
			access.RestrictedStructure = append(access.RestrictedStructure, f.ID)
		}
		// A comparison against a hidden controller can itself contain a
		// confidential literal. The full rule still runs during server validation.
		if f.Conditions != "" {
			groups, _ := f.Conditions.Groups() // Retained schemas have already been validated.
			if conditionUsesHiddenController(groups, hidden) {
				f.Conditions, f.Required, f.MinRows, f.LayoutMinRows = "", false, 0, 0
			}
		}
		if f.ConditionalDefaults != "" {
			f.ConditionalDefaults = f.ConditionalDefaults.visibleTo(hidden)
		}
		visible = append(visible, f)
	}
	return visible, access
}

func conditionUsesHiddenController(groups [][]FieldPredicate, hidden map[uuid.UUID]bool) bool {
	for _, group := range groups {
		if slices.ContainsFunc(group, func(p FieldPredicate) bool { return hidden[p.Controller] }) {
			return true
		}
	}
	return false
}
