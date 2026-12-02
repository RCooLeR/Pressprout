package storage

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
)

// PublicSitePresentation contains only the branding and date conventions a
// headless frontend may show. It deliberately excludes private General settings.
type PublicSitePresentation struct {
	SiteTitle, Tagline               string
	TimeZone, DateFormat, TimeFormat string
	WeekStart                        int
}

// ReadPublicSitePresentation reads the exact host and configured locale in one
// snapshot. An empty profile stays empty; another locale is never substituted.
func (s *Store) ReadPublicSitePresentation(ctx context.Context, site, host uuid.UUID, locale string) (PublicSitePresentation, error) {
	canonical, err := CanonicalLocale(locale)
	if err != nil || canonical != locale || site == uuid.Nil || host == uuid.Nil {
		return PublicSitePresentation{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return PublicSitePresentation{}, err
	}
	defer tx.Rollback()
	settings, err := s.readReadingSettings(ctx, tx, site, host, false)
	if err != nil {
		return PublicSitePresentation{}, err
	}
	if !settings.layout().Includes(locale) {
		return PublicSitePresentation{}, ErrNotFound
	}
	if err := s.readSiteProfiles(ctx, tx, site, host, &settings); err != nil {
		return PublicSitePresentation{}, err
	}
	general, err := scanSiteGeneral(tx.QueryRowContext(ctx, s.bind(readSiteGeneral), s.id(site)))
	if err != nil {
		return PublicSitePresentation{}, err
	}
	result := PublicSitePresentation{TimeZone: general.TimeZone, DateFormat: general.DateFormat,
		TimeFormat: general.TimeFormat, WeekStart: general.WeekStart}
	for _, entry := range settings.Locales {
		if entry.Locale == locale {
			result.SiteTitle, result.Tagline = entry.SiteProfile.SiteTitle, entry.SiteProfile.Tagline
			break
		}
	}
	return result, tx.Commit()
}
