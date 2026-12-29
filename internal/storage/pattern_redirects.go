package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

const maxPatternPrefixSegments = 32

// PatternRedirect relocates descendants of one literal prefix within one language of the
// host's LanguageLayout (/old/* in the default language, /uk/old/* in Ukrainian).
// Source and Target use the operator syntax with a final /* marker.
type PatternRedirect struct {
	Source  string `json:"source"`
	Target  string `json:"target"`
	Status  int    `json:"status"`
	Version int64  `json:"version"`
}

// NormalizePatternRedirectSource normalizes a host-root rule key or list cursor.
func NormalizePatternRedirectSource(raw string) (string, error) {
	return NormalizePatternRedirectSourceForHost(raw, true)
}

// NormalizePatternRedirectSourceForHost normalizes a rule key or list cursor
// for a host root (hostRoot=true) or a path-prefixed sub-garden (hostRoot=false).
func NormalizePatternRedirectSourceForHost(raw string, hostRoot bool) (string, error) {
	prefix, err := patternRedirectPrefixForHost(raw, hostRoot)
	if err != nil {
		return "", err
	}
	return prefix + "/*", nil
}

func patternRedirectPrefix(raw string) (prefix string, err error) {
	return patternRedirectPrefixForHost(raw, true)
}

func patternRedirectPrefixForHost(raw string, hostRoot bool) (prefix string, err error) {
	literal, wildcard := strings.CutSuffix(raw, "/*")
	if !wildcard || literal == "" || strings.HasSuffix(literal, "/") {
		return "", fmt.Errorf("%w: pattern must end in one /* marker", ErrInvalid)
	}
	prefix, err = NormalizeArticleRedirectPathForHost(literal, hostRoot)
	if err != nil {
		return "", err
	}
	if strings.ContainsRune(prefix, '*') || strings.Count(prefix, "/") > maxPatternPrefixSegments {
		return "", fmt.Errorf("%w: pattern prefix must be literal and use at most %d segments", ErrInvalid, maxPatternPrefixSegments)
	}
	return prefix, nil
}

func normalizePatternRedirect(layout LanguageLayout, rule PatternRedirect, hostRoot bool) (source, target, locale string, err error) {
	source, err = patternRedirectPrefixForHost(rule.Source, hostRoot)
	if err != nil {
		return "", "", "", err
	}
	target, err = patternRedirectPrefixForHost(rule.Target, hostRoot)
	if err != nil {
		return "", "", "", err
	}
	locale, _ = layout.LocaleOf(source)
	targetLocale, _ := layout.LocaleOf(target)
	if locale != targetLocale || source == target || !ValidArticleRedirectStatus(rule.Status) {
		return "", "", "", fmt.Errorf("%w: pattern needs a different target prefix in the same locale and a redirect status", ErrInvalid)
	}
	return source, target, locale, nil
}

const patternRedirectKey = " FROM pattern_redirects WHERE site_id=? AND host_id=? AND source_prefix=?"

// SetPatternRedirect creates, recreates or edits a rule at its expected version.
// A zero expected version creates an inactive or previously absent rule.
func (s *Store) SetPatternRedirect(ctx context.Context, site, host uuid.UUID, expected int64, rule PatternRedirect) (PatternRedirect, error) {
	if site == uuid.Nil || host == uuid.Nil || expected < 0 || expected == math.MaxInt64 {
		return PatternRedirect{}, ErrInvalid
	}
	hostRoot, err := s.HostIsRoot(ctx, site, host)
	if err != nil {
		return PatternRedirect{}, err
	}
	layout, err := s.languageLayout(ctx, s.db, site, host)
	if err != nil {
		return PatternRedirect{}, err
	}
	source, target, locale, err := normalizePatternRedirect(layout, rule, hostRoot)
	if err != nil {
		return PatternRedirect{}, err
	}
	rule.Source, rule.Target = source+"/*", target+"/*"
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		key := []any{s.id(site), s.id(host), source}
		var savedTarget string
		var savedStatus int
		var savedVersion int64
		var active bool
		err := tx.QueryRowContext(ctx, s.bind("SELECT target_prefix,status,version,active"+patternRedirectKey+" FOR UPDATE"), key...).
			Scan(&savedTarget, &savedStatus, &savedVersion, &active)
		if errors.Is(err, sql.ErrNoRows) {
			if expected != 0 {
				return ErrConflict
			}
			rule.Version = 1
			_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO pattern_redirects
				(site_id,host_id,source_prefix,target_prefix,locale,status,version,active) VALUES (?,?,?,?,?,?,1,TRUE)`),
				key[0], key[1], source, target, locale, rule.Status)
			if uniqueViolation(err) {
				return ErrConflict
			}
			return err
		}
		if err != nil {
			return err
		}
		if active && expected != savedVersion || !active && expected != 0 {
			return ErrConflict
		}
		if active && target == savedTarget && rule.Status == savedStatus {
			rule.Version = savedVersion
			return nil
		}
		if savedVersion == math.MaxInt64 {
			return ErrConflict
		}
		rule.Version = savedVersion + 1
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE pattern_redirects SET target_prefix=?,locale=?,status=?,version=?,active=TRUE
			WHERE site_id=? AND host_id=? AND source_prefix=?`), target, locale, rule.Status, rule.Version, key[0], key[1], source)
		return err
	})
	if err != nil {
		return PatternRedirect{}, err
	}
	return rule, nil
}

