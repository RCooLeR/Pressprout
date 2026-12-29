package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// A content type's public archive lists its published articles per locale. By default it lives at
// /_pressprout/{locale}/archive/{namespace}/{key}; an operator can turn it off or give it a slug
// in the type settings, which serves it at /{slug} in the host's default language and at
// /{locale}/{slug} in the others (LanguageLayout). content_type_archives holds the types that differ from
// the default, and content_type_archive_redirects the slugs a type used before, which redirect
// (308) to its current archive.

// maxArchiveSlugBytes bounds a type's archive slug, a path below the locale.
const maxArchiveSlugBytes = 200

// TypeArchive is the public archive of one active type.
type TypeArchive struct {
	TypeID    uuid.UUID
	Namespace string
	Key       string
	Enabled   bool
	// Slug is the current archive path below the locale; empty is the default address.
	Slug string
	// Redirect is true when the slug looked up is one the type used before.
	Redirect bool
}

func validateArchiveSlug(slug string) error {
	if slug == "" {
		return nil
	}
	path, err := normalizePath("/" + slug)
	if err != nil || path != "/"+slug || len(slug) > maxArchiveSlugBytes || strings.HasPrefix(slug, "_") {
		return fmt.Errorf("%w: the archive slug is a path such as books or library/books, without slashes at either end, up to %d bytes", ErrInvalid, maxArchiveSlugBytes)
	}
	return nil
}

var pathTemplateToken = regexp.MustCompile(`\{[^{}]*\}`)

// PathTemplateTokens are the placeholders a path template accepts.
var PathTemplateTokens = []string{"{locale}", "{base}", "{type}", "{slug}", "{year}", "{month}", "{day}"}

// DefaultPathTemplate is the suggestion for a type without its own template.
const DefaultPathTemplate = "/{locale}/{slug}"

// PathTemplateValues fill a path template for one article.
type PathTemplateValues struct {
	Locale string
	// Default is the host's default language: its paths drop the /{locale} segment.
	Default string
	// Base is the type's archive slug, or its key when the archive has none.
	Base, TypeKey, Slug string
	// Time supplies {year}, {month} and {day}: the publication or source date, in the
	// site's time zone (its location is used as given).
	Time time.Time
}

// ValidatePathTemplate accepts "" or a path that starts with /{locale}/, contains {slug} once
// and uses only the PathTemplateTokens. {locale} is the language prefix: empty in the host's
// default language, the language's tag in the others.
func ValidatePathTemplate(template string) error {
	if template == "" {
		return nil
	}
	invalid := fmt.Errorf("%w: the path template starts with /{locale}/, contains {slug} once and uses only %s", ErrInvalid,
		strings.Join(PathTemplateTokens, " "))
	if len(template) > 200 || !strings.HasPrefix(template, "/{locale}/") || strings.Count(template, "{slug}") != 1 ||
		strings.HasSuffix(template, "/") {
		return invalid
	}
	for _, token := range pathTemplateToken.FindAllString(template, -1) {
		if !slices.Contains(PathTemplateTokens, token) {
			return invalid
		}
	}
	if strings.ContainsAny(pathTemplateToken.ReplaceAllString(template, ""), "{}") {
		return invalid
	}
	for _, locale := range []string{"en", "uk"} {
		layout := LanguageLayout{Default: "en", Locales: []string{"en", "uk"}}
		sample, err := ExpandPathTemplate(template, PathTemplateValues{Locale: locale, Default: layout.Default, Base: "library/books", TypeKey: "book",
			Slug: "sample", Time: time.Date(2026, time.November, 28, 0, 0, 0, 0, time.UTC)})
		if err != nil || !layout.Fits(sample, locale) {
			return invalid
		}
	}
	return nil
}

