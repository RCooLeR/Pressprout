package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/google/uuid"
)

const typeSchemaBatchSize = 32

type typeSchemaUpdate struct {
	base, target int64
	phase        string
	cursor       uuid.NullUUID
}

// UpdateTypeSchema applies a compatible field definition and returns its version.
// The type's site, namespace, key, and label must match its registration.
// If interrupted, repeat the same definition and expected version to resume.
func (s *Store) UpdateTypeSchema(ctx context.Context, def TypeDefinition, expected int64) (int64, error) {
	raw, groups, err := encodeTypeSchemaUpdate(&def, expected)
	if err != nil {
		return 0, err
	}
	if err := s.CheckSchema(ctx); err != nil {
		return 0, err
	}
	for {
		var version int64
		var point string
		err := s.runWrite(ctx, func(tx *sql.Tx) error {
			var err error
			version, point, err = s.advanceTypeSchema(ctx, tx, def, expected, raw, groups)
			return err
		})
		if err != nil {
			return 0, err
		}
		if point != "" {
			if err := s.provisionPoint(point); err != nil {
				return 0, err
			}
		}
		if version != 0 {
			return version, nil
		}
	}
}

// CheckTypeSchemaUpdate reports why UpdateTypeSchema would refuse def, and
// changes nothing. It runs the first step of the real update and takes it back.
func (s *Store) CheckTypeSchemaUpdate(ctx context.Context, def TypeDefinition, expected int64) error {
	raw, groups, err := encodeTypeSchemaUpdate(&def, expected)
	if err != nil {
		return err
	}
	if err := s.CheckSchema(ctx); err != nil {
		return err
	}
	errTried := errors.New("the update was only tried")
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		if _, _, err := s.advanceTypeSchema(ctx, tx, def, expected, raw, groups); err != nil {
			return err
		}
		return errTried
	})
	if errors.Is(err, errTried) {
		return nil
	}
	return err
}

func encodeTypeSchemaUpdate(def *TypeDefinition, expected int64) ([]byte, any, error) {
	if def.TypeID == uuid.Nil || def.SiteID == uuid.Nil || expected < 1 || expected == math.MaxInt64 {
		return nil, nil, ErrInvalid
	}
	if def.TypeID == SectionTypeID(def.SiteID) && (len(def.Fields) != 0 || len(def.Groups) != 0) {
		return nil, nil, fmt.Errorf("%w: reusable sections have a body-only schema", ErrInvalid)
	}
	if err := validateNewFields(def.Fields); err != nil {
		return nil, nil, err
	}
	if len(def.Groups) == 0 {
		def.Groups = nil
	}
	if err := ValidateFieldGroups(def.Groups, def.Fields); err != nil {
		return nil, nil, err
	}
	groups, err := encodeFieldGroups(def.Groups)
	if err != nil {
		return nil, nil, err
	}
	raw, err := json.Marshal(def.Fields)
	if err != nil {
		return nil, nil, err
	}
	if len(raw) > MaxJSONBytes {
		return nil, nil, fmt.Errorf("%w: field definition exceeds size limit", ErrInvalid)
	}
	return raw, groups, nil
}

