package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

const inlineRenditionMembership = `im.content_id=p.content_id AND im.revision=p.revision AND im.site_id=p.site_id`
const inlineRenditionApproval = `JOIN public_inline_media f ON f.site_id=im.site_id AND f.version_id=im.version_id`
const inlineRenditionJoins = `
	JOIN revision_inline_images im ON ` + inlineRenditionMembership + " " + inlineRenditionApproval

// PublishedInlineRendition requires approval and an inline reference in the
// exact revision currently visible at the article's canonical host.
func (s *Store) PublishedInlineRendition(ctx context.Context, site, host, article, version uuid.UUID) (FeaturedRendition, error) {
	if site == uuid.Nil || host == uuid.Nil || article == uuid.Nil || version == uuid.Nil {
		return FeaturedRendition{}, ErrInvalid
	}
	var out FeaturedRendition
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT f.checksum,f.byte_length,f.width,f.height FROM published_items p`+
		canonicalPublicationJoins+inlineRenditionJoins+`
		WHERE p.site_id=? AND p.host_id=? AND p.content_id=? AND im.version_id=? AND p.visibility='public'`),
		s.id(site), s.id(host), s.id(article), s.id(version)).Scan(&out.Checksum, &out.Size, &out.Width, &out.Height)
	if errors.Is(err, sql.ErrNoRows) {
		return FeaturedRendition{}, ErrNotFound
	}
	return out, err
}

// PreviewInlineRendition resolves only an approved image referenced in the
// pinned revision of a live preview grant.
func (s *Store) PreviewInlineRendition(ctx context.Context, site uuid.UUID, digest [32]byte, version uuid.UUID, now time.Time) (PreviewFeaturedAsset, error) {
	result := PreviewFeaturedAsset{User: SiteUser{SiteID: site}}
	var object uuid.NullUUID
	var direct bool
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT i.content_id,i.locale,u.user_id,u.locale,u.object_id,`+effectiveRole+`,
		f.checksum,f.byte_length,f.width,f.height,im.direct_reference `+previewGrantFrom+`
		JOIN revision_inline_images im ON im.content_id=p.content_id AND im.revision=p.revision AND im.site_id=p.site_id
		JOIN public_inline_media f ON f.site_id=p.site_id AND f.version_id=im.version_id
		`+previewGrantScope+` AND p.flexible_row_id IS NULL AND im.version_id=?`),
		s.id(site), digest[:], now.UTC(), now.UTC(), s.id(version)).
		Scan(&result.ContentID, &result.Locale, &result.User.UserID, &result.User.Locale, &object,
			&result.User.Role, &result.User.Capabilities,
			&result.Rendition.Checksum, &result.Rendition.Size, &result.Rendition.Width, &result.Rendition.Height, &direct)
	if errors.Is(err, sql.ErrNoRows) {
		return PreviewFeaturedAsset{}, ErrNotFound
	}
	result.User.ObjectID = object.UUID
	// All nested sections use the article's locale. A content grant confined
	// to this article can use its direct image but cannot fetch section bytes.
	if err == nil && !direct && (object.Valid || !result.User.Allows("content.read_draft", result.Locale, result.ContentID)) {
		return PreviewFeaturedAsset{}, ErrNotFound
	}
	return result, err
}

func (s *Store) loadInlineRenditions(ctx context.Context, tx *sql.Tx, site, article uuid.UUID, revision int64) (map[uuid.UUID]FeaturedRendition, error) {
	query := `SELECT f.version_id,f.checksum,f.byte_length,f.width,f.height
		FROM revision_inline_images im JOIN public_inline_media f ON f.site_id=im.site_id AND f.version_id=im.version_id
		WHERE im.content_id=? AND im.revision=? AND im.site_id=?`
	if s.engine == PostgreSQL {
		// On articles with long histories PostgreSQL may otherwise combine
		// the revision index with a tenant-wide bitmap. Materialize just this
		// revision (at most one member per block), then check the tenant and
		// probe each approval through its unique key.
		query = `WITH members AS MATERIALIZED (
				SELECT site_id,version_id FROM revision_inline_images WHERE content_id=? AND revision=?
			) SELECT f.version_id,f.checksum,f.byte_length,f.width,f.height FROM members im
			JOIN LATERAL (SELECT f.* FROM public_inline_media f
				WHERE f.site_id=im.site_id AND f.version_id=im.version_id LIMIT 1) f ON true
			WHERE im.site_id=?`
	}
	rows, err := tx.QueryContext(ctx, s.bind(query), s.id(article), revision, s.id(site))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[uuid.UUID]FeaturedRendition)
	for rows.Next() {
		var id uuid.UUID
		var rendition FeaturedRendition
		if err := rows.Scan(&id, &rendition.Checksum, &rendition.Size, &rendition.Width, &rendition.Height); err != nil {
			return nil, err
		}
		result[id] = rendition
	}
	return result, rows.Err()
}
