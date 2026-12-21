package storage

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// PublicSitePresentation contains the homepage, branding and date conventions a
// headless frontend may show. It deliberately excludes private General settings.
type PublicSitePresentation struct {
	HomepagePath                     string
	LatestArticles                   bool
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
	modules := s.Modules(ctx)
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
			result.HomepagePath, result.LatestArticles, err = s.publicHomepage(ctx, tx, modules, site, host, settings, entry)
			if err != nil {
				return PublicSitePresentation{}, err
			}
			break
		}
	}
	return result, tx.Commit()
}

// Native routing checks explicit routes and password gates before Reading settings.
func (s *Store) publicHomepage(ctx context.Context, tx *sql.Tx, modules builtinmodules.Set, site, host uuid.UUID, settings ReadingSettings, entry HomepageLocale) (string, bool, error) {
	root := "/"
	if entry.Locale != settings.DefaultLocale {
		root += entry.Locale
	}
	gate, err := s.readPublicGate(ctx, tx, modules, site, host, root, nil, true)
	if err == nil {
		if settings.layout().Includes(gate.Item.Locale) {
			return gate.Item.Path, false, nil
		}
		return "", false, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return "", false, err
	}
	var protected int
	err = tx.QueryRowContext(ctx, s.bind("SELECT 1"+currentArticlePassword+
		" WHERE p.site_id=? AND p.host_id=? AND p.canonical_path=? AND p.type_id<>? AND p.visibility='private'"), s.id(site), s.id(host), root, s.id(SectionTypeID(site))).Scan(&protected)
	if !errors.Is(err, sql.ErrNoRows) {
		return "", false, err
	}
	paths, err := s.homepagePaths(ctx, tx, site, host, []HomepageLocale{entry}, false)
	return paths[entry.Locale], paths[entry.Locale] == "", err
}
