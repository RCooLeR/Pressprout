package storage

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"
)

type gallerySchemaKey struct {
	typ     uuid.UUID
	version int64
}

type galleryRevisionKey struct {
	content uuid.UUID
	version int64
}

// The two gallery projections grant access to media bytes. Rebuild their
// expected memberships from retained definitions and revision values while
// restore maintenance still excludes writers.
func (s *Store) verifyGalleryProjections(ctx context.Context) error {
	gallery := `JSON_CONTAINS(v.definition,'[{"reference_editor":"image","reference_list":true}]')`
	if s.engine == PostgreSQL {
		gallery = `v.definition @> '[{"reference_editor":"image","reference_list":true}]'::jsonb`
	}
	rows, err := s.db.QueryContext(ctx, `SELECT v.type_id,v.schema_version FROM schema_versions v WHERE `+gallery+`
		OR EXISTS (SELECT 1 FROM schema_gallery_fields g WHERE g.type_id=v.type_id AND g.schema_version=v.schema_version)`)
	if err != nil {
		return err
	}
	var keys []gallerySchemaKey
	for rows.Next() {
		var key gallerySchemaKey
		if err := rows.Scan(&key.typ, &key.version); err != nil {
			rows.Close()
			return err
		}
		keys = append(keys, key)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, key := range keys {
		if err := s.verifyGallerySchema(ctx, key); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) verifyGallerySchema(ctx context.Context, key gallerySchemaKey) error {
	var site uuid.UUID
	var raw []byte
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT t.site_id,v.definition FROM schema_versions v
		JOIN content_types t ON t.type_id=v.type_id WHERE v.type_id=? AND v.schema_version=?`), s.id(key.typ), key.version).Scan(&site, &raw)
	if err != nil {
		return err
	}
	fields, err := decodeSchemaDefinition(raw)
	if err != nil {
		return err
	}
	public := publicGalleryFieldIDs(fields)
	rows, err := s.db.QueryContext(ctx, s.bind("SELECT field_id FROM schema_gallery_fields WHERE type_id=? AND schema_version=?"), s.id(key.typ), key.version)
	if err != nil {
		return err
	}
	stored := make(map[uuid.UUID]bool)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		stored[id] = true
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if !maps.Equal(stored, public) {
		return errors.New("invalid gallery schema projection")
	}
	imageFields := make(map[uuid.UUID]bool)
	for _, field := range fields {
		if field.isImageGallery() {
			imageFields[field.ID] = true
		}
	}
	var after galleryRevisionKey
	for {
		// Keep only references from a small page of revisions in memory. No
		// asset names, file bytes or checksums are needed to check membership.
		rows, err := s.db.QueryContext(ctx, s.bind(`SELECT content_id,revision,fields FROM article_revisions
			WHERE type_id=? AND schema_version=? AND (content_id,revision)>(?,?) ORDER BY content_id,revision LIMIT 16`),
			s.id(key.typ), key.version, s.id(after.content), after.version)
		if err != nil {
			return err
		}
		want := make(map[galleryRevisionKey]map[galleryImage]bool)
		versions := make(map[uuid.UUID]bool)
		for rows.Next() {
			var raw []byte
			if err := rows.Scan(&after.content, &after.version, &raw); err != nil {
				rows.Close()
				return err
			}
			values, err := decodeFieldValues(raw)
			if err == nil {
				values, err = validateValues(fields, values)
			}
			if err != nil {
				rows.Close()
				return err
			}
			pairs := make(map[galleryImage]bool)
			for _, value := range values {
				if value.Reference != nil && imageFields[value.FieldID] {
					versions[*value.Reference] = true
					if public[value.FieldID] {
						pairs[galleryImage{*value.Reference, value.FieldID}] = true
					}
				}
			}
			want[after] = pairs
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		if len(want) == 0 {
			return nil
		}
		if err := s.checkGalleryRevisionBatch(ctx, site, want, versions); err != nil {
			return err
		}
	}
}

func (s *Store) checkGalleryRevisionBatch(ctx context.Context, site uuid.UUID, want map[galleryRevisionKey]map[galleryImage]bool, versions map[uuid.UUID]bool) error {
	for ids := range slices.Chunk(slices.Collect(maps.Keys(versions)), MaxEditorialSummaryIDs) {
		files, err := s.EditorialMediaSummaries(ctx, site, ids, true)
		if err != nil {
			return err
		}
		if len(files) != len(ids) || slices.ContainsFunc(files, func(f EditorialMediaVersion) bool { return !IsEditorialImage(f.DetectedType) }) {
			return errors.New("invalid gallery media selection")
		}
	}
	args := make([]any, 0, len(want)*2)
	for rev := range want {
		args = append(args, s.id(rev.content), rev.version)
	}
	query := `SELECT content_id,revision,site_id,version_id,field_id FROM revision_gallery_images
		WHERE (content_id,revision) IN (` + strings.TrimSuffix(strings.Repeat("(?,?),", len(want)), ",") + ")"
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var rev galleryRevisionKey
		var image galleryImage
		var owner uuid.UUID
		if err := rows.Scan(&rev.content, &rev.version, &owner, &image.version, &image.field); err != nil {
			return err
		}
		if owner != site || !want[rev][image] {
			return errors.New("invalid gallery revision membership")
		}
		delete(want[rev], image)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, pairs := range want {
		if len(pairs) != 0 {
			return errors.New("missing gallery revision membership")
		}
	}
	return nil
}
