package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
)

const publishedFieldBatchSize = 100

// projectedFields includes declared filter fields and their structural parents.
// Keeping every occurrence of those parents preserves empty any/all semantics.
func projectedFields(fields []FieldDefinition) map[uuid.UUID]bool {
	byID := make(map[uuid.UUID]FieldDefinition, len(fields))
	for _, field := range fields {
		byID[field.ID] = field
	}
	selected := make(map[uuid.UUID]bool)
	for _, field := range fields {
		if !field.Filterable {
			continue
		}
		for id := field.ID; id != uuid.Nil && !selected[id]; id = byID[id].ParentID {
			selected[id] = true
		}
	}
	return selected
}

func projectionValues(fields []FieldDefinition, values []FieldValue, selected map[uuid.UUID]bool) ([]FieldValue, error) {
	ordered, err := validateValues(fields, values)
	if err != nil {
		return nil, err
	}
	result := make([]FieldValue, 0, len(ordered))
	for _, value := range ordered {
		if selected[value.FieldID] {
			result = append(result, value)
		}
	}
	return result, nil
}

// replacePublishedFields is called only under the content publication lock,
// after installing the exact public projection pointer in this transaction.
// Legacy backfills use the same helper after validating their selected pointer.
func (s *Store) replacePublishedFields(ctx context.Context, tx *sql.Tx, snap *Snapshot, generation int64, fields []FieldDefinition) error {
	if snap == nil || snap.ContentID == uuid.Nil || snap.TypeID == uuid.Nil || snap.Revision < 1 || generation < 1 {
		return ErrInvalid
	}
	var count int
	if err := tx.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM published_items WHERE content_id=? AND type_id=? AND revision=? AND publication_generation=? AND visibility='public'"), s.id(snap.ContentID), s.id(snap.TypeID), snap.Revision, generation).Scan(&count); err != nil {
		return err
	}
	if count != 1 {
		return fmt.Errorf("%w: projection no longer names the current public selection", ErrConflict)
	}
	if err := s.clearPublishedFields(ctx, tx, snap.ContentID, 0); err != nil {
		return err
	}
	return s.insertPublishedFields(ctx, tx, snap, generation, fields, projectedFields(fields))
}

// backfillPublishedFields adds facts for the current public selection. The
// caller holds the exclusive type lock and shares retained definitions within
// this batch for one type.
func (s *Store) backfillPublishedFields(ctx context.Context, tx *sql.Tx, contentID, typeID uuid.UUID, added map[uuid.UUID]bool, retained map[int64][]FieldDefinition) error {
	snap := Snapshot{ContentID: contentID, TypeID: typeID}
	var generation int64
	var raw []byte
	err := tx.QueryRowContext(ctx, s.bind(`SELECT p.revision,p.publication_generation,a.schema_version,a.fields
		FROM published_items p JOIN article_revisions a ON a.content_id=p.content_id AND a.type_id=p.type_id AND a.revision=p.revision
		WHERE p.content_id=? AND p.type_id=? AND p.visibility='public'`), s.id(contentID), s.id(typeID)).
		Scan(&snap.Revision, &generation, &snap.SchemaVersion, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: selected publication snapshot is missing", ErrConflict)
	}
	if err != nil {
		return err
	}
	fields, cached := retained[snap.SchemaVersion]
	if !cached {
		fields, err = s.retainedSchema(ctx, tx, typeID, snap.SchemaVersion)
		if err != nil {
			return err
		}
		retained[snap.SchemaVersion] = fields
	}
	snap.Values, err = decodeFieldValues(raw)
	if err != nil {
		return err
	}
	values, err := projectionValues(fields, snap.Values, added)
	if err != nil || len(values) == 0 {
		return err
	}
	// The item may have been republished with the pending policy before this
	// batch began. Read existing identities under the type lock so regular
	// INSERT still enforces all data and foreign key constraints.
	existing, err := s.publishedValueIDs(ctx, tx, &snap, generation)
	if err != nil {
		return err
	}
	missing := values[:0]
	for _, value := range values {
		if !existing[value.ID] {
			missing = append(missing, value)
		}
	}
	return s.writePublishedFields(ctx, tx, &snap, generation, missing)
}

