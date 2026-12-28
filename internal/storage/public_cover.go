package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

const featuredRenditionMembership = `f.site_id=p.site_id AND f.version_id=a.featured_image_version_id`
const featuredRenditionJoin = `JOIN public_featured_media f ON ` + featuredRenditionMembership

// FeaturedRendition describes a public rendition: a re-encoded JPEG or a
// sanitized SVG (MediaType). Its checksum names a private-store blob. Public
// delivery requires the publication query below.
type FeaturedRendition struct {
	Checksum      string
	Size          int64
	Width, Height int
	MediaType     string
}

// FeaturedImageSource returns the site-scoped blob metadata needed by the
// operator's rendition job, independent of its current editorial visibility.
func (s *Store) FeaturedImageSource(ctx context.Context, site, version uuid.UUID) (PrivateFileVersion, error) {
	return s.PrivateFileBlob(ctx, site, version)
}

// PrivateFileBlob finds the immutable blob digest and size for a scoped version.
func (s *Store) PrivateFileBlob(ctx context.Context, site, version uuid.UUID) (PrivateFileVersion, error) {
	if site == uuid.Nil || version == uuid.Nil {
		return PrivateFileVersion{}, ErrInvalid
	}
	source := PrivateFileVersion{ID: version}
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT checksum,byte_length,detected_type FROM private_file_versions
		WHERE site_id=? AND version_id=?`), s.id(site), s.id(version)).Scan(&source.Checksum, &source.Size, &source.ContentType)
	if errors.Is(err, sql.ErrNoRows) {
		return PrivateFileVersion{}, ErrNotFound
	}
	return source, err
}

// SetFeaturedRendition serializes approval and revocation on an immutable
// source row. The public gate and the binary route both consult the same row
// in public_featured_media, so a withdrawal is visible at the next request.
func (s *Store) SetFeaturedRendition(ctx context.Context, site, version uuid.UUID, rendition *FeaturedRendition) error {
	return s.setImageRendition(ctx, site, version, rendition, "public_featured_media", "")
}

// ReplaceFeaturedRendition remakes an approved cover rendition. It returns
// ErrConflict unless checksum still names the approved one, so a picture that
// was withdrawn meanwhile stays withdrawn.
func (s *Store) ReplaceFeaturedRendition(ctx context.Context, site, version uuid.UUID, checksum string, rendition FeaturedRendition) error {
	return s.setImageRendition(ctx, site, version, &rendition, "public_featured_media", checksum)
}

// ReplaceInlineRendition is ReplaceFeaturedRendition for inline delivery.
func (s *Store) ReplaceInlineRendition(ctx context.Context, site, version uuid.UUID, checksum string, rendition FeaturedRendition) error {
	return s.setImageRendition(ctx, site, version, &rendition, "public_inline_media", checksum)
}

// SetInlineRendition controls consent for inline delivery independently of cover consent.
func (s *Store) SetInlineRendition(ctx context.Context, site, version uuid.UUID, rendition *FeaturedRendition) error {
	return s.setImageRendition(ctx, site, version, rendition, "public_inline_media", "")
}

// setImageRendition replaces only the rendition named by expected, unless that is empty.
func (s *Store) setImageRendition(ctx context.Context, site, version uuid.UUID, rendition *FeaturedRendition, table, expected string) error {
	if rendition != nil && rendition.MediaType == "" {
		// The zero value is the historic format.
		jpeg := *rendition
		jpeg.MediaType = content.JPEGRendition
		rendition = &jpeg
	}
	if site == uuid.Nil || version == uuid.Nil || (rendition != nil && (!downloadDigest(rendition.Checksum) || rendition.Size < 1 || rendition.Width < 1 || rendition.Height < 1 ||
		rendition.MediaType != content.JPEGRendition && rendition.MediaType != content.WebPRendition && rendition.MediaType != content.SVGRendition)) {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		var detected string
		err := tx.QueryRowContext(ctx, s.bind(`SELECT detected_type FROM private_file_versions WHERE site_id=? AND version_id=? FOR UPDATE`), s.id(site), s.id(version)).Scan(&detected)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		// An SVG original has only a sanitized SVG rendition; rasters have JPEG or WebP ones.
		if rendition != nil && (!IsEditorialImage(detected) || (detected == content.SVGRendition) != (rendition.MediaType == content.SVGRendition)) {
			return ErrInvalid
		}
		var previous string
		err = tx.QueryRowContext(ctx, s.bind(`SELECT checksum FROM `+table+` WHERE site_id=? AND version_id=?`), s.id(site), s.id(version)).Scan(&previous)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		previous = strings.TrimSpace(previous)
		if expected != "" && previous != expected {
			return ErrConflict
		}
		rows, err := tx.ExecContext(ctx, s.bind(`DELETE FROM `+table+` WHERE site_id=? AND version_id=?`), s.id(site), s.id(version))
		if err != nil {
			return err
		}
		if rendition != nil {
			_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO `+table+` (site_id,version_id,checksum,byte_length,width,height,media_type)
				VALUES (?,?,?,?,?,?,?)`), s.id(site), s.id(version), rendition.Checksum, rendition.Size, rendition.Width, rendition.Height, rendition.MediaType)
			if err != nil {
				return err
			}
		}
		// A withdrawn or replaced rendition releases its bytes to the media prune.
		if previous != "" && (rendition == nil || rendition.Checksum != previous) {
			if err := s.releaseBlobs(ctx, tx, []string{previous}); err != nil {
				return err
			}
		}
		if table != "public_inline_media" {
			return nil
		}
		if rendition == nil {
			removed, err := rows.RowsAffected()
			if err != nil || removed == 0 {
				return err
			}
		}
		if err := s.advancePosterGeneration(ctx, tx, site, version); err != nil {
			return err
		}
		return s.advanceInlineImagesGeneration(ctx, tx, site)
	})
}

