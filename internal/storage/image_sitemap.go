package storage

import (
	"bytes"
	"context"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

const (
	imageSitemapShardSize = 64
	MaxImageSitemapRows   = 96
	MaxImageSitemapImages = 1000
)

// ImageSitemapEntry holds a canonical article path and its public rendition paths.
type ImageSitemapEntry struct {
	Path   string
	Images []string
}

// Use existence probes so repeated uses of an image cannot affect boundaries.
// The publication index narrows the scan to one host and the revision indexes
// let the probes find members of the selected revision without reading bodies.
// Check the canonical route after finding an image so sparse sites need fewer
// route lookups even when the database chooses to scan the whole host.
// A scalar gallery lookup keeps MariaDB from materializing approved gallery
// memberships across all revisions for every keyset read.
func (s *Store) imageSitemapPublications() string {
	// Read the current type policy in the same snapshot as revision flags.
	excluded := `JSON_UNQUOTE(JSON_EXTRACT(seo.definition, CONCAT('$.types.', JSON_QUOTE(CONVERT(t.api_key USING utf8mb4)), '.robots.noimageindex')))`
	if s.engine == PostgreSQL {
		excluded = `seo.definition->'types'->(t.api_key::text)->'robots'->>'noimageindex'`
	}
	return ` FROM published_items p` + activePublicationJoins +
		` LEFT JOIN site_seo_settings seo ON seo.site_id=p.site_id` +
		` WHERE ` + indexablePublication + ` AND p.noimageindex=FALSE AND COALESCE(` + excluded + `,'false') <> 'true' AND CASE WHEN (
		EXISTS (SELECT 1 FROM public_featured_media f WHERE ` + featuredRenditionMembership + `)
		OR EXISTS (SELECT 1 FROM revision_inline_images im ` + inlineRenditionApproval + ` WHERE ` + inlineRenditionMembership + `)
		OR (SELECT 1 FROM revision_gallery_images g ` + galleryRenditionApproval + `
			JOIN schema_gallery_fields retained ON retained.field_id=g.field_id
			JOIN schema_gallery_fields active ON active.field_id=g.field_id
			WHERE ` + galleryRenditionMembership + ` AND ` + retainedGallerySchema + ` AND ` + activeGallerySchema + ` LIMIT 1) IS NOT NULL
	) THEN EXISTS (SELECT 1 FROM routes r WHERE ` + canonicalRouteMembership + `) ELSE FALSE END`
}

func (s *Store) imageSitemapAnchorQuery() string {
	return `SELECT content_id FROM (
		SELECT content_id, ROW_NUMBER() OVER (ORDER BY content_id) AS run_position FROM (
			SELECT p.content_id` + s.imageSitemapPublications() + ` ORDER BY p.content_id LIMIT ?
		) AS eligible
	) AS numbered WHERE MOD(run_position-1,?)=0 ORDER BY content_id LIMIT ?`
}

// ImageSitemapAnchors returns one keyset boundary per 64 image-bearing articles.
// An extra boundary lets the caller detect sitemap index overflow.
func (s *Store) ImageSitemapAnchors(ctx context.Context, siteID, hostID uuid.UUID) ([]uuid.UUID, error) {
	if siteID == uuid.Nil || hostID == uuid.Nil {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, s.bind(s.imageSitemapAnchorQuery()), s.id(siteID), s.id(hostID),
		MaxSitemapShards*imageSitemapShardSize+1, imageSitemapShardSize, MaxSitemapShards+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var anchors []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		anchors = append(anchors, id)
	}
	return anchors, rows.Err()
}

const imageSitemapMemberSources = `
	SELECT p.content_id, 1 AS rendition_kind, f.version_id, f.media_type
		FROM eligible p JOIN article_revisions a ON a.content_id=p.content_id AND a.revision=p.revision AND a.type_id=p.type_id
		` + featuredRenditionJoin + `
	UNION ALL
	SELECT p.content_id, 2 AS rendition_kind, f.version_id, f.media_type
		FROM eligible p` + inlineRenditionJoins + `
	UNION ALL
	SELECT DISTINCT p.content_id, 3 AS rendition_kind, f.version_id, f.media_type
		FROM eligible p JOIN article_revisions a ON a.content_id=p.content_id AND a.revision=p.revision AND a.type_id=p.type_id
		JOIN content_types t ON t.type_id=p.type_id AND t.site_id=p.site_id` + galleryDeliveryJoins

var imageSitemapRenditionPaths = [...]func(uuid.UUID, uuid.UUID, string) string{
	content.FeaturedImagePath, content.InlineImagePath, content.GalleryImagePath,
}

// Limit articles before joining their image members. One statement keeps
// eligibility and approval reads on the same database snapshot. Distinct
// URLs are ranked so only the protocol's image cap crosses the connection.
// Carry the canonical path on the first image row only.
const imageSitemapEntryTail = ` ORDER BY p.content_id LIMIT ?), members AS (` + imageSitemapMemberSources + `), ranked AS (
		SELECT content_id,rendition_kind,version_id,media_type,
			ROW_NUMBER() OVER (PARTITION BY content_id ORDER BY rendition_kind,version_id) AS image_position
		FROM members
	) SELECT m.content_id,COALESCE(p.canonical_path,''),m.rendition_kind,m.version_id,m.media_type FROM ranked m
	LEFT JOIN eligible p ON p.content_id=m.content_id AND m.image_position=1
	WHERE m.image_position<=? ORDER BY m.content_id,m.image_position`

// ImageSitemapEntries reads a keyset range with an inclusive start and an
// exclusive end. A nil end leaves the range open. The range allows some
// publication churn and returns one extra article if the range overflows.
func (s *Store) ImageSitemapEntries(ctx context.Context, siteID, hostID, start, end uuid.UUID) ([]ImageSitemapEntry, error) {
	if siteID == uuid.Nil || hostID == uuid.Nil || (end != uuid.Nil && bytes.Compare(start[:], end[:]) >= 0) {
		return nil, ErrInvalid
	}
	query := `WITH eligible AS (SELECT p.content_id,p.canonical_path,p.site_id,p.type_id,p.revision` +
		s.imageSitemapPublications() + ` AND p.content_id>=?`
	args := []any{s.id(siteID), s.id(hostID), s.id(start)}
	if end != uuid.Nil {
		query += ` AND p.content_id<?`
		args = append(args, s.id(end))
	}
	query += imageSitemapEntryTail
	rows, err := s.db.QueryContext(ctx, s.bind(query), append(args, MaxImageSitemapRows+1, MaxImageSitemapImages)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []ImageSitemapEntry
	var previous uuid.UUID
	for rows.Next() {
		var id, version uuid.UUID
		var path, mediaType string
		var kind int
		if err := rows.Scan(&id, &path, &kind, &version, &mediaType); err != nil {
			return nil, err
		}
		if len(entries) == 0 || id != previous {
			entries = append(entries, ImageSitemapEntry{Path: path})
			previous = id
		}
		entry := &entries[len(entries)-1]
		entry.Images = append(entry.Images, imageSitemapRenditionPaths[kind-1](id, version, mediaType))
	}
	return entries, rows.Err()
}
