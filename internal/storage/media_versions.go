package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

// RegisterReplacementVersion adds a new version to an existing library file and copies the
// library texts of the file's newest version in the same transaction: alt text and caption
// in every language, the description (when the new version is an image) and the current
// rights in every territory. The copies start at revision one and stay editable; the actor is
// recorded as the author of the copied rights.
func (s *Store) RegisterReplacementVersion(ctx context.Context, siteID, actorID uuid.UUID, file PrivateFileVersion) (PrivateFileVersion, error) {
	if file.FileID == uuid.Nil || actorID == uuid.Nil || !validPrivateFileVersion(siteID, file) {
		return PrivateFileVersion{}, ErrInvalid
	}
	var err error
	if file.ID, err = s.newID(); err != nil {
		return PrivateFileVersion{}, err
	}
	site, version := s.id(siteID), s.id(file.ID)
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		var previous, gardenID uuid.UUID
		var allGardens bool
		// Lock the newest version so a library delete of the file waits for this upload.
		err := tx.QueryRowContext(ctx, s.bind(`SELECT version_id,garden_id,all_gardens FROM private_file_versions v WHERE site_id=? AND file_id=?`+
			newestMediaVersion+` FOR UPDATE`), site, s.id(file.FileID)).Scan(&previous, &gardenID, &allGardens)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		file.GardenID, file.AllGardens, file.UploadedBy = gardenID, allGardens, actorID
		now := s.now().UTC().Truncate(time.Microsecond)
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO private_file_versions
			(site_id,version_id,file_id,checksum,byte_length,detected_type,display_name,created_at,garden_id,all_gardens,uploaded_by) VALUES (?,?,?,?,?,?,?,?,?,?,?)`),
			site, version, s.id(file.FileID), file.Checksum, file.Size, file.ContentType, file.Name, now, s.id(gardenID), allGardens, s.nullableID(actorID)); err != nil {
			return err
		}
		from := s.id(previous)
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO media_texts(site_id,version_id,locale,alt,caption,revision)
			SELECT site_id,?,locale,alt,caption,1 FROM media_texts WHERE site_id=? AND version_id=?
			AND (OCTET_LENGTH(alt)>0 OR OCTET_LENGTH(caption)>0)`), version, site, from); err != nil {
			return err
		}
		if IsEditorialImage(file.ContentType) {
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO image_descriptions(site_id,version_id,description,revision)
				SELECT site_id,?,description,1 FROM image_descriptions WHERE site_id=? AND version_id=? AND OCTET_LENGTH(description)>0`),
				version, site, from); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO image_description_terms(site_id,version_id,term)
				SELECT t.site_id,?,t.term FROM image_description_terms t
				JOIN image_descriptions d ON d.site_id=t.site_id AND d.version_id=t.version_id
				WHERE t.site_id=? AND t.version_id=? AND OCTET_LENGTH(d.description)>0`), version, site, from); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO media_rights
			(site_id,version_id,territory,rights_revision,is_current,creator,credit,license,source,use_scope,valid_from,expires_at,changed_by,changed_at)
			SELECT site_id,?,territory,1,TRUE,creator,credit,license,source,use_scope,valid_from,expires_at,?,? FROM media_rights
			WHERE site_id=? AND version_id=? AND is_current=TRUE`), version, s.id(actorID), now, site, from)
		return err
	})
	if err != nil {
		return PrivateFileVersion{}, err
	}
	return file, nil
}

// MediaPickerThumbnail returns the approved JPEG rendition editors may see for a version in
// the media picker: the public featured rendition, else the public inline one. Without
// includePrivate the version must be shared with editors. Originals are never returned.
func (s *Store) MediaPickerThumbnail(ctx context.Context, site, version uuid.UUID, includePrivate bool) (FeaturedRendition, error) {
	if site == uuid.Nil || version == uuid.Nil {
		return FeaturedRendition{}, ErrInvalid
	}
	shared := ""
	if !includePrivate {
		shared = " AND v.editorial=TRUE"
	}
	from := func(table string) string {
		return ` FROM ` + table + ` r JOIN private_file_versions v ON v.site_id=r.site_id AND v.version_id=r.version_id
			WHERE r.site_id=? AND r.version_id=? AND v.detected_type IN ('image/jpeg','image/png','image/gif','image/webp','image/avif','image/svg+xml')` + shared
	}
	query := `SELECT checksum,byte_length,width,height,media_type FROM (
		SELECT 0 AS preference,r.checksum,r.byte_length,r.width,r.height,r.media_type` + from("public_featured_media") + `
		UNION ALL SELECT 1 AS preference,r.checksum,r.byte_length,r.width,r.height,r.media_type` + from("public_inline_media") + `
	) renditions ORDER BY preference LIMIT 1`
	var rendition FeaturedRendition
	err := s.db.QueryRowContext(ctx, s.bind(query), s.id(site), s.id(version), s.id(site), s.id(version)).
		Scan(&rendition.Checksum, &rendition.Size, &rendition.Width, &rendition.Height, &rendition.MediaType)
	if errors.Is(err, sql.ErrNoRows) {
		return FeaturedRendition{}, ErrNotFound
	}
	return rendition, err
}
