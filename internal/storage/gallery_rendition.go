package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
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
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT f.checksum,f.byte_length,f.width,f.height,f.media_type FROM published_items p`+
		canonicalPublicationJoins+galleryDeliveryJoins+`
		WHERE p.site_id=? AND `+publicMediaHostSQL+` AND p.content_id=? AND g.version_id=? AND p.visibility='public' LIMIT 1`),
		s.id(site), s.id(host), s.id(host), s.id(article), s.id(version)).Scan(&result.Checksum, &result.Size, &result.Width, &result.Height, &result.MediaType)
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
	var rowID uuid.NullUUID
	var agentConnID uuid.NullUUID
	var fieldID uuid.UUID
	item := PublishedItem{SiteID: site}
	var retained, active int64
	gate, gateArgs := previewArticleGrantGate(now)
	qArgs := append([]any{s.id(site), digest[:], now.UTC(), now.UTC()}, gateArgs...)
	qArgs = append(qArgs, s.id(version))
	err = tx.QueryRowContext(ctx, s.bind(`SELECT i.content_id,i.garden_id,i.owner_id,i.locale,u.user_id,p.agent_connection_id,
		p.flexible_row_id,i.type_id,a.revision,a.schema_version,t.active_schema_version,g.field_id,
		f.checksum,f.byte_length,f.width,f.height,f.media_type `+previewGrantFrom+galleryDeliveryJoins+`
 `+
		previewGrantScopeBase+gate+` AND g.version_id=? LIMIT 1`),
		qArgs...).
		Scan(&result.ContentID, &result.GardenID, &result.OwnerID, &result.Locale, &result.User.UserID, &agentConnID,
			&rowID, &item.TypeID, &item.Revision, &retained, &active, &fieldID,
			&result.Rendition.Checksum, &result.Rendition.Size, &result.Rendition.Width, &result.Rendition.Height, &result.Rendition.MediaType)
	if errors.Is(err, sql.ErrNoRows) {
		return PreviewFeaturedAsset{}, ErrNotFound
	}
	if err != nil {
		return PreviewFeaturedAsset{}, err
	}
	result.TypeID = item.TypeID
	target := TargetFor(result.GardenID, result.Locale, result.TypeID, result.OwnerID)
	ug, _, err := s.loadPreviewHolderAccess(ctx, tx, site, result.User.UserID, agentConnID, target, now)
	if err != nil {
		return PreviewFeaturedAsset{}, err
	}
	result.User.UserGrant = ug
	item.ContentID, item.Locale = result.ContentID, result.Locale
	allowed := true
	if rowID.Valid {
		allowed, err = s.flexiblePreviewGalleryMember(ctx, tx, item, retained, active, rowID.UUID, version)
	}
	if err != nil {
		return PreviewFeaturedAsset{}, err
	}
	if !allowed {
		return PreviewFeaturedAsset{}, ErrNotFound
	}
	return result, tx.Commit()
}

// A version can occur in many rows or fields. Resolve each approved image
// once per revision; the immutable field document supplies occurrence order.
func (s *Store) themeGalleryImages(ctx context.Context, tx *sql.Tx, item PublishedItem, retainedVersion, activeVersion int64, versions ...uuid.UUID) (map[uuid.UUID]content.BlockImage, error) {
	query := `SELECT DISTINCT g.version_id,f.width,f.height,f.media_type FROM revision_gallery_images g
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
		var mediaType string
		if err := rows.Scan(&version, &image.Width, &image.Height, &mediaType); err != nil {
			return nil, err
		}
		image.URL = content.GalleryImagePath(item.ContentID, version, mediaType)
		images[version] = image
	}
	return images, rows.Err()
}
