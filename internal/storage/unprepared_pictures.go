package storage

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
)

const maxUnpreparedPictures = 100

// UnpreparedPicture is a picture of a revision that has no released public
// copy, so visitors do not see it.
type UnpreparedPicture struct {
	VersionID uuid.UUID `json:"version_id"`
	// Placement is "cover", or "content" for a picture in the text, in a gallery
	// or in a reusable section.
	Placement string `json:"placement"`
	// CanPrepare tells that the reader may release the public copy.
	CanPrepare bool `json:"can_prepare"`
	// Name is the name of the file, unless the media library hides it from the reader.
	Name string `json:"name,omitempty"`
}

// UnpreparedPictures lists the pictures that visitors would miss if the revision
// were published now. An upload stays private until somebody with the right to
// do so releases its public copy, so publishing never does that silently.
func (s *Store) UnpreparedPictures(ctx context.Context, site, content uuid.UUID, revision int64, acc Access) ([]UnpreparedPicture, error) {
	return s.UnpreparedPicturesForActor(ctx, site, content, uuid.Nil, revision, acc)
}

// UnpreparedPicturesForActor is UnpreparedPictures with the caller's user ID so
// scoped media accounts see can_prepare=true on their own uploads.
func (s *Store) UnpreparedPicturesForActor(ctx context.Context, site, content, actorID uuid.UUID, revision int64, acc Access) ([]UnpreparedPicture, error) {
	if site == uuid.Nil || content == uuid.Nil || revision < 1 {
		return nil, ErrInvalid
	}
	return s.unpreparedPicturesForActor(ctx, s.db, site, content, actorID, revision, acc)
}

func (s *Store) unpreparedPictures(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, site, content uuid.UUID, revision int64, acc Access) ([]UnpreparedPicture, error) {
	return s.unpreparedPicturesForActor(ctx, q, site, content, uuid.Nil, revision, acc)
}

func (s *Store) unpreparedPicturesForActor(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, site, content, actorID uuid.UUID, revision int64, acc Access) ([]UnpreparedPicture, error) {
	rows, err := q.QueryContext(ctx, s.bind(`SELECT v.version_id,v.garden_id,v.editorial,v.display_name,v.uploaded_by,p.placement FROM (
		SELECT a.featured_image_version_id AS version_id,'cover' AS placement FROM article_revisions a
			WHERE a.content_id=? AND a.revision=? AND a.featured_image_version_id IS NOT NULL
			AND NOT EXISTS (SELECT 1 FROM public_featured_media f WHERE f.site_id=? AND f.version_id=a.featured_image_version_id)
		UNION
		SELECT i.version_id,'content' FROM revision_inline_images i
			WHERE i.site_id=? AND i.content_id=? AND i.revision=?
			AND NOT EXISTS (SELECT 1 FROM public_inline_media f WHERE f.site_id=i.site_id AND f.version_id=i.version_id)
		UNION
		SELECT g.version_id,'content' FROM revision_gallery_images g
			WHERE g.site_id=? AND g.content_id=? AND g.revision=?
			AND NOT EXISTS (SELECT 1 FROM public_inline_media f WHERE f.site_id=g.site_id AND f.version_id=g.version_id)
		) p JOIN private_file_versions v ON v.site_id=? AND v.version_id=p.version_id
		ORDER BY p.placement DESC,v.display_name,v.version_id LIMIT ?`),
		s.id(content), revision, s.id(site), s.id(site), s.id(content), revision, s.id(site), s.id(content), revision, s.id(site), maxUnpreparedPictures)
	if err != nil {
		return nil, err
	}
	type rawPicture struct {
		picture    UnpreparedPicture
		garden     uuid.UUID
		editorial  bool
		name       string
		uploadedBy uuid.NullUUID
	}
	var scanned []rawPicture
	for rows.Next() {
		var row rawPicture
		if err := rows.Scan(&row.picture.VersionID, &row.garden, &row.editorial, &row.name, &row.uploadedBy, &row.picture.Placement); err != nil {
			rows.Close()
			return nil, err
		}
		scanned = append(scanned, row)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	list := make([]UnpreparedPicture, 0, len(scanned))
	for _, row := range scanned {
		picture := row.picture
		// The same right as in AuthorizeMediaPublicRenditionAs.
		picture.CanPrepare = acc.Place(CapMedia, PlaceIn(row.garden))
		if !picture.CanPrepare && actorID != uuid.Nil && row.uploadedBy.Valid && row.uploadedBy.UUID == actorID && acc.MediaIn(PlaceIn(row.garden)) {
			if outside, oErr := s.mediaVersionOutsideAccess(ctx, s.db, site, picture.VersionID, actorID, acc); oErr == nil && !outside {
				picture.CanPrepare = true
			}
		}
		if picture.CanPrepare || row.editorial {
			picture.Name = row.name
		}
		list = append(list, picture)
	}
	return list, nil
}

// scheduleWarnings names what visitors would miss at the planned time.
func scheduleWarnings(pictures []UnpreparedPicture) []string {
	var cover, content bool
	for _, picture := range pictures {
		cover = cover || picture.Placement == "cover"
		content = content || picture.Placement != "cover"
	}
	var warnings []string
	if cover {
		warnings = append(warnings, ScheduleCoverNotPrepared)
	}
	if content {
		warnings = append(warnings, SchedulePicturesNotPrepared)
	}
	return warnings
}
