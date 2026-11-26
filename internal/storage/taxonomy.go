package storage

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/diagnostics"
)

// TaxonomyTerm is one localization of a stable site-owned logical term.
type TaxonomyTerm struct {
	ID     uuid.UUID `json:"term_id"`
	Kind   string    `json:"kind"`
	Locale string    `json:"locale"`
	Label  string    `json:"label"`
	Slug   string    `json:"slug"`
}

// TaxonomyTermInput creates or updates a logical term's locale-specific label and slug.
type TaxonomyTermInput struct {
	SiteID, TermID            uuid.UUID
	Kind, Locale, Label, Slug string
	Expected                  *TaxonomyTermLocalization
}

// TaxonomyTermLocalization is the label and slug from an operator's last read.
type TaxonomyTermLocalization struct {
	Label string `json:"label"`
	Slug  string `json:"slug"`
}

// TaxonomyLocalizationConflict reports the localization that replaced an operator's snapshot.
type TaxonomyLocalizationConflict struct {
	Current TaxonomyTermLocalization
}

func (e *TaxonomyLocalizationConflict) Error() string { return "taxonomy localization changed" }
func (e *TaxonomyLocalizationConflict) Unwrap() error { return ErrConflict }

func taxonomyKind(kind string) bool { return kind == "category" || kind == "tag" }

// ValidTaxonomyLabel reports whether a label can be stored on a term.
func ValidTaxonomyLabel(label string) bool { return fileText(label, 255) }

// NormalizeTaxonomySlug canonicalizes a single taxonomy path segment.
func NormalizeTaxonomySlug(raw string) (string, error) {
	if raw == "" || strings.Contains(raw, "/") {
		return "", ErrInvalid
	}
	path, err := normalizePath("/" + raw)
	if err != nil {
		return "", err
	}
	return path[1:], nil
}

func normalizeTaxonomyLocalization(locale, label, slug string) (TaxonomyTerm, error) {
	if !ValidTaxonomyLabel(label) {
		return TaxonomyTerm{}, ErrInvalid
	}
	locale, err := normalizeLocale(locale)
	if err != nil {
		return TaxonomyTerm{}, err
	}
	slug, err = NormalizeTaxonomySlug(slug)
	if err != nil {
		return TaxonomyTerm{}, err
	}
	return TaxonomyTerm{Locale: locale, Label: label, Slug: slug}, nil
}