func (s *Store) advanceTypeSchema(ctx context.Context, tx *sql.Tx, def TypeDefinition, expected int64, raw []byte, groups any) (int64, string, error) {
	// Acquire the type lock before reading the journal or touching projections.
	// Publishers take it in shared mode before locking individual items.
	var active int64
	var namespace, key, label string
	err := tx.QueryRowContext(ctx, s.bind("SELECT namespace,api_key,label,active_schema_version FROM content_types WHERE site_id=? AND type_id=? AND provisioning_state='active' FOR UPDATE"), s.id(def.SiteID), s.id(def.TypeID)).
		Scan(&namespace, &key, &label, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", ErrNotFound
	}
	if err != nil {
		return 0, "", err
	}
	if namespace != def.Namespace || key != def.Key || label != def.Label {
		return 0, "", fmt.Errorf("%w: type identity does not match", ErrConflict)
	}

	var job typeSchemaUpdate
	err = tx.QueryRowContext(ctx, s.bind("SELECT base_version,target_version,phase,cursor_content_id FROM type_schema_updates WHERE type_id=?"), s.id(def.TypeID)).
		Scan(&job.base, &job.target, &job.phase, &job.cursor)
	if err == nil {
		// After activation Desk sends the active version. Only the exact
		// retained target below can continue cleanup using the journal base.
		if job.base != expected && !(job.phase == "cleanup" && active == expected && active == job.target) {
			return 0, "", fmt.Errorf("%w: schema update from version %d to %d is in progress", ErrConflict, job.base, job.target)
		}
		target, targetGroups, err := s.retainedTypeSchema(ctx, tx, def.TypeID, job.target)
		if err != nil {
			return 0, "", err
		}
		if !sameSchemaDefinition(target, targetGroups, def.Fields, def.Groups) {
			return 0, "", fmt.Errorf("%w: a different definition is pending for schema version %d", ErrConflict, job.target)
		}
		return s.runTypeSchemaBatch(ctx, tx, def, job, target)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, "", err
	}
	if active == expected+1 {
		target, targetGroups, err := s.retainedTypeSchema(ctx, tx, def.TypeID, expected+1)
		if err != nil {
			return 0, "", err
		}
		if sameSchemaDefinition(target, targetGroups, def.Fields, def.Groups) {
			return active, "", nil
		}
	}
	if active != expected {
		return 0, "", fmt.Errorf("%w: expected type schema version %d, current version is %d", ErrConflict, expected, active)
	}

	base, baseGroups, err := s.retainedTypeSchema(ctx, tx, def.TypeID, active)
	if err != nil {
		return 0, "", err
	}
	if err := deletionConflicts(base, def.Fields, def.DeletedFieldIDs); err != nil {
		return 0, "", err
	}
	if sameSchemaDefinition(base, baseGroups, def.Fields, def.Groups) {
		return active, "", nil
	}
	if err := compatibleSchema(base, def.Fields, def.DeletedFieldIDs...); err != nil {
		return 0, "", err
	}
	if err := s.checkFieldIdentifiers(ctx, tx, def, base); err != nil {
		return 0, "", err
	}
	job = typeSchemaUpdate{base: expected, target: expected + 1, phase: "build"}
	if _, err := tx.ExecContext(ctx, s.bind("INSERT INTO schema_versions(type_id,schema_version,definition,field_groups) VALUES(?,?,?,?)"), s.id(def.TypeID), job.target, string(raw), groups); err != nil {
		return 0, "", err
	}
	if err := s.insertSchemaGalleryFields(ctx, tx, def.TypeID, job.target, def.Fields); err != nil {
		return 0, "", err
	}
	added, obsolete := schemaProjectionChanges(base, def.Fields)
	if len(added) > 0 {
		return 0, "schema.reserved", s.insertTypeSchemaUpdate(ctx, tx, def.TypeID, job)
	}
	if err := s.activateTypeSchema(ctx, tx, def, job.target); err != nil {
		return 0, "", err
	}
	if len(obsolete) > 0 || fieldSearchEnabled(base) || fieldSearchEnabled(def.Fields) {
		job.phase = "cleanup"
		return 0, "schema.activated", s.insertTypeSchemaUpdate(ctx, tx, def.TypeID, job)
	}
	return job.target, "schema.activated", nil
}

func (s *Store) insertTypeSchemaUpdate(ctx context.Context, tx *sql.Tx, typeID uuid.UUID, job typeSchemaUpdate) error {
	_, err := tx.ExecContext(ctx, s.bind("INSERT INTO type_schema_updates(type_id,base_version,target_version,phase) VALUES(?,?,?,?)"), s.id(typeID), job.base, job.target, job.phase)
	return err
}