func (s *Store) publishedValueIDs(ctx context.Context, tx *sql.Tx, snap *Snapshot, generation int64) (map[uuid.UUID]bool, error) {
	rows, err := tx.QueryContext(ctx, s.bind("SELECT value_id FROM published_field_values WHERE content_id=? AND type_id=? AND revision=? AND publication_generation=?"), s.id(snap.ContentID), s.id(snap.TypeID), snap.Revision, generation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	existing := make(map[uuid.UUID]bool)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		existing[id] = true
	}
	return existing, rows.Err()
}

func (s *Store) clearPublishedFields(ctx context.Context, tx *sql.Tx, contentID uuid.UUID, nextFactCount int) error {
	// InnoDB limits cascade depth. Only containers can have children, so
	// detaching nested containers leaves at most one edge for DELETE to
	// cascade. A flat repeater avoids rewriting every scalar before deletion.
	if s.engine != PostgreSQL {
		if _, err := tx.ExecContext(ctx, s.bind("UPDATE published_field_values SET parent_value_id=NULL WHERE content_id=? AND state='container' AND parent_value_id IS NOT NULL"), s.id(contentID)); err != nil {
			return err
		}
	}
	if s.engine == MySQL && nextFactCount >= 2*publishedFieldBatchSize {
		// After detaching nested containers, only leaves have a parent.
		// Delete those leaves as a set before InnoDB checks the roots for
		// cascades. The new projection size avoids a count query on small edits.
		if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM published_field_values WHERE content_id=? AND parent_value_id IS NOT NULL"), s.id(contentID)); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, s.bind("DELETE FROM published_field_values WHERE content_id=?"), s.id(contentID))
	return err
}

func (s *Store) insertPublishedFields(ctx context.Context, tx *sql.Tx, snap *Snapshot, generation int64, fields []FieldDefinition, selected map[uuid.UUID]bool) error {
	if snap == nil || snap.ContentID == uuid.Nil || snap.TypeID == uuid.Nil || snap.Revision < 1 || generation < 1 {
		return ErrInvalid
	}
	values, err := projectionValues(fields, snap.Values, selected)
	if err != nil {
		return err
	}
	return s.writePublishedFields(ctx, tx, snap, generation, values)
}

func (s *Store) writePublishedFields(ctx context.Context, tx *sql.Tx, snap *Snapshot, generation int64, values []FieldValue) error {
	var full *sql.Stmt
	// MySQL's driver normally prepares each parameterized Exec separately.
	// Reuse one handle for full batches without changing connection settings
	// or growing the packet for revisions with large text and JSON fields.
	if s.engine != PostgreSQL && len(values) >= 2*publishedFieldBatchSize {
		var err error
		full, err = tx.PrepareContext(ctx, publishedFieldInsert(publishedFieldBatchSize))
		if err != nil {
			return err
		}
		defer full.Close()
	}
	for batch := range slices.Chunk(values, publishedFieldBatchSize) {
		args := make([]any, 0, len(batch)*22)
		for _, value := range batch {
			var textHash any
			if value.Text != nil {
				sum := sha256.Sum256([]byte(*value.Text))
				textHash = sum[:]
			}
			args = append(args, s.id(snap.ContentID), s.id(snap.TypeID), snap.Revision, generation, s.id(value.ID), s.id(value.FieldID), s.nullID(value.ParentID), s.nullID(value.RowID), value.Ordinal, value.State, value.Kind, value.Layout, value.Text, value.Integer, value.Decimal, value.Boolean, value.Date, normalizeInstant(value.Instant), s.nullID(value.Reference), nullableJSON(value.JSON), value.Currency, textHash)
		}
		var err error
		if full != nil && len(batch) == publishedFieldBatchSize {
			_, err = full.ExecContext(ctx, args...)
		} else {
			_, err = tx.ExecContext(ctx, s.bind(publishedFieldInsert(len(batch))), args...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func publishedFieldInsert(rows int) string {
	const insert = "INSERT INTO published_field_values (content_id,type_id,revision,publication_generation,value_id,field_id,parent_value_id,row_id,ordinal,state,kind,layout,text_value,integer_value,decimal_value,boolean_value,date_value,instant_value,reference_value,json_value,currency,text_hash) VALUES "
	const row = "(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)"
	return insert + strings.Repeat(row+",", rows-1) + row
}
