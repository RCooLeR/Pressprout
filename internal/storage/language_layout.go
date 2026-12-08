package storage

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

// LanguageLayout says where a host's languages live: the default language at /, every other
// language below /<tag>/. Reading settings name the languages and the default; a host
// without them serves English at /.
//
// A path below /<tag>/ belongs to that language, and every other path to the default
// language. The layout applies when a path is claimed (publication, schedules, redirects,
// imports, suggestions); a published route keeps working after the default changes and its
// article may republish there, so nothing rewrites published paths.
type LanguageLayout struct {
	Default string
	// Locales are the host's languages, the default included.
	Locales []string
}

// prefixedLayout prefixes every language. It describes paths where no host is known, such as
// a WordPress export checked before an import chooses its host.
var prefixedLayout = LanguageLayout{}

// Prefix is "" for the default language and "/<tag>" for any other.
func (l LanguageLayout) Prefix(locale string) string {
	if locale == l.Default {
		return ""
	}
	return "/" + locale
}

// Home is the language's home address: / for the default language, /<tag> for others.
func (l LanguageLayout) Home(locale string) string {
	if locale == l.Default {
		return "/"
	}
	return "/" + locale
}

// Path places a path within a language: rest starts with a slash.
func (l LanguageLayout) Path(locale, rest string) string {
	return l.Prefix(locale) + rest
}

func under(path, prefix string) bool {
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

// Fits reports whether a normalized path belongs to locale: a language other than the default
// claims only its own prefix, and the default language claims every path outside the other
// languages' prefixes.
func (l LanguageLayout) Fits(path, locale string) bool {
	if locale == "" || !strings.HasPrefix(path, "/") {
		return false
	}
	if locale != l.Default {
		return under(path, "/"+locale)
	}
	for _, other := range l.Locales {
		if other != l.Default && under(path, "/"+other) {
			return false
		}
	}
	return true
}

// LocaleOf returns the language a path belongs to and the path below its prefix.
func (l LanguageLayout) LocaleOf(path string) (locale, rest string) {
	for _, candidate := range l.Locales {
		if candidate != l.Default && under(path, "/"+candidate) {
			rest = strings.TrimPrefix(path, "/"+candidate)
			if rest == "" {
				rest = "/"
			}
			return candidate, rest
		}
	}
	return l.Default, path
}

// Includes reports whether locale is one of the host's languages.
func (l LanguageLayout) Includes(locale string) bool {
	return slices.Contains(l.Locales, locale)
}

func (settings ReadingSettings) layout() LanguageLayout {
	locales := make([]string, len(settings.Locales))
	for index, entry := range settings.Locales {
		locales[index] = entry.Locale
	}
	return LanguageLayout{Default: settings.DefaultLocale, Locales: locales}
}

// LanguageLayout reads a host's languages and default language.
func (s *Store) LanguageLayout(ctx context.Context, site, host uuid.UUID) (LanguageLayout, error) {
	if site == uuid.Nil || host == uuid.Nil {
		return LanguageLayout{}, ErrInvalid
	}
	return s.languageLayout(ctx, s.db, site, host)
}

func (s *Store) languageLayout(ctx context.Context, q rowQueryer, site, host uuid.UUID) (LanguageLayout, error) {
	const query = "SELECT default_locale,locales FROM reading_settings WHERE site_id=? AND host_id=?"
	defer diagnostics.SQL(ctx, "language_layout", query, time.Now())
	var settings ReadingSettings
	var raw []byte
	err := q.QueryRowContext(ctx, s.bind(query), s.id(site), s.id(host)).Scan(&settings.DefaultLocale, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultReadingSettings().layout(), nil
	}
	if err != nil {
		return LanguageLayout{}, err
	}
	settings.Version, settings.PostsPerPage, settings.FeedItems, settings.FeedContent = 1, defaultPostsPerPage, defaultFeedItems, FeedContentLinks
	settings, err = decodeReadingSettings(settings, raw)
	if err != nil {
		return LanguageLayout{}, err
	}
	return settings.layout(), nil
}
