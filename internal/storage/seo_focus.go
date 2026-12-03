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
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"
)

// SEOFocus is editorial metadata for one localized article.
type SEOFocus struct {
	Version int64      `json:"version"`
	Phrases []string   `json:"phrases"`
	Related [][]string `json:"related,omitempty"`
}

// SEOFocusGroups holds the primary phrase and its variants, followed by
// related targets, each beginning with its own phrase.
type SEOFocusGroups struct {
	Phrases []string   `json:"phrases"`
	Related [][]string `json:"related,omitempty"`
}

const MaxSEORelatedTargets = 32
const MaxSEOFocusPhraseBytes = 256

var seoApostrophes = strings.NewReplacer("’", "'", "‘", "'", "ʼ", "'")

func seoFocusKey(phrase string, lower cases.Caser) string {
	key := seoApostrophes.Replace(strings.Join(strings.Fields(phrase), " "))
	return norm.NFC.String(lower.String(norm.NFC.String(key)))
}

func normalizeSEOFocus(locale string, phrases []string) ([]string, error) {
	if len(phrases) > 6 {
		return nil, fmt.Errorf("%w: SEO focus allows one primary phrase and five variants", ErrInvalid)
	}
	display := make([]string, 0, len(phrases))
	seen := make(map[string]bool, len(phrases))
	lower := cases.Lower(language.Make(locale))
	for _, phrase := range phrases {
		if len(phrase) > MaxSEOFocusPhraseBytes || !utf8.ValidString(phrase) || strings.IndexFunc(phrase, unicode.IsControl) >= 0 {
			return nil, fmt.Errorf("%w: SEO focus phrases must be valid UTF-8, without controls, and at most %d bytes", ErrInvalid, MaxSEOFocusPhraseBytes)
		}
		phrase = strings.TrimSpace(phrase)
		// Normalize apostrophes before testing letter presence, since some
		// apostrophe code points are Unicode letters on their own.
		if !strings.ContainsFunc(seoApostrophes.Replace(phrase), func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) {
			return nil, fmt.Errorf("%w: each SEO focus phrase must contain a letter or number", ErrInvalid)
		}
		key := seoFocusKey(phrase, lower)
		if seen[key] {
			return nil, fmt.Errorf("%w: SEO focus phrases must be distinct", ErrInvalid)
		}
		seen[key] = true
		display = append(display, phrase)
	}
	return display, nil
}

// NormalizeSEOFocusGroups validates the complete replacement while keeping
// supplied order and authored display spelling.
func NormalizeSEOFocusGroups(locale string, groups SEOFocusGroups) (SEOFocusGroups, error) {
	if len(groups.Related) > MaxSEORelatedTargets || (len(groups.Phrases) == 0 && len(groups.Related) != 0) {
		return SEOFocusGroups{}, fmt.Errorf("%w: SEO focus allows at most %d related groups and requires a primary phrase", ErrInvalid, MaxSEORelatedTargets)
	}
	primary, err := normalizeSEOFocus(locale, groups.Phrases)
	if err != nil {
		return SEOFocusGroups{}, err
	}
	normalized := SEOFocusGroups{Phrases: primary}
	if len(groups.Related) == 0 {
		return normalized, nil
	}
	lower := cases.Lower(language.Make(locale))
	heads := map[string]bool{seoFocusKey(primary[0], lower): true}
	normalized.Related = make([][]string, 0, len(groups.Related))
	for _, group := range groups.Related {
		if len(group) == 0 {
			return SEOFocusGroups{}, fmt.Errorf("%w: every related SEO focus group requires a target", ErrInvalid)
		}
		display, err := normalizeSEOFocus(locale, group)
		if err != nil {
			return SEOFocusGroups{}, err
		}
		head := seoFocusKey(display[0], lower)
		if heads[head] {
			return SEOFocusGroups{}, fmt.Errorf("%w: SEO focus group targets must be distinct", ErrInvalid)
		}
		heads[head] = true
		normalized.Related = append(normalized.Related, display)
	}
	return normalized, nil
}

func equalSEOFocusGroups(a, b SEOFocusGroups) bool {
	return slices.Equal(a.Phrases, b.Phrases) && slices.EqualFunc(a.Related, b.Related, slices.Equal[[]string, string])
}