// ExpandPathTemplate fills a path template and returns the normalized path. An empty template
// is DefaultPathTemplate; an empty slug or base fails, so a caller never publishes "/uk/". In
// the default language the /{locale} segment is left out.
func ExpandPathTemplate(template string, v PathTemplateValues) (string, error) {
	if template == "" {
		template = DefaultPathTemplate
	}
	if v.Locale == "" || v.Slug == "" || strings.Contains(v.Slug, "/") {
		return "", fmt.Errorf("%w: a suggested path needs a locale and a one-segment slug", ErrInvalid)
	}
	base := v.Base
	if base == "" {
		base = v.TypeKey
	}
	if strings.Contains(template, "{base}") && base == "" {
		return "", fmt.Errorf("%w: the path template needs the type's archive slug or key", ErrInvalid)
	}
	if strings.Contains(template, "{type}") && v.TypeKey == "" {
		return "", fmt.Errorf("%w: the path template needs the type's key", ErrInvalid)
	}
	at := v.Time
	if at.IsZero() {
		at = time.Now().UTC()
	}
	if v.Locale == v.Default {
		template = strings.Replace(template, "/{locale}", "", 1)
	}
	path := strings.NewReplacer(
		"{locale}", v.Locale, "{base}", base, "{type}", v.TypeKey, "{slug}", v.Slug,
		"{year}", strconv.Itoa(at.Year()), "{month}", fmt.Sprintf("%02d", int(at.Month())), "{day}", fmt.Sprintf("%02d", at.Day()),
	).Replace(template)
	return normalizePath(path)
}

const typeArchiveColumns = `SELECT t.type_id,t.namespace,t.api_key,COALESCE(a.enabled,TRUE),COALESCE(a.slug,'') FROM content_types t
	LEFT JOIN content_type_archives a ON a.site_id=t.site_id AND a.garden_id=? AND a.type_id=t.type_id`

func scanTypeArchive(row *sql.Row) (TypeArchive, error) {
	var archive TypeArchive
	err := row.Scan(&archive.TypeID, &archive.Namespace, &archive.Key, &archive.Enabled, &archive.Slug)
	if errors.Is(err, sql.ErrNoRows) {
		return TypeArchive{}, ErrNotFound
	}
	return archive, err
}

// TypeArchive reads the archive of an active type (main garden slot).
func (s *Store) TypeArchive(ctx context.Context, site, typeID uuid.UUID) (TypeArchive, error) {
	return s.TypeArchiveForGarden(ctx, site, uuid.Nil, typeID)
}

// TypeArchiveForGarden reads the archive of an active type for one garden (falling back to the main slot when none is set).
func (s *Store) TypeArchiveForGarden(ctx context.Context, site, gardenID, typeID uuid.UUID) (TypeArchive, error) {
	if site == uuid.Nil || typeID == uuid.Nil {
		return TypeArchive{}, ErrInvalid
	}
	slot, err := s.archiveGardenSlot(ctx, s.db, site, gardenID)
	if err != nil {
		return TypeArchive{}, err
	}
	return scanTypeArchive(s.db.QueryRowContext(ctx, s.bind(typeArchiveColumns+
		` WHERE t.site_id=? AND t.type_id=? AND t.provisioning_state='active'`), s.id(slot), s.id(site), s.id(typeID)))
}

// TypeArchiveByKey reads the archive of the active type with this namespace and key (main garden slot).
func (s *Store) TypeArchiveByKey(ctx context.Context, site uuid.UUID, namespace, key string) (TypeArchive, error) {
	return s.TypeArchiveByKeyForGarden(ctx, site, uuid.Nil, namespace, key)
}

// TypeArchiveByKeyForGarden reads the archive of the active type with this namespace and key for one garden.
func (s *Store) TypeArchiveByKeyForGarden(ctx context.Context, site, gardenID uuid.UUID, namespace, key string) (TypeArchive, error) {
	if site == uuid.Nil || namespace == "" || key == "" || len(namespace) > 64 || len(key) > 64 {
		return TypeArchive{}, ErrInvalid
	}
	slot, err := s.archiveGardenSlot(ctx, s.db, site, gardenID)
	if err != nil {
		return TypeArchive{}, err
	}
	archive, err := scanTypeArchive(s.db.QueryRowContext(ctx, s.bind(typeArchiveColumns+
		` WHERE t.site_id=? AND t.namespace=? AND t.api_key=? AND t.provisioning_state='active'`), s.id(slot), s.id(site), namespace, key))
	// Some registry collations ignore trailing spaces. Route identities are exact.
	if err == nil && (archive.Namespace != namespace || archive.Key != key) {
		return TypeArchive{}, ErrNotFound
	}
	return archive, err
}

// TypeArchiveBySlug finds the active type whose archive uses slug now, or used it before
// (Redirect) in the main garden slot. ErrNotFound means no type claims the slug.
func (s *Store) TypeArchiveBySlug(ctx context.Context, site uuid.UUID, slug string) (TypeArchive, error) {
	return s.TypeArchiveBySlugForGarden(ctx, site, uuid.Nil, slug)
}

