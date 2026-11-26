package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/content"
	"pressprout/internal/diagnostics"
)

// Both the retained and current schema must allow this field and its
// ancestors. A gallery selection never grants access to a block-image URL.
const galleryRenditionMembership = `g.content_id=a.content_id AND g.revision=a.revision AND g.site_id=p.site_id`
const retainedGallerySchema = `retained.type_id=a.type_id AND retained.schema_version=a.schema_version`
const activeGallerySchema = `active.type_id=t.type_id AND active.schema_version=t.active_schema_version`
const galleryRenditionApproval = `JOIN public_inline_media f ON f.site_id=g.site_id AND f.version_id=g.version_id`
const galleryDeliveryJoins = `
	JOIN revision_gallery_images g ON ` + galleryRenditionMembership + `
	JOIN schema_gallery_fields retained ON retained.field_id=g.field_id AND ` + retainedGallerySchema + `
	JOIN schema_gallery_fields active ON active.field_id=g.field_id AND ` + activeGallerySchema + `
	` + galleryRenditionApproval

// PublishedGalleryRendition authorizes one byte request against the current
// publication. A replacement draft or an approval on another site cannot grant access.
func (s *Store) PublishedGalleryRendition(ctx context.Context, site, host, article, version uuid.UUID) (FeaturedRendition, error) {
	if site == uuid.Nil || host == uuid.Nil || article == uuid.Nil || version == uuid.Nil {
		return FeaturedRendition{}, ErrInvalid
	}
	var result FeaturedRendition
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT f.checksum,f.byte_length,f.width,f.height FROM published_items p`+
		canonicalPublicationJoins+galleryDeliveryJoins+`
		WHERE p.site_id=? AND p.host_id=? AND p.content_id=? AND g.version_id=? AND p.visibility='public' LIMIT 1`),
		s.id(site), s.id(host), s.id(article), s.id(version)).Scan(&result.Checksum, &result.Size, &result.Width, &result.Height)
	if errors.Is(err, sql.ErrNoRows) {
		return FeaturedRendition{}, ErrNotFound
	}
	return result, err
}

// PreviewGalleryRendition uses the grant's pinned revision and returns the
// issuer's current permissions for the preview handler's object and locale checks.
func (s *Store) PreviewGalleryRendition(ctx context.Context, site uuid.UUID, digest [32]byte, version uuid.UUID, now time.Time) (PreviewFeaturedAsset, error) {
	result := PreviewFeaturedAsset{User: SiteUser{SiteID: site}}
	// Keep role, revision, row membership and rendition approval in one
	// snapshot. Two flexible rows may use the very same gallery field ID.
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return PreviewFeaturedAsset{}, err
	}
	defer tx.Rollback()
	var object, rowID uuid.NullUUID
	var fieldID uuid.UUID
	var hasFieldRoles bool
	item := PublishedItem{SiteID: site}
	var retained, active int64
	err = tx.QueryRowContext(ctx, s.bind(`SELECT i.content_id,i.locale,u.user_id,u.locale,u.object_id,`+effectiveRole+`,
		p.flexible_row_id,i.type_id,a.revision,a.schema_version,t.active_schema_version,g.field_id,policy.has_editorial_field_roles,
		f.checksum,f.byte_length,f.width,f.height `+previewGrantFrom+galleryDeliveryJoins+`
		JOIN schema_versions policy ON policy.type_id=t.type_id AND policy.schema_version=t.active_schema_version `+
		previewGrantScope+` AND g.version_id=? LIMIT 1`),
		s.id(site), digest[:], now.UTC(), now.UTC(), s.id(version)).
		Scan(&result.ContentID, &result.Locale, &result.User.UserID, &result.User.Locale, &object,
			&result.User.Role, &result.User.Capabilities, &rowID, &item.TypeID, &item.Revision, &retained, &active, &fieldID, &hasFieldRoles,
			&result.Rendition.Checksum, &result.Rendition.Size, &result.Rendition.Width, &result.Rendition.Height)
	if errors.Is(err, sql.ErrNoRows) {
		return PreviewFeaturedAsset{}, ErrNotFound
	}
	if err != nil {
		return PreviewFeaturedAsset{}, err
	}
	item.ContentID, item.Locale = result.ContentID, result.Locale
	allowed := true
	switch {
	case rowID.Valid:
		allowed, err = s.flexiblePreviewGalleryMember(ctx, tx, item, retained, active, rowID.UUID, version, result.User.Role)
	case hasFieldRoles && result.User.Role != "admin":
		allowed, err = s.previewGalleryFieldAllowed(ctx, tx, item, retained, active, version, fieldID, result.User.Role)
	}
	if err != nil {
		return PreviewFeaturedAsset{}, err
	}
	if !allowed {
		return PreviewFeaturedAsset{}, ErrNotFound
	}
	result.User.ObjectID = object.UUID
	return result, tx.Commit()
}

func (s *Store) previewGalleryFieldAllowed(ctx context.Context, tx *sql.Tx, item PublishedItem, retained, active int64, version, firstField uuid.UUID, role string) (bool, error) {
	current, err := s.retainedSchema(ctx, tx, item.TypeID, active)
	if err != nil {
		return false, err
	}
	hidden := HiddenEditorialFields(current, role)
	if !hidden[firstField] {
		return true, nil
	}
	// The same version can also be present in an allowed gallery. Use the
	// indexed selection rows to check memberships without loading the draft.
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT DISTINCT g.field_id FROM revision_gallery_images g
		JOIN schema_gallery_fields retained ON retained.type_id=? AND retained.schema_version=? AND retained.field_id=g.field_id
		JOIN schema_gallery_fields active ON active.type_id=? AND active.schema_version=? AND active.field_id=g.field_id
		WHERE g.content_id=? AND g.revision=? AND g.site_id=? AND g.version_id=?`),
		s.id(item.TypeID), retained, s.id(item.TypeID), active, s.id(item.ContentID), item.Revision, s.id(item.SiteID), s.id(version))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return false, err
		}
		if !hidden[id] {
			return true, nil
		}
	}
	return false, rows.Err()
}