func (f SEOFocus) groups() SEOFocusGroups {
	return SEOFocusGroups{Phrases: f.Phrases, Related: f.Related}
}

func (s *Store) ArticleSEOFocus(ctx context.Context, site, content, actor uuid.UUID) (SEOFocus, error) {
	return s.articleSEOFocus(ctx, site, content, actor, nil, SEOFocusGroups{}, false)
}

// SetArticleSEOFocus replaces the ordered phrases after a private version check.
// An authorized version conflict returns the current phrases for review.
func (s *Store) SetArticleSEOFocus(ctx context.Context, site, content, actor uuid.UUID, expected int64, phrases []string) (SEOFocus, error) {
	if expected < 0 {
		return SEOFocus{}, ErrInvalid
	}
	return s.articleSEOFocus(ctx, site, content, actor, &expected, SEOFocusGroups{Phrases: phrases}, false)
}

// SetArticleSEOFocusGroups replaces the complete private focus document.
func (s *Store) SetArticleSEOFocusGroups(ctx context.Context, site, content, actor uuid.UUID, expected int64, groups SEOFocusGroups) (SEOFocus, error) {
	if expected < 0 {
		return SEOFocus{}, ErrInvalid
	}
	return s.articleSEOFocus(ctx, site, content, actor, &expected, groups, true)
}

func (s *Store) articleSEOFocus(ctx context.Context, site, content, actor uuid.UUID, expected *int64, groups SEOFocusGroups, replaceRelated bool) (SEOFocus, error) {
	if site == uuid.Nil || content == uuid.Nil || actor == uuid.Nil {
		return SEOFocus{}, ErrInvalid
	}
	var current SEOFocus
	run := s.runWrite
	if expected != nil {
		run = s.runWriteWithoutCommitRetry
	}
	err := run(ctx, func(tx *sql.Tx) error {
		var err error
		current, err = s.articleSEOFocusTx(ctx, tx, site, content, actor, expected, groups, replaceRelated)
		return err
	})
	if err != nil && !errors.Is(err, ErrConflict) {
		return SEOFocus{}, err
	}
	return current, err
}
func (s *Store) articleSEOFocusTx(ctx context.Context, tx *sql.Tx, site, content, actor uuid.UUID, expected *int64, groups SEOFocusGroups, replaceRelated bool) (SEOFocus, error) {
	var current SEOFocus
	err := func() error {
		grant, err := s.lockSiteUserGrant(ctx, tx, site, actor)
		if errors.Is(err, ErrNotFound) {
			return ErrForbidden
		}
		if err != nil {
			return err
		}
		if !grant.Allows("content.read_draft", grant.Locale, grant.ObjectID) ||
			(expected != nil && !grant.Allows("content.edit", grant.Locale, grant.ObjectID)) {
			return ErrForbidden
		}
		if grant.ObjectID != uuid.Nil && grant.ObjectID != content {
			return ErrNotFound
		}
		change := PublicationChange{SiteID: site, ContentID: content, ActorID: actor}
		item, err := s.lockPublicationVersion(ctx, tx, change, true)
		if err != nil {
			return err
		}
		if item.trashed || item.typeID == SectionTypeID(site) || item.draftRevision == 0 ||
			!grant.Allows("content.read_draft", item.locale, content) ||
			(expected != nil && !grant.Allows("content.edit", item.locale, content)) {
			return ErrNotFound
		}
		current, err = s.readSEOFocus(ctx, tx, site, content)
		if err != nil || expected == nil {
			return err
		}
		if current.Version != *expected {
			return ErrConflict
		}
		proposal := groups
		if !replaceRelated {
			proposal.Related = current.Related
		}
		display, err := NormalizeSEOFocusGroups(item.locale, proposal)
		if err != nil || equalSEOFocusGroups(current.groups(), display) {
			return err
		}
		current, err = s.writeSEOFocus(ctx, tx, item, current.Version, display)
		return err
	}()
	if err != nil && !errors.Is(err, ErrConflict) {
		return SEOFocus{}, err
	}
	return current, err
}