// TypeArchiveBySlugForGarden finds the active type whose archive uses slug now, or used it before
// (Redirect) inside gardenID.
func (s *Store) TypeArchiveBySlugForGarden(ctx context.Context, site, gardenID uuid.UUID, slug string) (TypeArchive, error) {
	if site == uuid.Nil || validateArchiveSlug(slug) != nil || slug == "" {
		return TypeArchive{}, ErrNotFound
	}
	slot, err := s.archiveGardenSlot(ctx, s.db, site, gardenID)
	if err != nil {
		return TypeArchive{}, err
	}
	archive, err := scanTypeArchive(s.db.QueryRowContext(ctx, s.bind(typeArchiveColumns+
		` WHERE t.site_id=? AND a.slug=? AND t.provisioning_state='active'`), s.id(slot), s.id(site), slug))
	if err == nil && archive.Slug == slug {
		return archive, nil
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		return TypeArchive{}, err
	}
	archive, err = scanTypeArchive(s.db.QueryRowContext(ctx, s.bind(typeArchiveColumns+
		` JOIN content_type_archive_redirects r ON r.site_id=t.site_id AND r.garden_id=? AND r.type_id=t.type_id
		WHERE t.site_id=? AND r.slug=? AND t.provisioning_state='active'`), s.id(slot), s.id(slot), s.id(site), slug))
	archive.Redirect = err == nil
	return archive, err
}

// SaveGardenTypeArchive sets a per-garden archive slug or disabled flag for one content type.
func (s *Store) SaveGardenTypeArchive(ctx context.Context, site, gardenID, typeID uuid.UUID, enabled bool, slug string) (TypeArchive, error) {
	if site == uuid.Nil || typeID == uuid.Nil || validateArchiveSlug(slug) != nil || (!enabled && slug != "") {
		return TypeArchive{}, ErrInvalid
	}
	var out TypeArchive
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		slot, err := s.archiveGardenSlot(ctx, tx, site, gardenID)
		if err != nil {
			return err
		}
		var before TypeArchive
		err = tx.QueryRowContext(ctx, s.bind(typeArchiveColumns+
			` WHERE t.site_id=? AND t.type_id=? AND t.provisioning_state='active'`), s.id(slot), s.id(site), s.id(typeID)).
			Scan(&before.TypeID, &before.Namespace, &before.Key, &before.Enabled, &before.Slug)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		beforeSettings := TypeSettings{ArchiveDisabled: !before.Enabled, ArchiveSlug: before.Slug}
		afterSettings := TypeSettings{ArchiveDisabled: !enabled, ArchiveSlug: slug}
		if err := s.moveTypeArchiveInSlot(ctx, tx, site, slot, typeID, beforeSettings, afterSettings); err != nil {
			return err
		}
		out = TypeArchive{TypeID: before.TypeID, Namespace: before.Namespace, Key: before.Key, Enabled: enabled, Slug: slug}
		return nil
	})
	return out, err
}

// moveTypeArchive applies a changed archive state inside the settings save (main garden slot).
func (s *Store) moveTypeArchive(ctx context.Context, tx *sql.Tx, site, typeID uuid.UUID, before, after TypeSettings) error {
	return s.moveTypeArchiveInSlot(ctx, tx, site, uuid.Nil, typeID, before, after)
}