// RegisterTaxonomyTerm writes one localized term without changing its identity
// or any retained revision assignments.
func (s *Store) RegisterTaxonomyTerm(ctx context.Context, in TaxonomyTermInput) (TaxonomyTerm, error) {
	if in.SiteID == uuid.Nil || !taxonomyKind(in.Kind) {
		return TaxonomyTerm{}, ErrInvalid
	}
	term, err := normalizeTaxonomyLocalization(in.Locale, in.Label, in.Slug)
	if err != nil {
		return TaxonomyTerm{}, err
	}
	id := in.TermID
	expected := in.Expected
	if expected != nil {
		priorSlug, err := NormalizeTaxonomySlug(expected.Slug)
		if err != nil || id == uuid.Nil || !ValidTaxonomyLabel(expected.Label) {
			return TaxonomyTerm{}, ErrInvalid
		}
		expected = &TaxonomyTermLocalization{Label: expected.Label, Slug: priorSlug}
	}
	if id == uuid.Nil {
		id, err = s.newID()
		if err != nil {
			return TaxonomyTerm{}, err
		}
	}
	term.ID, term.Kind = id, in.Kind
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		if in.TermID == uuid.Nil {
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO taxonomy_terms(site_id,term_id,kind) VALUES (?,?,?)`),
				s.id(in.SiteID), s.id(id), in.Kind); err != nil {
				if uniqueViolation(err) {
					return ErrConflict
				}
				return err
			}
		} else {
			kind, err := s.lockTaxonomyTerm(ctx, tx, in.SiteID, id)
			if err != nil {
				return err
			}
			if kind != in.Kind {
				return ErrConflict
			}
		}
		return s.writeTermLocalization(ctx, tx, in.SiteID, term, expected, false)
	})
	if err != nil {
		return TaxonomyTerm{}, err
	}
	return term, nil
}

func (s *Store) writeTermLocalization(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, term TaxonomyTerm, expected *TaxonomyTermLocalization, createOnly bool) error {
	// MariaDB/MySQL upserts also match a conflicting slug. Update only the
	// actual logical term, then insert when no locale row existed.
	var prior TaxonomyTermLocalization
	err := tx.QueryRowContext(ctx, s.bind(`SELECT label,normalized_slug FROM taxonomy_localizations
		WHERE site_id=? AND locale=? AND term_id=?`), s.id(siteID), term.Locale, s.id(term.ID)).Scan(&prior.Label, &prior.Slug)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if createOnly && err == nil {
		return ErrTaxonomyTranslationExists
	}
	if expected != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		if prior != *expected {
			return &TaxonomyLocalizationConflict{Current: prior}
		}
	}
	if prior.Slug != term.Slug {
		if err := s.claimTaxonomySlug(ctx, tx, siteID, term); err != nil {
			return err
		}
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO taxonomy_localizations
			(site_id,term_id,kind,locale,label,normalized_slug) VALUES (?,?,?,?,?,?)`),
			s.id(siteID), s.id(term.ID), term.Kind, term.Locale, term.Label, term.Slug)
	case err == nil:
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE taxonomy_localizations SET label=?,normalized_slug=?
			WHERE site_id=? AND locale=? AND term_id=?`), term.Label, term.Slug, s.id(siteID), term.Locale, s.id(term.ID))
		if err == nil && prior.Slug != term.Slug {
			err = s.bumpNavigationTarget(ctx, tx, siteID, term.ID, term.Locale, "navigation_menu_term_targets", "term_id")
		}
	}
	if uniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// ListTaxonomyTerms pages localized terms for selectors and trusted operators.
func (s *Store) ListTaxonomyTerms(ctx context.Context, siteID uuid.UUID, locale, kind string, after uuid.UUID, limit int) ([]TaxonomyTerm, error) {
	if siteID == uuid.Nil || (kind != "" && !taxonomyKind(kind)) || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	canonical, err := normalizeLocale(locale)
	if err != nil {
		return nil, err
	}
	query := `SELECT term_id,kind,locale,label,normalized_slug FROM taxonomy_localizations WHERE site_id=? AND locale=? AND term_id>?`
	args := []any{s.id(siteID), canonical, s.id(after)}
	if kind != "" {
		query += " AND kind=?"
		args = append(args, kind)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+" ORDER BY term_id LIMIT ?"), append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]TaxonomyTerm, 0, limit)
	for rows.Next() {
		var term TaxonomyTerm
		if err := rows.Scan(&term.ID, &term.Kind, &term.Locale, &term.Label, &term.Slug); err != nil {
			return nil, err
		}
		items = append(items, term)
	}
	return items, rows.Err()
}

// PublicTaxonomy reads the live localized term and current canonical
// publications in one snapshot. Historical slugs return the current
// localization with no member query so the caller can redirect directly.
func (s *Store) PublicTaxonomy(ctx context.Context, q ArchiveQuery, kind, rawSlug string) (TaxonomyTerm, []PublishedItem, error) {
	page, err := s.readPublicTaxonomy(ctx, q, kind, rawSlug, false)
	return page.Term, page.Items, err
}

// TaxonomyArchivePage includes current translations when serving the
// canonical first page of a term archive.
type TaxonomyArchivePage struct {
	Term         TaxonomyTerm
	Items        []PublishedItem
	Translations []TaxonomyTerm
}

// PublicTaxonomyPage includes localized archive links for canonical item lists.
func (s *Store) PublicTaxonomyPage(ctx context.Context, q ArchiveQuery, kind, rawSlug string) (TaxonomyArchivePage, error) {
	return s.readPublicTaxonomy(ctx, q, kind, rawSlug, q.After == nil && q.TypeID == uuid.Nil)
}

func (s *Store) readPublicTaxonomy(ctx context.Context, q ArchiveQuery, kind, rawSlug string, withTranslations bool) (TaxonomyArchivePage, error) {
	if q.SiteID == uuid.Nil || q.HostID == uuid.Nil || !taxonomyKind(kind) || q.Filter != nil {
		return TaxonomyArchivePage{}, ErrInvalid
	}
	locale, err := normalizeLocale(q.Locale)
	if err != nil {
		return TaxonomyArchivePage{}, err
	}
	slug, err := NormalizeTaxonomySlug(rawSlug)
	if err != nil {
		return TaxonomyArchivePage{}, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return TaxonomyArchivePage{}, err
	}
	defer tx.Rollback()
	term := TaxonomyTerm{Kind: kind, Locale: locale}
	const query = `SELECT l.term_id,l.label,l.normalized_slug FROM taxonomy_slug_claims c
		JOIN taxonomy_localizations l ON l.site_id=c.site_id AND l.locale=c.locale AND l.term_id=c.term_id
		WHERE c.site_id=? AND c.locale=? AND c.kind=? AND c.normalized_slug=?`
	started := time.Now()
	err = tx.QueryRowContext(ctx, s.bind(query), s.id(q.SiteID), locale, kind, slug).Scan(&term.ID, &term.Label, &term.Slug)
	diagnostics.SQL(ctx, "public_taxonomy_term", query, started)
	if errors.Is(err, sql.ErrNoRows) {
		return TaxonomyArchivePage{}, ErrNotFound
	}
	if err != nil {
		return TaxonomyArchivePage{}, err
	}
	if term.Slug != slug {
		if q.Limit < 0 || q.Limit > maxPostsPerPage+1 {
			return TaxonomyArchivePage{}, ErrInvalid
		}
		if q.After != nil && !q.After.Valid() {
			return TaxonomyArchivePage{}, ErrInvalid
		}
		return TaxonomyArchivePage{Term: term}, tx.Commit()
	}
	items, err := s.listPublished(ctx, q, term.ID, tx, nil)
	if err != nil {
		return TaxonomyArchivePage{}, err
	}
	page := TaxonomyArchivePage{Term: term, Items: items}
	if withTranslations {
		terms, err := s.taxonomyTranslationWindow(ctx, tx, q.SiteID, term.ID, kind, "", MaxLanguageAlternates+1)
		if err != nil {
			return TaxonomyArchivePage{}, err
		}
		// Omit oversized clusters on every locale to avoid partial reciprocity.
		if len(terms) <= MaxLanguageAlternates {
			page.Translations = terms
		}
	}
	return page, tx.Commit()
}

// MaxTermsPerRevision bounds the complete set of assignments in a revision.
const MaxTermsPerRevision = 50

func (s *Store) readRevisionTerms(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, contentID uuid.UUID, revision int64) ([]uuid.UUID, error) {
	rows, err := q.QueryContext(ctx, s.bind("SELECT term_id FROM term_assignments WHERE content_id=? AND revision=? ORDER BY term_id"),
		s.id(contentID), revision)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) insertRevisionTerms(ctx context.Context, tx *sql.Tx, snap *Snapshot, siteID uuid.UUID, locale string) error {
	if len(snap.TermIDs) == 0 {
		snap.TermIDs = []uuid.UUID{}
		return nil
	}
	if len(snap.TermIDs) > MaxTermsPerRevision {
		return ErrInvalid
	}
	ids := slices.Clone(snap.TermIDs)
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	args := []any{s.id(snap.ContentID), snap.Revision, s.id(siteID), locale}
	for i, id := range ids {
		if id == uuid.Nil || (i > 0 && ids[i-1] == id) {
			return ErrInvalid
		}
		args = append(args, s.id(id))
	}
	// Only terms with a localization in the revision's site and locale can
	// become assignments. Incomplete inserts roll back with the draft.
	result, err := tx.ExecContext(ctx, s.bind(`INSERT INTO term_assignments(site_id,content_id,revision,term_id)
		SELECT site_id,?,?,term_id FROM taxonomy_localizations WHERE site_id=? AND locale=? AND term_id IN (`+
		strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+")"), args...)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != int64(len(ids)) {
		return ErrInvalid
	}
	snap.TermIDs = ids
	return nil
}