func (s *Store) readSEOFocus(ctx context.Context, tx *sql.Tx, site, content uuid.UUID) (SEOFocus, error) {
	var result SEOFocus
	var phrases, related []byte
	// A locking read sees the committed private version after an article-lock
	// wait on MySQL/MariaDB, even if this transaction already has a snapshot.
	err := tx.QueryRowContext(ctx, s.bind("SELECT version,phrases,related FROM article_seo_focus WHERE site_id=? AND content_id=? FOR UPDATE"),
		s.id(site), s.id(content)).Scan(&result.Version, &phrases, &related)
	if errors.Is(err, sql.ErrNoRows) {
		return SEOFocus{Phrases: []string{}}, nil
	}
	if err != nil {
		return SEOFocus{}, err
	}
	groups, err := decodeSEOFocusGroups(phrases, related)
	if err != nil {
		return SEOFocus{}, err
	}
	result.Phrases, result.Related = groups.Phrases, groups.Related
	return result, nil
}

func decodeSEOFocusGroups(phrases, related []byte) (SEOFocusGroups, error) {
	var groups SEOFocusGroups
	if err := json.Unmarshal(phrases, &groups.Phrases); err != nil {
		return SEOFocusGroups{}, err
	}
	if related != nil {
		if err := json.Unmarshal(related, &groups.Related); err != nil {
			return SEOFocusGroups{}, err
		}
	}
	return groups, nil
}

// VerifyWordPressSEOFocusCheckpoints checks private focus and its ownership
// baselines after a native restore, including rows loaded without constraints.
func (s *Store) VerifyWordPressSEOFocusCheckpoints(ctx context.Context) error {
	var invalid bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM wordpress_import_items m
		LEFT JOIN article_seo_focus f ON f.site_id=m.site_id AND f.content_id=m.content_id
		WHERE m.seo_focus_version IS NOT NULL
		AND (m.seo_focus_version<=0 OR f.version IS NULL OR f.version<m.seo_focus_version))`).Scan(&invalid)
	if err != nil {
		return err
	}
	if invalid {
		return errors.New("invalid WordPress SEO focus checkpoint")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT c.locale,f.version,f.phrases,f.related FROM article_seo_focus f
		LEFT JOIN content_items c ON c.site_id=f.site_id AND c.content_id=f.content_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var locale sql.NullString
		var version int64
		var primary, related []byte
		if err := rows.Scan(&locale, &version, &primary, &related); err != nil {
			return err
		}
		groups, err := decodeSEOFocusGroups(primary, related)
		if err != nil || !locale.Valid || version < 1 || groups.Phrases == nil || (related != nil && len(groups.Related) == 0) {
			return errors.New("invalid private article SEO focus")
		}
		normalized, err := NormalizeSEOFocusGroups(locale.String, groups)
		if err != nil || !equalSEOFocusGroups(groups, normalized) {
			return errors.New("invalid private article SEO focus")
		}
	}
	return rows.Err()
}

func (s *Store) writeSEOFocus(ctx context.Context, tx *sql.Tx, item transition, version int64, groups SEOFocusGroups) (SEOFocus, error) {
	if version == math.MaxInt64 || item.generation <= 0 {
		return SEOFocus{}, ErrInvalid
	}
	raw, err := json.Marshal(groups.Phrases)
	if err != nil {
		return SEOFocus{}, err
	}
	var related any
	if len(groups.Related) != 0 {
		rawRelated, err := json.Marshal(groups.Related)
		if err != nil {
			return SEOFocus{}, err
		}
		related = string(rawRelated)
	}
	site, content := s.id(item.SiteID), s.id(item.ContentID)
	if version == 0 {
		_, err = tx.ExecContext(ctx, s.bind("INSERT INTO article_seo_focus (site_id,content_id,version,phrases,related) VALUES (?,?,1,?,?)"), site, content, string(raw), related)
	} else {
		_, err = tx.ExecContext(ctx, s.bind("UPDATE article_seo_focus SET version=version+1,phrases=?,related=? WHERE site_id=? AND content_id=?"), string(raw), related, site, content)
	}
	if err != nil {
		return SEOFocus{}, err
	}
	if err := s.recordPublicationAudit(ctx, tx, item, item.draftRevision, "article.seo_focus.updated", s.now().UTC().Truncate(time.Microsecond)); err != nil {
		return SEOFocus{}, err
	}
	return SEOFocus{Version: version + 1, Phrases: groups.Phrases, Related: groups.Related}, nil
}