func (s *Store) runTypeSchemaBatch(ctx context.Context, tx *sql.Tx, def TypeDefinition, job typeSchemaUpdate, target []FieldDefinition) (int64, string, error) {
	base, err := s.retainedSchema(ctx, tx, def.TypeID, job.base)
	if err != nil {
		return 0, "", err
	}
	added, obsolete := schemaProjectionChanges(base, target)
	refreshFieldSearch := fieldSearchEnabled(base) || fieldSearchEnabled(target)
	ids, err := s.typeSchemaBatchIDs(ctx, tx, def.TypeID, job.cursor)
	if err != nil {
		return 0, "", err
	}
	if job.phase == "build" {
		retained := map[int64][]FieldDefinition{job.base: base, job.target: target}
		for _, contentID := range ids {
			if err := s.backfillPublishedFields(ctx, tx, contentID, def.TypeID, added, retained); err != nil {
				return 0, "", err
			}
		}
	} else {
		if err := s.deleteObsoletePublishedFields(ctx, tx, ids, obsolete); err != nil {
			return 0, "", err
		}
		if refreshFieldSearch {
			retained := map[int64][]FieldDefinition{job.base: base, job.target: target}
			for _, contentID := range ids {
				if err := s.refreshPlacedFieldSearch(ctx, tx, def.TypeID, contentID, job.target, target, retained); err != nil {
					return 0, "", err
				}
			}
		}
	}
	if len(ids) == typeSchemaBatchSize {
		_, err := tx.ExecContext(ctx, s.bind("UPDATE type_schema_updates SET cursor_content_id=? WHERE type_id=?"), s.id(ids[len(ids)-1]), s.id(def.TypeID))
		return 0, "schema." + job.phase + ".batch", err
	}
	if job.phase == "build" {
		// Publishers between batches already write the union, even for IDs
		// behind the cursor. The final batch can switch the policy atomically.
		if err := s.activateTypeSchema(ctx, tx, def, job.target); err != nil {
			return 0, "", err
		}
		if len(obsolete) > 0 || refreshFieldSearch {
			_, err := tx.ExecContext(ctx, s.bind("UPDATE type_schema_updates SET phase='cleanup',cursor_content_id=NULL WHERE type_id=?"), s.id(def.TypeID))
			return 0, "schema.activated", err
		}
	}
	_, err = tx.ExecContext(ctx, s.bind("DELETE FROM type_schema_updates WHERE type_id=?"), s.id(def.TypeID))
	if job.phase == "build" {
		return job.target, "schema.activated", err
	}
	return job.target, "schema.cleanup.batch", err
}

func (s *Store) deleteObsoletePublishedFields(ctx context.Context, tx *sql.Tx, contentIDs, fieldIDs []uuid.UUID) error {
	if len(contentIDs) == 0 || len(fieldIDs) == 0 {
		return nil
	}
	where := " WHERE content_id IN (" + strings.Repeat("?,", len(contentIDs)-1) + "?)" +
		" AND field_id IN (" + strings.Repeat("?,", len(fieldIDs)-1) + "?)"
	args := make([]any, 0, len(contentIDs)+len(fieldIDs))
	for _, id := range contentIDs {
		args = append(args, s.id(id))
	}
	for _, id := range fieldIDs {
		args = append(args, s.id(id))
	}
	// The target projection is closed over its ancestors. No retained row
	// depends on a removed parent. Detaching only obsolete containers keeps
	// InnoDB cascades one edge deep and avoids updating leaves before deletion.
	if s.engine != PostgreSQL {
		if _, err := tx.ExecContext(ctx, s.bind("UPDATE published_field_values SET parent_value_id=NULL"+where+" AND state='container' AND parent_value_id IS NOT NULL"), args...); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, s.bind("DELETE FROM published_field_values"+where), args...)
	return err
}