// RemovePatternRedirect retains a tombstone so the version is never reused.
func (s *Store) RemovePatternRedirect(ctx context.Context, site, host uuid.UUID, rawSource string, expected int64) error {
	if site == uuid.Nil || host == uuid.Nil || expected < 1 || expected == math.MaxInt64 {
		return ErrInvalid
	}
	hostRoot, err := s.HostIsRoot(ctx, site, host)
	if err != nil {
		return err
	}
	source, err := patternRedirectPrefixForHost(rawSource, hostRoot)
	if err != nil {
		return err
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE pattern_redirects SET active=FALSE,version=version+1
			WHERE site_id=? AND host_id=? AND source_prefix=? AND version=? AND active=TRUE`), s.id(site), s.id(host), source, expected)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err == nil && count == 0 {
			return ErrConflict
		}
		return err
	})
}

// ListPatternRedirects returns active rules in source order. The cursor uses
// the same /* spelling as the source in a returned rule.
func (s *Store) ListPatternRedirects(ctx context.Context, site, host uuid.UUID, after string, limit int) ([]PatternRedirect, error) {
	if site == uuid.Nil || host == uuid.Nil || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	if after != "" {
		hostRoot, err := s.HostIsRoot(ctx, site, host)
		if err != nil {
			return nil, err
		}
		after, err = patternRedirectPrefixForHost(after, hostRoot)
		if err != nil {
			return nil, err
		}
	}
	const query = `SELECT source_prefix,target_prefix,status,version FROM pattern_redirects
		WHERE site_id=? AND host_id=? AND source_prefix>? AND active=TRUE ORDER BY source_prefix LIMIT ?`
	rows, err := s.db.QueryContext(ctx, s.bind(query), s.id(site), s.id(host), after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]PatternRedirect, 0, limit)
	for rows.Next() {
		var rule PatternRedirect
		if err := rows.Scan(&rule.Source, &rule.Target, &rule.Status, &rule.Version); err != nil {
			return nil, err
		}
		rule.Source += "/*"
		rule.Target += "/*"
		result = append(result, rule)
	}
	return result, rows.Err()
}

// ResolvePatternRedirect checks the route and rule in the same snapshot as
// the expanded destination. A more specific rule with an unavailable target
// does not fall back to a shorter prefix. Exact route rows and retained
// removals take precedence. A path that was already gone before recording
// withdrawals began cannot be inferred without retained alias removal evidence.
func (s *Store) ResolvePatternRedirect(ctx context.Context, site, host uuid.UUID, escapedPath string) (string, int, error) {
	if site == uuid.Nil || host == uuid.Nil {
		return "", 0, ErrInvalid
	}
	hostRoot, err := s.HostIsRoot(ctx, site, host)
	if err != nil {
		return "", 0, err
	}
	path, err := NormalizeArticleRedirectPathForHost(escapedPath, hostRoot)
	if err != nil {
		return "", 0, ErrNotFound
	}
	// A rule keeps the language it was saved in, so it outlives a change of the default language.
	args := []any{s.id(site), s.id(host)}
	for i := 1; i < len(path) && len(args) < maxPatternPrefixSegments+2; i++ {
		if path[i] == '/' {
			args = append(args, path[:i])
		}
	}
	count := len(args) - 2
	if count == 0 {
		return "", 0, ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return "", 0, err
	}
	defer tx.Rollback()
	const ruleLookup = `SELECT source_prefix,target_prefix,locale,status FROM pattern_redirects
		WHERE site_id=? AND host_id=? AND active=TRUE AND source_prefix IN (`
	query := ruleLookup + strings.Repeat("?,", count-1) + `?)
		AND NOT EXISTS (SELECT 1 FROM routes WHERE site_id=? AND host_id=? AND normalized_path=?)
		AND NOT EXISTS (SELECT 1 FROM pattern_redirect_withdrawals WHERE site_id=? AND host_id=? AND normalized_path=?)
		AND NOT EXISTS (SELECT 1 FROM article_redirect_removals WHERE site_id=? AND host_id=? AND normalized_path=?)
		ORDER BY OCTET_LENGTH(source_prefix) DESC LIMIT 1`
	pathKey := []any{s.id(site), s.id(host), path}
	for range 3 {
		args = append(args, pathKey...)
	}
	var source, targetPrefix, locale string
	var status int
	started := time.Now()
	err = tx.QueryRowContext(ctx, s.bind(query), args...).Scan(&source, &targetPrefix, &locale, &status)
	diagnostics.SQL(ctx, "public_pattern_redirect_rule", query, started)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, ErrNotFound
	}
	if err != nil {
		return "", 0, err
	}
	suffix, found := strings.CutPrefix(path, source+"/")
	if !found || suffix == "" {
		return "", 0, ErrNotFound
	}
	prefix, err := patternRedirectPrefixForHost(targetPrefix+"/*", hostRoot)
	if err != nil || prefix != targetPrefix {
		return "", 0, ErrNotFound
	}
	// The target must be a public article in the rule's language.
	target := targetPrefix + "/" + suffix
	normalized, err := NormalizeArticleRedirectPathForHost(target, hostRoot)
	if err != nil || normalized != target || target == path || !ValidArticleRedirectStatus(status) {
		return "", 0, ErrNotFound
	}
	const targetGate = `SELECT EXISTS (SELECT 1 FROM published_items p` + canonicalPublicationJoins + `
		JOIN content_items i ON i.site_id=p.site_id AND i.content_id=p.content_id AND i.type_id=p.type_id
			AND i.locale=p.locale AND i.publication_generation=p.publication_generation AND i.trashed=FALSE
		WHERE p.site_id=? AND p.host_id=? AND p.canonical_path=? AND p.locale=? AND p.type_id<>? AND p.visibility='public')`
	var eligible bool
	started = time.Now()
	err = tx.QueryRowContext(ctx, s.bind(targetGate), s.id(site), s.id(host), target, locale, s.id(SectionTypeID(site))).Scan(&eligible)
	diagnostics.SQL(ctx, "public_pattern_redirect_target", targetGate, started)
	if err != nil {
		return "", 0, err
	}
	if !eligible {
		return "", 0, ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return "", 0, err
	}
	return target, status, nil
}

func (s *Store) retainPatternRedirectWithdrawals(ctx context.Context, tx *sql.Tx, site, content uuid.UUID) error {
	query := `INSERT INTO pattern_redirect_withdrawals (site_id,host_id,normalized_path)
		SELECT site_id,host_id,normalized_path FROM routes WHERE site_id=? AND content_id=?`
	if s.engine == PostgreSQL {
		query += " ON CONFLICT (site_id,host_id,normalized_path) DO NOTHING"
	} else {
		query += " ON DUPLICATE KEY UPDATE normalized_path=pattern_redirect_withdrawals.normalized_path"
	}
	_, err := tx.ExecContext(ctx, s.bind(query), s.id(site), s.id(content))
	return err
}

// VerifyPatternRedirects validates retained rules, versions and withdrawn
// paths after a native restore. A configured destination may be unpublished.
func (s *Store) VerifyPatternRedirects(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, "SELECT site_id,host_id,locale,source_prefix,target_prefix,status,version FROM pattern_redirects")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var site, host uuid.UUID
		var locale string
		var rule PatternRedirect
		if err := rows.Scan(&site, &host, &locale, &rule.Source, &rule.Target, &rule.Status, &rule.Version); err != nil {
			return err
		}
		source, target := rule.Source, rule.Target
		rule.Source += "/*"
		rule.Target += "/*"
		hostRoot, rootErr := s.HostIsRoot(ctx, site, host)
		if rootErr != nil {
			return rootErr
		}
		// The language was the layout's when the rule was saved; the layout may have changed since.
		canonicalSource, sourceErr := patternRedirectPrefixForHost(rule.Source, hostRoot)
		canonicalTarget, targetErr := patternRedirectPrefixForHost(rule.Target, hostRoot)
		canonicalLocale, localeErr := CanonicalLocale(locale)
		if sourceErr != nil || targetErr != nil || localeErr != nil || site == uuid.Nil || host == uuid.Nil || rule.Version <= 0 ||
			source != canonicalSource || target != canonicalTarget || source == target || locale != canonicalLocale ||
			!ValidArticleRedirectStatus(rule.Status) {
			return errors.New("invalid retained pattern redirect")
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	paths, err := s.db.QueryContext(ctx, "SELECT site_id,host_id,normalized_path FROM pattern_redirect_withdrawals")
	if err != nil {
		return err
	}
	defer paths.Close()
	for paths.Next() {
		var site, host uuid.UUID
		var path string
		if err := paths.Scan(&site, &host, &path); err != nil {
			return err
		}
		canonical, err := normalizePath(path)
		if err != nil || path != canonical || site == uuid.Nil || host == uuid.Nil {
			return errors.New("invalid retained pattern redirect withdrawal")
		}
	}
	return paths.Err()
}
