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
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT f.checksum,f.byte_length,f.width,f.height,f.media_type FROM published_items p`+
		canonicalPublicationJoins+inlineRenditionJoins+`
		WHERE p.site_id=? AND `+publicMediaHostSQL+` AND p.content_id=? AND im.version_id=? AND p.visibility='public'`),
		s.id(site), s.id(host), s.id(host), s.id(article), s.id(version)).Scan(&out.Checksum, &out.Size, &out.Width, &out.Height, &out.MediaType)
	if errors.Is(err, sql.ErrNoRows) {
		return FeaturedRendition{}, ErrNotFound
	}
	return out, err
}

// PreviewInlineRendition resolves only an approved image referenced in the
// pinned revision of a live preview grant.
func (s *Store) PreviewInlineRendition(ctx context.Context, site uuid.UUID, digest [32]byte, version uuid.UUID, now time.Time) (PreviewFeaturedAsset, error) {
	result := PreviewFeaturedAsset{User: SiteUser{SiteID: site}}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return PreviewFeaturedAsset{}, err
	}
	defer tx.Rollback()
	var gardenID, typeID, ownerID uuid.UUID
	var agentConnID uuid.NullUUID
	var direct bool
	gate, gateArgs := previewArticleGrantGate(now)
	qArgs := append([]any{s.id(site), digest[:], now.UTC(), now.UTC()}, gateArgs...)
	qArgs = append(qArgs, s.id(version))
	err = tx.QueryRowContext(ctx, s.bind(`SELECT i.content_id,i.garden_id,i.locale,i.type_id,i.owner_id,u.user_id,p.agent_connection_id,
		f.checksum,f.byte_length,f.width,f.height,f.media_type,im.direct_reference `+previewGrantFrom+`
		JOIN revision_inline_images im ON im.content_id=p.content_id AND im.revision=p.revision AND im.site_id=p.site_id
		JOIN public_inline_media f ON f.site_id=p.site_id AND f.version_id=im.version_id
		`+previewGrantScopeBase+gate+` AND p.flexible_row_id IS NULL AND im.version_id=?`),
		qArgs...).
		Scan(&result.ContentID, &gardenID, &result.Locale, &typeID, &ownerID, &result.User.UserID, &agentConnID,
			&result.Rendition.Checksum, &result.Rendition.Size, &result.Rendition.Width, &result.Rendition.Height, &result.Rendition.MediaType, &direct)
	if errors.Is(err, sql.ErrNoRows) {
		return PreviewFeaturedAsset{}, ErrNotFound
	}
	if err != nil {
		return PreviewFeaturedAsset{}, err
	}
	target := TargetFor(gardenID, result.Locale, typeID, ownerID)
	ug, acc, err := s.loadPreviewHolderAccess(ctx, tx, site, result.User.UserID, agentConnID, target, now)
	if err != nil {
		return PreviewFeaturedAsset{}, err
	}
	result.GardenID, result.TypeID, result.OwnerID = gardenID, typeID, ownerID
	result.User.UserGrant = ug
	// All nested sections use the article's locale.
	if !direct && !acc.Item(CapReadDraft, target) {
		return PreviewFeaturedAsset{}, ErrNotFound
	}
	return result, tx.Commit()
}

func (s *Store) loadInlineRenditions(ctx context.Context, tx *sql.Tx, site, article uuid.UUID, revision int64) (map[uuid.UUID]FeaturedRendition, error) {
	query := `SELECT f.version_id,f.checksum,f.byte_length,f.width,f.height,f.media_type
		FROM revision_inline_images im JOIN public_inline_media f ON f.site_id=im.site_id AND f.version_id=im.version_id
		WHERE im.content_id=? AND im.revision=? AND im.site_id=?`
	if s.engine == PostgreSQL {
		// On articles with long histories PostgreSQL may otherwise combine
		// the revision index with a tenant-wide bitmap. Materialize just this
		// revision (at most one member per block), then check the tenant and
		// probe each approval through its unique key.
		query = `WITH members AS MATERIALIZED (
				SELECT site_id,version_id FROM revision_inline_images WHERE content_id=? AND revision=?
			) SELECT f.version_id,f.checksum,f.byte_length,f.width,f.height,f.media_type FROM members im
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
		if err := rows.Scan(&id, &rendition.Checksum, &rendition.Size, &rendition.Width, &rendition.Height, &rendition.MediaType); err != nil {
			return nil, err
		}
		result[id] = rendition
	}
	return result, rows.Err()
}