func (s *Store) typeSchemaBatchIDs(ctx context.Context, tx *sql.Tx, typeID uuid.UUID, cursor uuid.NullUUID) ([]uuid.UUID, error) {
	query := "SELECT content_id FROM published_items WHERE type_id=? AND visibility='public'"
	args := []any{s.id(typeID)}
	if cursor.Valid {
		query += " AND content_id>?"
		args = append(args, s.id(cursor.UUID))
	}
	query += " ORDER BY content_id LIMIT ?"
	rows, err := tx.QueryContext(ctx, s.bind(query), append(args, typeSchemaBatchSize)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]uuid.UUID, 0, typeSchemaBatchSize)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) activateTypeSchema(ctx context.Context, tx *sql.Tx, def TypeDefinition, target int64) error {
	if _, err := tx.ExecContext(ctx, s.bind("UPDATE content_types SET active_schema_version=? WHERE type_id=?"), target, s.id(def.TypeID)); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, s.bind("UPDATE dependency_generations SET generation=generation+1 WHERE site_id=? AND scope='content'"), s.id(def.SiteID))
	return err
}

func compatibleSchema(base, target []FieldDefinition, deleted ...uuid.UUID) error {
	conflicts := withoutDeleted(fieldConflicts(base, target), base, deleted)
	if len(conflicts) == 0 {
		return nil
	}
	first := conflicts[0]
	name := ""
	for _, fields := range [][]FieldDefinition{base, target} {
		for _, field := range fields {
			if first.FieldID != nil && field.ID == *first.FieldID {
				name = field.Key
			}
		}
	}
	switch first.Code {
	case "required_field_added":
		return fmt.Errorf("%w: new field %q must be optional, because existing articles have no value for it; it can be needed to publish", ErrInvalid, name)
	case "field_contract_changed":
		return fmt.Errorf("%w: incompatible change to field %q", ErrInvalid, name)
	case "choice_contract_narrowed":
		return fmt.Errorf("%w: the change to field %q removes choices that articles may use", ErrInvalid, name)
	default:
		return fmt.Errorf("%w: field %q cannot be left out; retire it, and delete it by name (deleted_field_ids) when it is no longer needed", ErrInvalid, name)
	}
}

func schemaProjectionChanges(base, target []FieldDefinition) (added map[uuid.UUID]bool, obsolete []uuid.UUID) {
	before, after := projectedFields(base), projectedFields(target)
	added = make(map[uuid.UUID]bool)
	// Old revisions cannot have newly defined fields. An existing unprojected
	// ancestor can still require a backfill when its new child is filterable.
	for _, field := range base {
		if after[field.ID] && !before[field.ID] {
			added[field.ID] = true
		}
		if before[field.ID] && !after[field.ID] {
			obsolete = append(obsolete, field.ID)
		}
	}
	return added, obsolete
}

func unionSchemaProjection(active, pending []FieldDefinition) []FieldDefinition {
	wasFilterable := make(map[uuid.UUID]bool, len(active))
	for _, field := range active {
		wasFilterable[field.ID] = field.Filterable
	}
	fields := slices.Clone(pending)
	for i := range fields {
		fields[i].Filterable = fields[i].Filterable || wasFilterable[fields[i].ID]
	}
	return fields
}

// schemaProjectionFields runs under the publisher's shared lock on the type.
// Until activation, writers maintain the union that supports both versions.
func (s *Store) schemaProjectionFields(ctx context.Context, tx *sql.Tx, typeID uuid.UUID, active []FieldDefinition) ([]FieldDefinition, error) {
	var version int64
	err := tx.QueryRowContext(ctx, s.bind("SELECT target_version FROM type_schema_updates WHERE type_id=? AND phase='build'"), s.id(typeID)).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return active, nil
	}
	if err != nil {
		return nil, err
	}
	pending, err := s.retainedSchema(ctx, tx, typeID, version)
	if err != nil {
		return nil, err
	}
	return unionSchemaProjection(active, pending), nil
}