// A version can occur in many rows or fields. Resolve each approved image
// once per revision; the immutable field document supplies occurrence order.
func (s *Store) themeGalleryImages(ctx context.Context, tx *sql.Tx, item PublishedItem, retainedVersion, activeVersion int64, versions ...uuid.UUID) (map[uuid.UUID]content.BlockImage, error) {
	query := `SELECT DISTINCT g.version_id,f.width,f.height FROM revision_gallery_images g
		JOIN public_inline_media f ON f.site_id=g.site_id AND f.version_id=g.version_id
		JOIN schema_gallery_fields retained ON retained.type_id=? AND retained.schema_version=? AND retained.field_id=g.field_id
		JOIN schema_gallery_fields active ON active.type_id=? AND active.schema_version=? AND active.field_id=g.field_id
		WHERE g.content_id=? AND g.revision=? AND g.site_id=?`
	args := []any{s.id(item.TypeID), retainedVersion, s.id(item.TypeID), activeVersion, s.id(item.ContentID), item.Revision, s.id(item.SiteID)}
	if len(versions) > 0 {
		query += " AND g.version_id IN (" + strings.Repeat("?,", len(versions)-1) + "?)"
		for _, version := range versions {
			args = append(args, s.id(version))
		}
	}
	started := time.Now()
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	diagnostics.SQL(ctx, "gallery_renditions", query, started)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	images := make(map[uuid.UUID]content.BlockImage)
	for rows.Next() {
		var version uuid.UUID
		var image content.BlockImage
		if err := rows.Scan(&version, &image.Width, &image.Height); err != nil {
			return nil, err
		}
		image.URL = content.GalleryImagePath(item.ContentID, version)
		images[version] = image
	}
	return images, rows.Err()
}
