package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

// SiteProfile is optional public branding for one host and locale.
type SiteProfile struct {
	SiteTitle string `json:"site_title,omitempty"`
	Tagline   string `json:"tagline,omitempty"`
}

func validSiteProfileText(value string, limit int) bool {
	return value == "" || (portableText(value) && utf8.RuneCountInString(value) <= limit &&
		strings.TrimSpace(value) != "" && strings.IndexFunc(value, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || r == '\ufffe' || r == '\uffff'
	}) < 0)
}

func (profile SiteProfile) validate() error {
	if !validSiteProfileText(profile.SiteTitle, 120) {
		return fmt.Errorf("%w: site title must be plain text of up to 120 characters", ErrInvalid)
	}
	if !validSiteProfileText(profile.Tagline, 280) {
		return fmt.Errorf("%w: tagline must be plain text of up to 280 characters", ErrInvalid)
	}
	return nil
}

func (settings *ReadingSettings) attachSiteProfile(locale string, profile SiteProfile) error {
	if profile == (SiteProfile{}) || profile.validate() != nil {
		return errors.New("stored site profile is invalid")
	}
	for index := range settings.Locales {
		entry := &settings.Locales[index]
		if entry.Locale == locale && entry.SiteProfile == (SiteProfile{}) {
			entry.SiteProfile = profile
			return nil
		}
	}
	return errors.New("stored site profile locale is invalid")
}

func (s *Store) readSiteProfiles(ctx context.Context, tx *sql.Tx, site, host uuid.UUID, settings *ReadingSettings) error {
	if settings.Version == 0 {
		return nil
	}
	const query = "SELECT locale,site_title,tagline FROM reading_site_profiles WHERE site_id=? AND host_id=?"
	defer diagnostics.SQL(ctx, "reading_site_profiles", query, time.Now())
	rows, err := tx.QueryContext(ctx, s.bind(query), s.id(site), s.id(host))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var locale string
		var profile SiteProfile
		if err := rows.Scan(&locale, &profile.SiteTitle, &profile.Tagline); err != nil {
			return err
		}
		if err := settings.attachSiteProfile(locale, profile); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (settings ReadingSettings) siteProfiles() map[string]SiteProfile {
	result := make(map[string]SiteProfile)
	for _, entry := range settings.Locales {
		if entry.SiteProfile != (SiteProfile{}) {
			result[entry.Locale] = entry.SiteProfile
		}
	}
	return result
}

func (s *Store) writeSiteProfiles(ctx context.Context, tx *sql.Tx, site, host uuid.UUID, current, input ReadingSettings) error {
	desired := input.siteProfiles()
	if maps.Equal(current.siteProfiles(), desired) {
		return nil
	}
	if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM reading_site_profiles WHERE site_id=? AND host_id=?"), s.id(site), s.id(host)); err != nil {
		return err
	}
	if len(desired) == 0 {
		return nil
	}
	args := make([]any, 0, 5*len(desired))
	for _, entry := range input.Locales {
		if profile, ok := desired[entry.Locale]; ok {
			args = append(args, s.id(site), s.id(host), entry.Locale, profile.SiteTitle, profile.Tagline)
		}
	}
	query := "INSERT INTO reading_site_profiles (site_id,host_id,locale,site_title,tagline) VALUES " +
		strings.Repeat("(?,?,?,?,?),", len(desired)-1) + "(?,?,?,?,?)"
	_, err := tx.ExecContext(ctx, s.bind(query), args...)
	return err
}

// PublicSiteProfile reads the optional branding for exactly this site, host and locale.
func (s *Store) PublicSiteProfile(ctx context.Context, site, host uuid.UUID, locale string) (SiteProfile, error) {
	_, profile, err := s.ArchivePresentation(ctx, site, host, locale)
	return profile, err
}

func (s *Store) verifySiteProfiles(ctx context.Context) error {
	const query = `SELECT p.locale,p.site_title,p.tagline,r.version,r.default_locale,r.locales,r.posts_per_page,r.feed_items,r.feed_content
		FROM reading_site_profiles p LEFT JOIN reading_settings r ON r.site_id=p.site_id AND r.host_id=p.host_id`
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var locale string
		var profile SiteProfile
		var settings ReadingSettings
		var version, posts, feedItems sql.NullInt64
		var defaultLocale, feedContent sql.NullString
		var raw []byte
		if err := rows.Scan(&locale, &profile.SiteTitle, &profile.Tagline, &version, &defaultLocale,
			&raw, &posts, &feedItems, &feedContent); err != nil {
			return err
		}
		if !version.Valid {
			return errors.New("stored site profile has no reading settings")
		}
		settings.Version, settings.DefaultLocale = version.Int64, defaultLocale.String
		settings.PostsPerPage, settings.FeedItems, settings.FeedContent = int(posts.Int64), int(feedItems.Int64), feedContent.String
		settings, err = decodeReadingSettings(settings, raw)
		if err != nil {
			return err
		}
		if err := settings.attachSiteProfile(locale, profile); err != nil {
			return err
		}
	}
	return rows.Err()
}
