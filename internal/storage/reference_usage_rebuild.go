package storage

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

const referenceUsageBatch = 8

// RestartReferenceUsageRebuild resets the cursor after verifying the site has
// retained content. Usage lookups hold until the rebuild completes.
func (s *Store) RestartReferenceUsageRebuild(ctx context.Context, site uuid.UUID) error {
	if site == uuid.Nil {
		return ErrInvalid
	}
	query := `INSERT INTO reference_usage_rebuilds (site_id)
		SELECT site_id FROM content_items WHERE site_id=? LIMIT 1`
	if s.engine == PostgreSQL {
		query += " ON CONFLICT (site_id) DO UPDATE SET after_content_id=NULL,after_revision=0"
	} else {
		query += " ON DUPLICATE KEY UPDATE after_content_id=NULL,after_revision=0"
	}
	_, err := s.db.ExecContext(ctx, s.bind(query), s.id(site))
	return err
}

// ReindexReferenceUsageBatch rebuilds one page and commits its cursor along
// with the occurrences. New saves index their own immutable revisions.
func (s *Store) ReindexReferenceUsageBatch(ctx context.Context, site uuid.UUID) (processed int, ready bool, err error) {
	if site == uuid.Nil {
		return 0, false, ErrInvalid
	}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		var after uuid.NullUUID
		var revision int64
		err := tx.QueryRowContext(ctx, s.bind(`SELECT after_content_id,after_revision
			FROM reference_usage_rebuilds WHERE site_id=? FOR UPDATE`), s.id(site)).Scan(&after, &revision)
		if errors.Is(err, sql.ErrNoRows) {
			processed, ready = 0, true
			return nil
		}
		if err != nil {
			return err
		}
		batch, err := s.referenceUsageBatch(ctx, tx, site, after, revision)
		if err != nil {
			return err
		}
		type fieldVersion struct {
			typeID  uuid.UUID
			version int64
		}
		catalog := make(map[fieldVersion][]FieldDefinition)
		reindexedImages := false
		for _, item := range batch {
			key := fieldVersion{item.snap.TypeID, item.snap.SchemaVersion}
			fields, found := catalog[key]
			if !found {
				fields, err = s.retainedSchema(ctx, tx, key.typeID, key.version)
				if err != nil {
					return err
				}
				catalog[key] = fields
			}
			values, err := decodeFieldValues(item.fields)
			if err != nil {
				return err
			}
			item.snap.Values, err = validateValues(fields, values)
			if err != nil {
				return err
			}
			images, err := s.revisionInlineImages(ctx, tx, site, item.snap.ContentID, item.snap.Revision)
			if err != nil {
				return err
			}
			sectionImages, purged, err := s.historicalSectionImages(ctx, tx, site, item.snap.ContentID, item.locale, item.snap.Body)
			if err != nil {
				return err
			}
			if purged {
				// An incomplete expansion cannot replace inherited claims. Keep
				// both the inline rows and previously indexed section paths.
				rows, err := tx.QueryContext(ctx, s.bind("SELECT target_id,occurrence_path FROM revision_reference_uses WHERE site_id=? AND content_id=? AND revision=? AND target_kind='media' AND occurrence_path LIKE 'sections/%' ORDER BY ordinal"),
					s.id(site), s.id(item.snap.ContentID), item.snap.Revision)
				if err != nil {
					return err
				}
				seen := make(map[string]bool)
				for _, image := range sectionImages {
					seen[image.Path] = true
				}
				for rows.Next() {
					var image content.SectionImageUse
					if err := rows.Scan(&image.VersionID, &image.Path); err != nil {
						rows.Close()
						return err
					}
					if !seen[image.Path] {
						sectionImages = append(sectionImages, image)
					}
				}
				if err := rows.Err(); err != nil {
					return err
				}
				if err := rows.Close(); err != nil {
					return err
				}
			} else if len(sectionImages) > 0 {
				if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM revision_inline_images
					WHERE site_id=? AND content_id=? AND revision=? AND direct_reference=FALSE`),
					s.id(site), s.id(item.snap.ContentID), item.snap.Revision); err != nil {
					return err
				}
				claims := inlineImageClaims(images, sectionImages)
				for id := range images {
					delete(claims, id)
				}
				if err := s.insertInlineImages(ctx, tx, site, item.snap.ContentID, item.snap.Revision, claims); err != nil {
					return err
				}
				reindexedImages = reindexedImages || len(claims) > 0
			}
			if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM revision_usage_sets WHERE site_id=? AND content_id=? AND revision=?"),
				s.id(site), s.id(item.snap.ContentID), item.snap.Revision); err != nil {
				return err
			}
			if err := s.recordRevisionReferenceUsage(ctx, tx, site, &item.snap, fields, images, sectionImages); err != nil {
				return err
			}
		}
		if reindexedImages {
			if err := s.advanceInlineImagesGeneration(ctx, tx, site); err != nil {
				return err
			}
		}
		processed, ready = len(batch), len(batch) < referenceUsageBatch
		if ready {
			_, err = tx.ExecContext(ctx, s.bind("DELETE FROM reference_usage_rebuilds WHERE site_id=?"), s.id(site))
		} else {
			last := batch[len(batch)-1].snap
			_, err = tx.ExecContext(ctx, s.bind("UPDATE reference_usage_rebuilds SET after_content_id=?,after_revision=? WHERE site_id=?"),
				s.id(last.ContentID), last.Revision, s.id(site))
		}
		return err
	})
	if err != nil {
		return 0, false, err
	}
	return processed, ready, nil
}

type usageRebuildSnapshot struct {
	snap   Snapshot
	fields []byte
	locale string
}

func (s *Store) referenceUsageBatch(ctx context.Context, tx *sql.Tx, site uuid.UUID, after uuid.NullUUID, revision int64) ([]usageRebuildSnapshot, error) {
	query := `SELECT i.content_id,a.revision,a.type_id,a.schema_version,a.body,a.fields,a.featured_image_version_id,i.locale
		FROM content_items i JOIN article_revisions a ON a.content_id=i.content_id AND a.type_id=i.type_id
		WHERE i.site_id=?`
	args := []any{s.id(site)}
	if after.Valid {
		id := s.id(after.UUID)
		query += " AND i.content_id>=? AND (i.content_id>? OR a.revision>?)"
		args = append(args, id, id, revision)
	}
	query += " ORDER BY i.content_id,a.revision LIMIT ?"
	rows, err := tx.QueryContext(ctx, s.bind(query), append(args, referenceUsageBatch)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	batch := make([]usageRebuildSnapshot, 0, referenceUsageBatch)
	for rows.Next() {
		var item usageRebuildSnapshot
		var featured uuid.NullUUID
		var body []byte
		if err := rows.Scan(&item.snap.ContentID, &item.snap.Revision, &item.snap.TypeID, &item.snap.SchemaVersion,
			&body, &item.fields, &featured, &item.locale); err != nil {
			return nil, err
		}
		item.snap.Body = body
		if featured.Valid {
			item.snap.FeaturedImageVersionID = &featured.UUID
		}
		batch = append(batch, item)
	}
	return batch, rows.Err()
}