func (s *Store) advanceInlineImagesGeneration(ctx context.Context, tx *sql.Tx, site uuid.UUID) error {
	query := "INSERT INTO dependency_generations(site_id,scope,scope_key,generation) VALUES (?,'inline-images','',1)"
	if s.engine == PostgreSQL {
		query += " ON CONFLICT(site_id,scope,scope_key) DO UPDATE SET generation=dependency_generations.generation+1"
	} else {
		query += " ON DUPLICATE KEY UPDATE generation=generation+1"
	}
	_, err := tx.ExecContext(ctx, s.bind(query), s.id(site))
	return err
}

// publicMediaHostSQL authorizes public media delivery for a request served by host:
//   - directly on p.host_id when its garden (and parent, if nested) is not closed
//     (covering bare fixtures, main garden, separate-host gardens, and direct garden lookups), OR
//   - from the site's main garden host (main_slot = 1) for any article published in an
//     effectively open path-prefixed garden or child garden of the same site.
// Closed gardens, children of closed parents, and separate-host gardens accessed via
// another host are refused.
const publicMediaHostSQL = `(
	(p.host_id=? AND NOT EXISTS (
		SELECT 1 FROM gardens g
		LEFT JOIN gardens gp ON gp.site_id=g.site_id AND gp.garden_id=g.parent_garden_id
		WHERE g.site_id=p.site_id AND g.garden_id=p.host_id
			AND (g.state='closed' OR (gp.garden_id IS NOT NULL AND gp.state='closed'))
	))
	OR (
		EXISTS (SELECT 1 FROM gardens mh WHERE mh.site_id=p.site_id AND mh.garden_id=? AND mh.main_slot=1)
		AND EXISTS (
			SELECT 1 FROM gardens g
			LEFT JOIN gardens gp ON gp.site_id=g.site_id AND gp.garden_id=g.parent_garden_id
			WHERE g.site_id=p.site_id AND g.garden_id=p.host_id
				AND g.state='open' AND (gp.garden_id IS NULL OR gp.state='open')
		)
	)
)`

