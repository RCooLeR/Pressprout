package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

// HomepageLocale optionally pins an article identity as the locale homepage,
// and optionally assigns a short public AddressCode (e.g. "zh" for "zh-Hant-TW").
// Without a ContentID target the locale serves its latest articles archive.
type HomepageLocale struct {
	SiteProfile
	Locale             string     `json:"locale"`
	AddressCode        string     `json:"address_code,omitempty"`
	FormerAddressCodes []string   `json:"former_address_codes,omitempty"`
	ContentID          *uuid.UUID `json:"content_id,omitempty"`
	PostsPageID        *uuid.UUID `json:"posts_page_id,omitempty"`
}

type ReadingSettings struct {
	Version       int64            `json:"version"`
	DefaultLocale string           `json:"default_locale"`
	Locales       []HomepageLocale `json:"locales"`
	PostsPerPage  int              `json:"posts_per_page"`
	FeedItems     int              `json:"feed_items"`
	FeedContent   string           `json:"feed_content"`
}

const (
	maxHomepageLocales    = 32
	maxSiteLocalesCeiling = 100
	defaultPostsPerPage   = 20
	maxPostsPerPage       = content.MaxArchivePageSize
)

func defaultReadingSettings() ReadingSettings {
	return ReadingSettings{DefaultLocale: "en", Locales: []HomepageLocale{{Locale: "en"}}, PostsPerPage: defaultPostsPerPage,
		FeedItems: defaultFeedItems, FeedContent: FeedContentLinks}
}

func (s *Store) ReadingSettings(ctx context.Context, site, host uuid.UUID) (ReadingSettings, error) {
	if site == uuid.Nil || host == uuid.Nil {
		return ReadingSettings{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ReadingSettings{}, err
	}
	defer tx.Rollback()
	settings, err := s.readReadingSettings(ctx, tx, site, host, false)
	if err != nil {
		return ReadingSettings{}, err
	}
	if err := s.readPostsPageAssignments(ctx, tx, site, host, &settings); err != nil {
		return ReadingSettings{}, err
	}
	if err := s.readSiteProfiles(ctx, tx, site, host, &settings); err != nil {
		return ReadingSettings{}, err
	}
	return settings, tx.Commit()
}

// SetReadingSettings replaces the complete locale configuration at one
// version. A previously selected page can be retained after it is withdrawn.
func (s *Store) SetReadingSettings(ctx context.Context, site, host uuid.UUID, expected int64, input ReadingSettings) (ReadingSettings, error) {
	if site == uuid.Nil || host == uuid.Nil || expected < 0 || expected == math.MaxInt64 {
		return ReadingSettings{}, ErrInvalid
	}
	// Existing storage callers that predate the page-size setting omit it.
	if input.PostsPerPage == 0 {
		input.PostsPerPage = defaultPostsPerPage
	}
	if input.FeedItems == 0 {
		input.FeedItems = defaultFeedItems
	}
	if input.FeedContent == "" {
		input.FeedContent = FeedContentLinks
	}
	// Validate before starting a transaction, allowing a caller to revert AddressCode
	// to a code that is still listed in its own FormerAddressCodes (mergeFormerAddressCodes
	// drops the reactivated code from FormerAddressCodes inside the transaction).
	if err := stripReactivatedFormerCodes(input).validateWithMaxLocales(s.Limits().MaxSiteLocales); err != nil {
		return ReadingSettings{}, err
	}
	var result ReadingSettings
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		current, err := s.readCompleteReadingSettings(ctx, tx, site, host, true)
		if err != nil {
			return err
		}
		result, err = s.setReadingSettingsTx(ctx, tx, site, host, expected, current, input)
		return err
	})
	if err != nil {
		return ReadingSettings{}, err
	}
	return result, nil
}