func (s *Store) moveTypeArchiveInSlot(ctx context.Context, tx *sql.Tx, site, slot, typeID uuid.UUID, before, after TypeSettings) error {
	if before.ArchiveDisabled == after.ArchiveDisabled && before.ArchiveSlug == after.ArchiveSlug {
		return nil
	}
	if slug := after.ArchiveSlug; slug != "" {
		hostID := slot
		if hostID == uuid.Nil {
			_ = tx.QueryRowContext(ctx, s.bind(`SELECT garden_id FROM gardens WHERE site_id=? AND main_slot=1`), s.id(site)).Scan(&hostID)
		}
		if hostID != uuid.Nil {
			if err := s.checkGardenAddressClaimTx(ctx, tx, site, hostID, "/"+slug); err != nil {
				return err
			}
		}
		if owner, err := s.articleAtArchivePathInSlot(ctx, tx, site, slot, slug); err != nil {
			return err
		} else if owner != "" {
			return fmt.Errorf("%w: the article published at %s already uses that address; move it or choose another slug", ErrInvalid, owner)
		}
	}
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM content_type_archives WHERE site_id=? AND garden_id=? AND type_id=?`),
		s.id(site), s.id(slot), s.id(typeID)); err != nil {
		return err
	}
	if after.ArchiveDisabled || after.ArchiveSlug != "" {
		var slug any
		if after.ArchiveSlug != "" {
			slug = after.ArchiveSlug
		}
		_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO content_type_archives(site_id,garden_id,type_id,enabled,slug) VALUES (?,?,?,?,?)`),
			s.id(site), s.id(slot), s.id(typeID), !after.ArchiveDisabled, slug)
		if uniqueViolation(err) {
			return fmt.Errorf("%w: another content type's archive already uses the slug %s", ErrInvalid, after.ArchiveSlug)
		}
		if err != nil {
			return err
		}
	}
	if after.ArchiveSlug != "" {
		// Claiming a slug ends the redirect any type kept for it.
		if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM content_type_archive_redirects WHERE site_id=? AND garden_id=? AND slug=?`),
			s.id(site), s.id(slot), after.ArchiveSlug); err != nil {
			return err
		}
	}
	if old := before.ArchiveSlug; old != "" && old != after.ArchiveSlug {
		if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM content_type_archive_redirects WHERE site_id=? AND garden_id=? AND slug=?`), s.id(site), s.id(slot), old); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO content_type_archive_redirects(site_id,garden_id,slug,type_id) VALUES (?,?,?,?)`),
			s.id(site), s.id(slot), old, s.id(typeID)); err != nil {
			return err
		}
	}
	if err := s.advanceSettingsGeneration(ctx, tx, site); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, s.bind(`UPDATE dependency_generations SET generation=generation+1 WHERE site_id=? AND scope='content'`), s.id(site))
	return err
}

// siteConfiguredLocales returns the set of configured non-default language tags
// across hosts of site (defaulting to none when no reading_settings exist).
func (s *Store) siteConfiguredLocales(ctx context.Context, q rowQueryer, site uuid.UUID) (map[string]bool, error) {
	type multiQueryer interface {
		QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	}
	mq, ok := q.(multiQueryer)
	if !ok {
		mq = s.db
	}
	if mq == nil {
		return nil, nil
	}
	rows, err := mq.QueryContext(ctx, s.bind(`SELECT default_locale,locales FROM reading_settings WHERE site_id=?`), s.id(site))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	locales := map[string]bool{}
	for rows.Next() {
		var def string
		var raw []byte
		if err := rows.Scan(&def, &raw); err != nil {
			return nil, err
		}
		var list []HomepageLocale
		if json.Unmarshal(raw, &list) != nil {
			continue
		}
		for _, entry := range list {
			if entry.Locale != "" && entry.Locale != def {
				locales[entry.Locale] = true
			}
		}
	}
	return locales, rows.Err()
}

// articleAtArchivePath returns the path of an article route (canonical or redirect) at
// /{slug} or /{locale}/{slug} for a configured non-default language of the site, or "":
// the archive's address in a host's default language or in another configured language.
func (s *Store) articleAtArchivePath(ctx context.Context, tx *sql.Tx, site uuid.UUID, slug string) (string, error) {
	return s.articleAtArchivePathInSlot(ctx, tx, site, uuid.Nil, slug)
}

func (s *Store) articleAtArchivePathInSlot(ctx context.Context, tx *sql.Tx, site, slot uuid.UUID, slug string) (string, error) {
	hostID := slot
	if hostID == uuid.Nil {
		_ = tx.QueryRowContext(ctx, s.bind(`SELECT garden_id FROM gardens WHERE site_id=? AND main_slot=1`), s.id(site)).Scan(&hostID)
	}
	var owner string
	var err error
	if hostID != uuid.Nil {
		err = tx.QueryRowContext(ctx, s.bind(`SELECT normalized_path FROM routes WHERE site_id=? AND host_id=? AND normalized_path=?`), s.id(site), s.id(hostID), "/"+slug).Scan(&owner)
	} else {
		err = tx.QueryRowContext(ctx, s.bind(`SELECT normalized_path FROM routes WHERE site_id=? AND normalized_path=?`), s.id(site), "/"+slug).Scan(&owner)
	}
	if err == nil {
		return owner, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	configured, err := s.siteConfiguredLocales(ctx, tx, site)
	if err != nil || len(configured) == 0 {
		return "", err
	}
	pattern := "/%/" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(slug)
	var rows *sql.Rows
	if hostID != uuid.Nil {
		rows, err = tx.QueryContext(ctx, s.bind(`SELECT normalized_path FROM routes WHERE site_id=? AND host_id=? AND normalized_path LIKE ? ESCAPE '!'`),
			s.id(site), s.id(hostID), pattern)
	} else {
		rows, err = tx.QueryContext(ctx, s.bind(`SELECT normalized_path FROM routes WHERE site_id=? AND normalized_path LIKE ? ESCAPE '!'`),
			s.id(site), pattern)
	}
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return "", err
		}
		locale, rest, found := strings.Cut(strings.TrimPrefix(path, "/"), "/")
		if found && rest == slug && configured[locale] {
			return path, nil
		}
	}
	return "", rows.Err()
}

// archiveClaimsPath reports whether a type archive uses path, /{slug} in a host's default
// language or /{locale}/{slug} in a configured non-default language, so a publication
// cannot hide an archive behind an article while unrelated paths like /products/{slug} stay free.
func (s *Store) archiveClaimsPath(ctx context.Context, q rowQueryer, site uuid.UUID, path string) (bool, error) {
	return s.archiveClaimsPathForHost(ctx, q, site, uuid.Nil, path)
}

func (s *Store) archiveClaimsPathForHost(ctx context.Context, q rowQueryer, site, host uuid.UUID, path string) (bool, error) {
	trimmed := strings.TrimPrefix(path, "/")
	if trimmed == "" {
		return false, nil
	}
	var slugs []any
	first, rest, found := strings.Cut(trimmed, "/")
	if !found {
		slugs = append(slugs, trimmed)
	} else if rest != "" && !strings.Contains(rest, "/") {
		configured, err := s.siteConfiguredLocales(ctx, q, site)
		if err != nil {
			return false, err
		}
		if configured[first] {
			slugs = append(slugs, rest)
		}
	}
	if len(slugs) == 0 {
		return false, nil
	}
	slot, err := s.archiveGardenSlot(ctx, q, site, host)
	if err != nil {
		return false, err
	}
	var claimed int
	args := append([]any{s.id(site), s.id(slot)}, slugs...)
	err = q.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM content_type_archives WHERE site_id=? AND garden_id=? AND enabled=TRUE AND slug IN (?`+
		strings.Repeat(",?", len(slugs)-1)+")"), args...).Scan(&claimed)
	return claimed > 0, err
}