// PublishedFeaturedRendition scopes access to one article published on host
// (or on an open path-prefixed garden served by the main host). Knowing a
// source UUID or an old cover URL grants no access. It also permits a published
// article's explicit seo.image_version_id override when it has a raster public rendition.
func (s *Store) PublishedFeaturedRendition(ctx context.Context, site, host, article, version uuid.UUID) (FeaturedRendition, error) {
	if site == uuid.Nil || host == uuid.Nil || article == uuid.Nil || version == uuid.Nil {
		return FeaturedRendition{}, ErrInvalid
	}
	var out FeaturedRendition
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT f.checksum,f.byte_length,f.width,f.height,f.media_type FROM published_items p`+
		canonicalPublicationJoins+" "+featuredRenditionJoin+`
		WHERE p.site_id=? AND `+publicMediaHostSQL+` AND p.content_id=? AND f.version_id=? AND p.visibility='public'`),
		s.id(site), s.id(host), s.id(host), s.id(article), s.id(version)).Scan(&out.Checksum, &out.Size, &out.Width, &out.Height, &out.MediaType)
	if err == nil {
		return out, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return FeaturedRendition{}, err
	}
	var body []byte
	err = s.db.QueryRowContext(ctx, s.bind(`SELECT a.body,f.checksum,f.byte_length,f.width,f.height,f.media_type FROM published_items p`+
		canonicalPublicationJoins+` JOIN public_featured_media f ON f.site_id=p.site_id AND f.version_id=?
		WHERE p.site_id=? AND `+publicMediaHostSQL+` AND p.content_id=? AND p.visibility='public' AND f.media_type IN ('image/jpeg','image/webp')`),
		s.id(version), s.id(site), s.id(host), s.id(host), s.id(article)).Scan(&body, &out.Checksum, &out.Size, &out.Width, &out.Height, &out.MediaType)
	if errors.Is(err, sql.ErrNoRows) {
		return FeaturedRendition{}, ErrNotFound
	}
	if err != nil {
		return FeaturedRendition{}, err
	}
	if content.ReadSEO(body).ImageVersionID != version {
		return FeaturedRendition{}, ErrNotFound
	}
	return out, nil
}

// revisionCoverPrepared reports whether a revision's cover, when it has one, has
// the public rendition publication shows. Without it the article publishes with
// no cover image.
func (s *Store) revisionCoverPrepared(ctx context.Context, tx *sql.Tx, site, content uuid.UUID, revision int64) (bool, error) {
	var missing bool
	err := tx.QueryRowContext(ctx, s.bind(`SELECT a.featured_image_version_id IS NOT NULL AND NOT EXISTS (
		SELECT 1 FROM public_featured_media f WHERE f.site_id=? AND f.version_id=a.featured_image_version_id
	) FROM article_revisions a WHERE a.content_id=? AND a.revision=?`), s.id(site), s.id(content), revision).Scan(&missing)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	return !missing, err
}

// ApprovedRenditionRecord identifies one currently approved public image
// rendition (featured or inline) for maintenance or regeneration.
type ApprovedRenditionRecord struct {
	SiteID    uuid.UUID
	VersionID uuid.UUID
	Placement string
	Rendition FeaturedRendition
}

// RenditionSiteIDs returns all distinct site IDs that have approved featured
// or inline renditions, sorted ascending.
func (s *Store) RenditionSiteIDs(ctx context.Context) ([]uuid.UUID, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT site_id FROM public_featured_media
		UNION SELECT site_id FROM public_inline_media ORDER BY site_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sites []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		sites = append(sites, id)
	}
	return sites, rows.Err()
}

// ApprovedRenditionsPage enumerates approved public renditions for one site
// and placement ("featured" or "inline"), optionally filtered by mediaType
// (for example "image/webp"). Keyset pagination orders by version_id.
func (s *Store) ApprovedRenditionsPage(ctx context.Context, siteID uuid.UUID, placement, mediaType string, after uuid.UUID, limit int) ([]ApprovedRenditionRecord, error) {
	if siteID == uuid.Nil || limit < 1 || limit > 256 {
		return nil, ErrInvalid
	}
	var table string
	switch placement {
	case "featured":
		table = "public_featured_media"
	case "inline":
		table = "public_inline_media"
	default:
		return nil, ErrInvalid
	}
	query := `SELECT version_id,checksum,byte_length,width,height,media_type FROM ` + table + ` WHERE site_id=?`
	args := []any{s.id(siteID)}
	if mediaType != "" {
		query += ` AND media_type=?`
		args = append(args, mediaType)
	}
	if after != uuid.Nil {
		query += ` AND version_id>?`
		args = append(args, s.id(after))
	}
	query += ` ORDER BY version_id LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ApprovedRenditionRecord, 0, limit)
	for rows.Next() {
		rec := ApprovedRenditionRecord{SiteID: siteID, Placement: placement}
		if err := rows.Scan(&rec.VersionID, &rec.Rendition.Checksum, &rec.Rendition.Size, &rec.Rendition.Width, &rec.Rendition.Height, &rec.Rendition.MediaType); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}
