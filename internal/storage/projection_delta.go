package storage

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

const projectionValueColumns = "value_id,field_id,parent_value_id,row_id,ordinal,state,kind,layout,text_value,integer_value,decimal_value,boolean_value,date_value,instant_value,reference_value,json_value,currency"

func scanProjectionValue(rows *sql.Rows, prefix ...any) (FieldValue, error) {
	var v FieldValue
	var value, field, parent, row, reference uuid.NullUUID
	var date sql.NullString
	var raw []byte
	err := rows.Scan(append(prefix, &value, &field, &parent, &row, &v.Ordinal, &v.State, &v.Kind, &v.Layout, &v.Text, &v.Integer, &v.Decimal, &v.Boolean, &date, &v.Instant, &reference, &raw, &v.Currency)...)
	if err != nil {
		return v, err
	}
	v.ID, v.FieldID = value.UUID, field.UUID
	v.ParentID, v.RowID, v.Reference = uuidPointer(parent), uuidPointer(row), uuidPointer(reference)
	v.JSON = raw
	if date.Valid {
		d := date.String
		if len(d) >= 10 {
			d = d[:10]
		}
		v.Date = &d
	}
	return v, nil
}

type publicationDelta struct {
	revision, generation int64
	changed              []FieldValue
}

// Read actual public facts under the registry and publication locks. Using
// the current projection accounts for changes made by schema-policy backfills.
func (s *Store) planPublicationDelta(ctx context.Context, tx *sql.Tx, item PublishedItem, next []FieldValue) (*publicationDelta, error) {
	const minimumFacts = 100
	// MariaDB benefits from retagging unchanged facts through the tuple FK.
	// MySQL's cascade increases tail latency on large repeaters, so use the
	// batched replacement path there and on PostgreSQL.
	if s.engine != MariaDB || len(next) < minimumFacts {
		return nil, nil
	}
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT p.revision,p.publication_generation,`+projectionValueColumns+`
		FROM published_items p JOIN published_field_values v
		ON v.content_id=p.content_id AND v.type_id=p.type_id AND v.revision=p.revision AND v.publication_generation=p.publication_generation
		WHERE p.content_id=? AND p.type_id=? AND p.visibility='public' LIMIT ?`), s.id(item.ContentID), s.id(item.TypeID), len(next)+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	previous := make([]FieldValue, 0, len(next))
	delta := publicationDelta{}
	for rows.Next() {
		value, err := scanProjectionValue(rows, &delta.revision, &delta.generation)
		if err != nil {
			return nil, err
		}
		previous = append(previous, value)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	changed, eligible := sparseProjectionChanges(previous, next)
	if !eligible {
		return nil, nil
	}
	delta.changed = changed
	return &delta, nil
}

func (s *Store) applyPublicationDelta(ctx context.Context, tx *sql.Tx, item PublishedItem, snap *Snapshot, visibility string, metadata content.SEO, wordpressFeedMember bool, delta *publicationDelta) error {
	// The exact-selection FK advances retained facts to the new revision and
	// generation when the public pointer changes.
	result, err := tx.ExecContext(ctx, s.bind(`UPDATE published_items
		SET site_id=?,type_id=?,locale=?,revision=?,title=?,host_id=?,canonical_path=?,visibility=?,published_at=?,updated_at=?,publication_generation=?,noindex=?,noimageindex=?,wordpress_feed_member=?,excerpt=?,sticky=?
		WHERE content_id=? AND type_id=? AND revision=? AND publication_generation=? AND visibility='public'`),
		s.id(item.SiteID), s.id(item.TypeID), item.Locale, item.Revision, item.Title, s.id(item.HostID), item.Path,
		visibility, item.PublishedAt, item.UpdatedAt, item.Generation, metadata.NoIndex, metadata.NoImageIndex, wordpressFeedMember,
		sql.NullString{String: item.Excerpt, Valid: item.Excerpt != ""}, item.Sticky,
		s.id(item.ContentID), s.id(item.TypeID), delta.revision, delta.generation)
	if err != nil {
		return err
	}
	if err := checkPublicationDeltaRows(result, 1); err != nil {
		return err
	}
	if len(delta.changed) == 0 {
		return nil
	}
	args := []any{s.id(item.ContentID), s.id(item.TypeID), item.Revision, item.Generation}
	for _, value := range delta.changed {
		args = append(args, s.id(value.ID))
	}
	identities := strings.Repeat("?,", len(delta.changed)-1) + "?"
	result, err = tx.ExecContext(ctx, s.bind(`DELETE FROM published_field_values
		WHERE content_id=? AND type_id=? AND revision=? AND publication_generation=? AND state='scalar'
		AND value_id IN (`+identities+")"), args...)
	if err != nil {
		return err
	}
	if err := checkPublicationDeltaRows(result, int64(len(delta.changed))); err != nil {
		return err
	}
	return s.writePublishedFields(ctx, tx, snap, item.Generation, delta.changed)
}

func checkPublicationDeltaRows(result sql.Result, expected int64) error {
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected != expected {
		return fmt.Errorf("%w: published projection changed during republish", ErrConflict)
	}
	return nil
}
