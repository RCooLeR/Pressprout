package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/content"
)

// SiteSEOSettings identifies the current site defaults. Version zero means
// the site uses built-in defaults and has never saved its own settings.
type SiteSEOSettings struct {
	Version  int64           `json:"version"`
	Settings content.SiteSEO `json:"settings"`
}

// ErrSiteSEOImageUnavailable rejects a newly chosen SEO image without a
// public JPEG rendition: public pages could not show it, and social cards
// cannot show an SVG.
var ErrSiteSEOImageUnavailable = fmt.Errorf("%w: site SEO image has no public rendition", ErrInvalid)

func (s *Store) SiteSEOSettings(ctx context.Context, siteID uuid.UUID) (SiteSEOSettings, error) {
	if siteID == uuid.Nil {
		return SiteSEOSettings{}, ErrInvalid
	}
	return scanSiteSEO(s.db.QueryRowContext(ctx, s.bind("SELECT version,definition FROM site_seo_settings WHERE site_id=?"), s.id(siteID)))
}

// SetSiteSEOSettings replaces one site's metadata and advances the same
// settings dependency used by anonymous render caches in every process.
func (s *Store) SetSiteSEOSettings(ctx context.Context, siteID uuid.UUID, expected int64, settings content.SiteSEO) (SiteSEOSettings, error) {
	var result SiteSEOSettings
	err := s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		var err error
		result, err = s.setSiteSEOSettingsTx(ctx, tx, siteID, expected, settings)
		return err
	})
	if err != nil {
		return SiteSEOSettings{}, err
	}
	return result, nil
}
func (s *Store) setSiteSEOSettingsTx(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, expected int64, settings content.SiteSEO) (SiteSEOSettings, error) {
	if siteID == uuid.Nil || expected < 0 || expected == math.MaxInt64 {
		return SiteSEOSettings{}, ErrInvalid
	}
	if err := settings.Validate(); err != nil {
		return SiteSEOSettings{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	settings = settings.Normalized()
	raw, err := json.Marshal(settings)
	if err != nil {
		return SiteSEOSettings{}, err
	}
	var result SiteSEOSettings
	err = func() error {
		current, err := scanSiteSEO(tx.QueryRowContext(ctx, s.bind("SELECT version,definition FROM site_seo_settings WHERE site_id=? FOR UPDATE"), s.id(siteID)))
		if err != nil {
			return err
		}
		if current.Version != expected {
			return ErrConflict
		}
		if current.Settings.Equal(settings) {
			result = current
			return nil
		}
		// Only a newly chosen image must have a public rendition, so a later
		// withdrawn rendition never blocks saving the other defaults.
		for _, image := range settings.Images() {
			if slices.Contains(current.Settings.Images(), image) {
				continue
			}
			var present int
			err := tx.QueryRowContext(ctx, s.bind("SELECT 1 FROM public_featured_media WHERE site_id=? AND version_id=? AND media_type IN ('image/jpeg','image/webp')"),
				s.id(siteID), s.id(uuid.MustParse(image))).Scan(&present)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrSiteSEOImageUnavailable
			}
			if err != nil {
				return err
			}
		}
		if expected == 0 {
			if err = s.provisionPoint("site-seo:before-first-insert"); err != nil {
				return err
			}
			query := "INSERT INTO site_seo_settings(site_id,version,definition) VALUES (?,1,?)"
			if s.engine == PostgreSQL {
				query += " ON CONFLICT(site_id) DO NOTHING"
			}
			var inserted sql.Result
			inserted, err = tx.ExecContext(ctx, s.bind(query), s.id(siteID), string(raw))
			if err == nil {
				var count int64
				count, err = inserted.RowsAffected()
				if err == nil && count == 0 {
					return ErrConflict
				}
			}
			if uniqueViolation(err) {
				return ErrConflict
			}
		} else {
			_, err = tx.ExecContext(ctx, s.bind("UPDATE site_seo_settings SET version=?,definition=? WHERE site_id=?"), expected+1, string(raw), s.id(siteID))
		}
		if err != nil {
			return err
		}
		// Sitemaps, feeds and alternates filter in SQL, so the noindex types
		// are mirrored in a table that changes with the settings.
		if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM site_seo_noindex_types WHERE site_id=?"), s.id(siteID)); err != nil {
			return err
		}
		for _, key := range settings.NoIndexTypes() {
			if _, err := tx.ExecContext(ctx, s.bind("INSERT INTO site_seo_noindex_types(site_id,type_key) VALUES (?,?)"), s.id(siteID), key); err != nil {
				return err
			}
		}
		query := "INSERT INTO dependency_generations(site_id,scope,scope_key,generation) VALUES (?,'settings','',1)"
		if s.engine == PostgreSQL {
			query += " ON CONFLICT(site_id,scope,scope_key) DO UPDATE SET generation=dependency_generations.generation+1"
		} else {
			query += " ON DUPLICATE KEY UPDATE generation=generation+1"
		}
		if _, err := tx.ExecContext(ctx, s.bind(query), s.id(siteID)); err != nil {
			return err
		}
		result = SiteSEOSettings{Version: expected + 1, Settings: settings}
		return nil
	}()
	if err != nil {
		return SiteSEOSettings{}, err
	}
	return result, nil
}

// SiteSEOImageRendition returns the public rendition of a media version only
// while the site's SEO settings name it as the social image or logo.
func (s *Store) SiteSEOImageRendition(ctx context.Context, siteID, version uuid.UUID) (FeaturedRendition, error) {
	if siteID == uuid.Nil || version == uuid.Nil {
		return FeaturedRendition{}, ErrInvalid
	}
	current, err := s.SiteSEOSettings(ctx, siteID)
	if err != nil {
		return FeaturedRendition{}, err
	}
	if !slices.Contains(current.Settings.Images(), version.String()) {
		return FeaturedRendition{}, ErrNotFound
	}
	var out FeaturedRendition
	// Social cards and logos need raster pixels: an SVG cover rendition is not one.
	err = s.db.QueryRowContext(ctx, s.bind("SELECT checksum,byte_length,width,height,media_type FROM public_featured_media WHERE site_id=? AND version_id=? AND media_type IN ('image/jpeg','image/webp')"),
		s.id(siteID), s.id(version)).Scan(&out.Checksum, &out.Size, &out.Width, &out.Height, &out.MediaType)
	if errors.Is(err, sql.ErrNoRows) {
		return FeaturedRendition{}, ErrNotFound
	}
	return out, err
}

func scanSiteSEO(row *sql.Row) (SiteSEOSettings, error) {
	var result SiteSEOSettings
	var raw []byte
	if err := row.Scan(&result.Version, &raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return result, nil
		}
		return SiteSEOSettings{}, err
	}
	settings, err := decodeSiteSEO(raw)
	result.Settings = settings
	return result, err
}

func decodeSiteSEO(raw []byte) (content.SiteSEO, error) {
	var settings content.SiteSEO
	if len(raw) != 0 {
		if err := json.Unmarshal(raw, &settings); err != nil || settings.Validate() != nil {
			return content.SiteSEO{}, errors.New("stored site SEO settings are invalid")
		}
	}
	return settings, nil
}