func (s *Store) readCompleteReadingSettings(ctx context.Context, tx *sql.Tx, site, host uuid.UUID, lock bool) (ReadingSettings, error) {
	current, err := s.readReadingSettings(ctx, tx, site, host, lock)
	if err != nil {
		return ReadingSettings{}, err
	}
	if err = s.readPostsPageAssignments(ctx, tx, site, host, &current); err != nil {
		return ReadingSettings{}, err
	}
	if err = s.readSiteProfiles(ctx, tx, site, host, &current); err != nil {
		return ReadingSettings{}, err
	}
	return current, nil
}
func (s *Store) setReadingSettingsTx(ctx context.Context, tx *sql.Tx, site, host uuid.UUID, expected int64, current, input ReadingSettings) (ReadingSettings, error) {
	if current.Version != expected {
		return ReadingSettings{}, ErrConflict
	}
	input = mergeFormerAddressCodes(current, input)
	// Validate before starting a transaction, allowing a caller to revert AddressCode
	// to a code that is still listed in its own FormerAddressCodes (mergeFormerAddressCodes
	// drops the reactivated code from FormerAddressCodes inside the transaction).
	if err := stripReactivatedFormerCodes(input).validateWithMaxLocales(s.Limits().MaxSiteLocales); err != nil {
		return ReadingSettings{}, err
	}
	if _, err := s.ensureMainGardenTx(ctx, tx, site, host); err != nil {
		return ReadingSettings{}, err
	}
	if err := s.checkLanguageCollidesWithGardensTx(ctx, tx, site, input); err != nil {
		return ReadingSettings{}, err
	}
	homepages := make([]HomepageLocale, len(input.Locales))
	for i, entry := range input.Locales {
		homepages[i] = HomepageLocale{
			Locale:             entry.Locale,
			AddressCode:        entry.AddressCode,
			FormerAddressCodes: entry.FormerAddressCodes,
			ContentID:          entry.ContentID,
		}
	}
	raw, err := json.Marshal(homepages)
	if err != nil {
		return ReadingSettings{}, err
	}
	if current.Version != 0 && current.sameSelection(input) {
		return current, nil
	}
	if err := s.validateHomepageSelections(ctx, tx, site, host, current, input); err != nil {
		return ReadingSettings{}, err
	}
	if err := s.validatePostsPageSelections(ctx, tx, site, host, current, input); err != nil {
		return ReadingSettings{}, err
	}
	if expected == 0 {
		if err := s.provisionPoint("site-reading:before-first-insert"); err != nil {
			return ReadingSettings{}, err
		}
		query := `INSERT INTO reading_settings (site_id,host_id,version,default_locale,locales,posts_per_page,feed_items,feed_content) VALUES (?,?,1,?,?,?,?,?)`
		if s.engine == PostgreSQL {
			query += " ON CONFLICT(site_id,host_id) DO NOTHING"
		}
		var inserted sql.Result
		inserted, err = tx.ExecContext(ctx, s.bind(query), s.id(site), s.id(host), input.DefaultLocale, string(raw), input.PostsPerPage, input.FeedItems, input.FeedContent)
		if uniqueViolation(err) {
			return ReadingSettings{}, ErrConflict
		}
		if err == nil {
			var count int64
			count, err = inserted.RowsAffected()
			if err == nil && count == 0 {
				return ReadingSettings{}, ErrConflict
			}
		}
	} else {
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE reading_settings SET version=version+1,default_locale=?,locales=?,posts_per_page=?,
			feed_items=?,feed_content=? WHERE site_id=? AND host_id=?`),
			input.DefaultLocale, string(raw), input.PostsPerPage, input.FeedItems, input.FeedContent, s.id(site), s.id(host))
	}
	if err != nil {
		return ReadingSettings{}, err
	}
	if err := s.writePostsPageAssignments(ctx, tx, site, host, current, input); err != nil {
		return ReadingSettings{}, err
	}
	if err := s.writeSiteProfiles(ctx, tx, site, host, current, input); err != nil {
		return ReadingSettings{}, err
	}
	// Pages link to language homes, archives and alternates by the language layout.
	if !slices.Equal(current.layout().Locales, input.layout().Locales) || current.DefaultLocale != input.DefaultLocale || !sameAddressCodes(current, input) {
		if err := s.advanceSettingsGeneration(ctx, tx, site); err != nil {
			return ReadingSettings{}, err
		}
	}
	input.Version = expected + 1
	return input, nil
}

func (s *Store) readReadingSettings(ctx context.Context, q rowQueryer, site, host uuid.UUID, lock bool) (ReadingSettings, error) {
	query := "SELECT version,default_locale,locales,posts_per_page,feed_items,feed_content FROM reading_settings WHERE site_id=? AND host_id=?"
	if lock {
		query += " FOR UPDATE"
	}
	defer diagnostics.SQL(ctx, "reading_settings", query, time.Now())
	var settings ReadingSettings
	var raw []byte
	err := q.QueryRowContext(ctx, s.bind(query), s.id(site), s.id(host)).Scan(
		&settings.Version, &settings.DefaultLocale, &raw, &settings.PostsPerPage, &settings.FeedItems, &settings.FeedContent)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultReadingSettings(), nil
	}
	if err != nil {
		return ReadingSettings{}, err
	}
	return decodeReadingSettings(settings, raw)
}

func decodeReadingSettings(result ReadingSettings, raw []byte) (ReadingSettings, error) {
	if result.Version <= 0 || json.Unmarshal(raw, &result.Locales) != nil || result.validateWithMaxLocales(maxSiteLocalesCeiling) != nil {
		return ReadingSettings{}, errors.New("stored reading settings are invalid")
	}
	for _, entry := range result.Locales {
		if entry.PostsPageID != nil {
			return ReadingSettings{}, errors.New("stored posts page must use the normalized assignment")
		}
		if entry.SiteProfile != (SiteProfile{}) {
			return ReadingSettings{}, errors.New("stored site profile must use the normalized record")
		}
	}
	return result, nil
}

func (settings ReadingSettings) validate() error {
	return settings.validateWithMaxLocales(maxSiteLocalesCeiling)
}

func (settings ReadingSettings) validateWithMaxLocales(maxLocales int) error {
	if maxLocales < 1 {
		maxLocales = maxHomepageLocales
	}
	if maxLocales > maxSiteLocalesCeiling {
		maxLocales = maxSiteLocalesCeiling
	}
	if !validFeedSettings(settings.FeedItems, settings.FeedContent) {
		return fmt.Errorf("%w: feed items must be 1 to %d and content must be links, excerpt, or full", ErrInvalid, maxFeedItems)
	}
	if settings.PostsPerPage < 1 || settings.PostsPerPage > maxPostsPerPage {
		return fmt.Errorf("%w: posts per page must be between 1 and %d", ErrInvalid, maxPostsPerPage)
	}
	if len(settings.Locales) < 1 || len(settings.Locales) > maxLocales {
		return fmt.Errorf("%w: reading settings require 1 to %d locales", ErrInvalid, maxLocales)
	}
	seen := make(map[string]bool, len(settings.Locales))
	for _, entry := range settings.Locales {
		canonical, err := CanonicalLocale(entry.Locale)
		if err != nil || canonical != entry.Locale || seen[canonical] {
			return fmt.Errorf("%w: reading settings require distinct canonical locales", ErrInvalid)
		}
		if entry.ContentID != nil && *entry.ContentID == uuid.Nil {
			return fmt.Errorf("%w: homepage article ID must be nonzero", ErrInvalid)
		}
		if entry.PostsPageID != nil && (*entry.PostsPageID == uuid.Nil || *entry.PostsPageID == entry.target()) {
			return fmt.Errorf("%w: the posts page must be a distinct, nonzero article ID", ErrInvalid)
		}
		if err := entry.SiteProfile.validate(); err != nil {
			return err
		}
		seen[canonical] = true
	}
	if !seen[settings.DefaultLocale] {
		return fmt.Errorf("%w: the default locale must occur in the reading locales", ErrInvalid)
	}
	// Validate optional language address codes and former codes: unique per host,
	// absent on the default locale, and never colliding with a locale tag or reserved segment.
	tagFold := make(map[string]string, len(settings.Locales))
	for _, entry := range settings.Locales {
		tagFold[strings.ToLower(entry.Locale)] = entry.Locale
	}
	usedCodes := make(map[string]string, len(settings.Locales))
	for _, entry := range settings.Locales {
		if entry.Locale == settings.DefaultLocale {
			if entry.AddressCode != "" || len(entry.FormerAddressCodes) > 0 {
				return fmt.Errorf("%w: the default language cannot have an address code", ErrInvalid)
			}
			continue
		}
		if entry.AddressCode != "" {
			if !address.ValidAddressCode(entry.AddressCode) || IsReservedFirstSegment(entry.AddressCode) {
				return fmt.Errorf("%w: invalid language address code %q", ErrInvalid, entry.AddressCode)
			}
			if other, clash := tagFold[strings.ToLower(entry.AddressCode)]; clash && other != entry.Locale {
				return fmt.Errorf("%w: address code %q collides with language %q", ErrInvalid, entry.AddressCode, other)
			}
			if prev, dup := usedCodes[entry.AddressCode]; dup {
				return fmt.Errorf("%w: address code %q is already used by %q", ErrInvalid, entry.AddressCode, prev)
			}
			usedCodes[entry.AddressCode] = entry.Locale
		}
		if len(entry.FormerAddressCodes) > maxFormerAddressCodes {
			return fmt.Errorf("%w: at most %d former address codes per language", ErrInvalid, maxFormerAddressCodes)
		}
	}
	for _, entry := range settings.Locales {
		if entry.Locale == settings.DefaultLocale {
			continue
		}
		seenFormer := make(map[string]bool, len(entry.FormerAddressCodes))
		for _, fc := range entry.FormerAddressCodes {
			if !address.ValidAddressCode(fc) || IsReservedFirstSegment(fc) || seenFormer[fc] {
				return fmt.Errorf("%w: invalid or duplicate former address code %q", ErrInvalid, fc)
			}
			if fc == entry.AddressCode {
				return fmt.Errorf("%w: former address code %q matches active code", ErrInvalid, fc)
			}
			if other, clash := tagFold[strings.ToLower(fc)]; clash && other != entry.Locale {
				return fmt.Errorf("%w: former address code %q collides with language %q", ErrInvalid, fc, other)
			}
			if prev, dup := usedCodes[fc]; dup {
				return fmt.Errorf("%w: former address code %q collides with code of %q", ErrInvalid, fc, prev)
			}
			seenFormer[fc] = true
			usedCodes[fc] = entry.Locale
		}
	}
	return nil
}

const maxFormerAddressCodes = 16

func stripReactivatedFormerCodes(input ReadingSettings) ReadingSettings {
	out := input
	out.Locales = make([]HomepageLocale, len(input.Locales))
	for i, entry := range input.Locales {
		if entry.AddressCode != "" && len(entry.FormerAddressCodes) > 0 && slices.Contains(entry.FormerAddressCodes, entry.AddressCode) {
			filtered := make([]string, 0, len(entry.FormerAddressCodes))
			for _, fc := range entry.FormerAddressCodes {
				if fc != entry.AddressCode {
					filtered = append(filtered, fc)
				}
			}
			entry.FormerAddressCodes = filtered
		}
		out.Locales[i] = entry
	}
	return out
}

func mergeFormerAddressCodes(current, input ReadingSettings) ReadingSettings {
	priorByLocale := make(map[string]HomepageLocale, len(current.Locales))
	for _, entry := range current.Locales {
		priorByLocale[entry.Locale] = entry
	}
	out := input
	out.Locales = make([]HomepageLocale, len(input.Locales))
	for i, entry := range input.Locales {
		if entry.Locale == input.DefaultLocale {
			entry.AddressCode = ""
			entry.FormerAddressCodes = nil
			out.Locales[i] = entry
			continue
		}
		prior, hadPrior := priorByLocale[entry.Locale]
		// If caller did not pass FormerAddressCodes explicitly, keep prior former codes.
		var formers []string
		if entry.FormerAddressCodes != nil {
			formers = append(formers, entry.FormerAddressCodes...)
		} else if hadPrior && len(prior.FormerAddressCodes) > 0 {
			formers = append(formers, prior.FormerAddressCodes...)
		}
		// Record the replaced AddressCode as a former code so old links 308-redirect.
		if hadPrior && prior.AddressCode != "" && prior.AddressCode != entry.AddressCode && !slices.Contains(formers, prior.AddressCode) {
			formers = append(formers, prior.AddressCode)
		}
		// Drop the newly active AddressCode from former codes (e.g. when reverting).
		if entry.AddressCode != "" && len(formers) > 0 {
			filtered := formers[:0]
			for _, fc := range formers {
				if fc != entry.AddressCode {
					filtered = append(filtered, fc)
				}
			}
			formers = filtered
		}
		if len(formers) > maxFormerAddressCodes {
			formers = formers[len(formers)-maxFormerAddressCodes:]
		}
		if len(formers) == 0 {
			formers = nil
		}
		entry.FormerAddressCodes = formers
		out.Locales[i] = entry
	}
	return out
}

func sameAddressCodes(a, b ReadingSettings) bool {
	if len(a.Locales) != len(b.Locales) {
		return false
	}
	for i := range a.Locales {
		if a.Locales[i].AddressCode != b.Locales[i].AddressCode ||
			!slices.Equal(a.Locales[i].FormerAddressCodes, b.Locales[i].FormerAddressCodes) {
			return false
		}
	}
	return true
}

func (settings ReadingSettings) sameSelection(other ReadingSettings) bool {
	if settings.FeedItems != other.FeedItems || settings.FeedContent != other.FeedContent {
		return false
	}
	if settings.DefaultLocale != other.DefaultLocale || settings.PostsPerPage != other.PostsPerPage || len(settings.Locales) != len(other.Locales) {
		return false
	}
	for index, entry := range settings.Locales {
		candidate := other.Locales[index]
		if entry.Locale != candidate.Locale || entry.AddressCode != candidate.AddressCode ||
			!slices.Equal(entry.FormerAddressCodes, candidate.FormerAddressCodes) ||
			entry.target() != candidate.target() || entry.postsTarget() != candidate.postsTarget() ||
			entry.SiteProfile != candidate.SiteProfile {
			return false
		}
	}
	return true
}

func (entry HomepageLocale) target() uuid.UUID {
	if entry.ContentID == nil {
		return uuid.Nil
	}
	return *entry.ContentID
}

func (s *Store) validateHomepageSelections(ctx context.Context, tx *sql.Tx, site, host uuid.UUID, current, input ReadingSettings) error {
	prior := make(map[string]uuid.UUID, len(current.Locales))
	for _, entry := range current.Locales {
		prior[entry.Locale] = entry.target()
	}
	var selected []HomepageLocale
	for _, entry := range input.Locales {
		if id := entry.target(); id != uuid.Nil && id != prior[entry.Locale] {
			selected = append(selected, entry)
		}
	}
	paths, err := s.homepagePaths(ctx, tx, site, host, selected, false)
	if err != nil {
		return err
	}
	for _, entry := range selected {
		if paths[entry.Locale] == "" {
			return fmt.Errorf("%w: each new homepage must be a current public article on this host and locale", ErrInvalid)
		}
	}
	return nil
}

// PublicHomepages returns only currently public canonical routes. The settings
// and route reads share one snapshot and never load article bodies.
func (s *Store) PublicHomepages(ctx context.Context, site, host uuid.UUID) (string, map[string]string, error) {
	if site == uuid.Nil || host == uuid.Nil {
		return "", nil, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return "", nil, err
	}
	defer tx.Rollback()
	settings, err := s.readReadingSettings(ctx, tx, site, host, false)
	if err != nil {
		return "", nil, err
	}
	paths, err := s.homepagePaths(ctx, tx, site, host, settings.Locales, false)
	if err != nil {
		return "", nil, err
	}
	if err := tx.Commit(); err != nil {
		return "", nil, err
	}
	return settings.DefaultLocale, paths, nil
}

func (s *Store) homepagePaths(ctx context.Context, tx *sql.Tx, site, host uuid.UUID, entries []HomepageLocale, pagesOnly bool) (map[string]string, error) {
	paths := make(map[string]string, len(entries))
	targets := make(map[string]uuid.UUID, len(entries))
	args := []any{s.id(site), s.id(host), s.id(SectionTypeID(site))}
	for _, entry := range entries {
		paths[entry.Locale] = ""
		if id := entry.target(); id != uuid.Nil {
			targets[entry.Locale] = id
			args = append(args, s.id(id))
		}
	}
	if len(targets) == 0 {
		return paths, nil
	}
	const currentHomepages = `SELECT p.content_id,p.locale,p.canonical_path FROM published_items p
		JOIN content_items i ON i.site_id=p.site_id AND i.content_id=p.content_id
			AND i.publication_generation=p.publication_generation AND i.trashed=FALSE
		JOIN content_types t ON t.site_id=p.site_id AND t.type_id=p.type_id AND t.provisioning_state='active'
		JOIN article_revisions a ON a.content_id=p.content_id AND a.type_id=p.type_id AND a.revision=p.revision
		JOIN routes r ON r.site_id=p.site_id AND r.host_id=p.host_id AND r.normalized_path=p.canonical_path
			AND r.content_id=p.content_id AND r.kind='canonical'
		WHERE p.site_id=? AND p.host_id=? AND p.type_id<>? AND p.visibility='public' AND p.content_id IN (`
	query := currentHomepages + strings.Repeat("?,", len(targets)-1) + "?)"
	if pagesOnly {
		query += " AND " + exactCorePageSQL
	}
	defer diagnostics.SQL(ctx, "homepage_public_targets", query, time.Now())
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var locale, path string
		if err := rows.Scan(&id, &locale, &path); err != nil {
			return nil, err
		}
		if canonical, err := normalizePath(path); id == targets[locale] && canonical == path && err == nil {
			paths[locale] = path
		}
	}
	return paths, rows.Err()
}

// VerifyReadingSettings validates restored configuration. A selection may be
// intentionally retained while its publication is unavailable.
func (s *Store) VerifyReadingSettings(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT r.site_id,r.host_id,r.version,r.default_locale,r.locales,r.posts_per_page,r.feed_items,r.feed_content,
		pp.locale,pp.content_id,i.site_id,i.locale,t.namespace,t.api_key
		FROM reading_settings r LEFT JOIN reading_posts_pages pp ON pp.site_id=r.site_id AND pp.host_id=r.host_id
		LEFT JOIN content_items i ON i.content_id=pp.content_id
		LEFT JOIN content_types t ON t.site_id=i.site_id AND t.type_id=i.type_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var site, host uuid.UUID
		var settings ReadingSettings
		var raw []byte
		var assignmentLocale, itemLocale, namespace, key sql.NullString
		var assignment, itemSite uuid.NullUUID
		if err := rows.Scan(&site, &host, &settings.Version, &settings.DefaultLocale, &raw, &settings.PostsPerPage, &settings.FeedItems, &settings.FeedContent, &assignmentLocale, &assignment,
			&itemSite, &itemLocale, &namespace, &key); err != nil {
			return err
		}
		if site == uuid.Nil || host == uuid.Nil {
			return errors.New("stored reading settings scope is invalid")
		}
		settings, err = decodeReadingSettings(settings, raw)
		if err != nil {
			return err
		}
		if assignmentLocale.Valid {
			if err := settings.attachPostsPage(assignmentLocale.String, assignment.UUID); err != nil {
				return err
			}
			if itemSite.Valid && (itemSite.UUID != site || itemLocale.String != assignmentLocale.String || namespace.String != "core" || key.String != "page") {
				return errors.New("stored posts page identity does not match its site, locale, and core Page type")
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return s.verifySiteProfiles(ctx)
}