// PathSuggester returns a function that expands each type's permalink template for imported
// articles on a host, reading a type's settings, the host's languages and the site's time zone
// once per run.
func (s *Store) PathSuggester(ctx context.Context, site, host uuid.UUID) func(typeID uuid.UUID, locale, slug string, published time.Time) (string, error) {
	var layout *LanguageLayout
	type typePaths struct {
		template, base, key string
		err                 error
	}
	known := map[uuid.UUID]typePaths{}
	var location *time.Location
	return func(typeID uuid.UUID, locale, slug string, published time.Time) (string, error) {
		if location == nil {
			var err error
			if location, err = s.siteLocation(ctx, site); err != nil {
				location = nil
				return "", err
			}
		}
		paths, ok := known[typeID]
		if !ok {
			status, err := s.TypeSettings(ctx, site, typeID)
			if err == nil {
				var archive TypeArchive
				archive, err = s.TypeArchiveForGarden(ctx, site, host, typeID)
				base := archive.Slug
				if base == "" {
					base = status.Settings.ArchiveSlug
				}
				paths = typePaths{template: status.Settings.PathTemplate, base: base, key: archive.Key, err: err}
			} else {
				paths.err = err
			}
			known[typeID] = paths
		}
		if paths.err != nil {
			return "", paths.err
		}
		if layout == nil {
			read, err := s.LanguageLayout(ctx, site, host)
			if err != nil {
				return "", err
			}
			layout = &read
		}
		return ExpandPathTemplate(paths.template, PathTemplateValues{Locale: locale, Default: layout.Default, Base: paths.base, TypeKey: paths.key,
			Slug: slug, Time: published.In(location)})
	}
}
