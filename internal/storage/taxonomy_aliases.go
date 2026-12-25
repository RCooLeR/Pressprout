package storage

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"
)

func (s *Store) lockTaxonomyTerm(ctx context.Context, tx *sql.Tx, site, termID uuid.UUID) (string, error) {
	kind, _, err := s.lockTaxonomyTermWithGarden(ctx, tx, site, termID)
	return kind, err
}

func (s *Store) lockTaxonomyTermWithGarden(ctx context.Context, tx *sql.Tx, site, termID uuid.UUID) (string, uuid.UUID, error) {
	var kind string
	var garden uuid.UUID
	err := tx.QueryRowContext(ctx, s.bind("SELECT kind,garden_id FROM taxonomy_terms WHERE site_id=? AND term_id=? FOR UPDATE"),
		s.id(site), s.id(termID)).Scan(&kind, &garden)
	if errors.Is(err, sql.ErrNoRows) {
		return "", uuid.Nil, ErrNotFound
	}
	return kind, garden, err
}

func (s *Store) taxonomyCanonicalSlug(ctx context.Context, tx *sql.Tx, site, termID uuid.UUID, locale string) (string, error) {
	var slug string
	err := tx.QueryRowContext(ctx, s.bind(`SELECT normalized_slug FROM taxonomy_localizations
		WHERE site_id=? AND locale=? AND term_id=?`), s.id(site), locale, s.id(termID)).Scan(&slug)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return slug, err
}

func (s *Store) claimTaxonomySlug(ctx context.Context, tx *sql.Tx, site uuid.UUID, term TaxonomyTerm) error {
	scope := []any{s.id(site), s.id(term.GardenID), term.Locale, term.Kind, term.Slug}
	var owner uuid.UUID
	err := tx.QueryRowContext(ctx, s.bind(`SELECT term_id FROM taxonomy_slug_claims
		WHERE site_id=? AND garden_id=? AND locale=? AND kind=? AND normalized_slug=?`), scope...).Scan(&owner)
	switch {
	case err == nil:
		if owner != term.ID {
			return ErrConflict
		}
		return nil
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	// The namespace key resolves races between different logical terms within the same garden.
	// A revert to a retained slug owned by this term reuses the existing claim.
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO taxonomy_slug_claims(site_id,garden_id,locale,kind,normalized_slug,term_id)
		VALUES (?,?,?,?,?,?)`), append(scope, s.id(term.ID))...)
	if uniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// ListTaxonomyAliases pages the retained, decoded slugs for one localization
// in binary order. The current canonical slug is excluded.
func (s *Store) ListTaxonomyAliases(ctx context.Context, site, termID uuid.UUID, locale, after string, limit int) ([]string, error) {
	if site == uuid.Nil || termID == uuid.Nil || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	locale, err := normalizeLocale(locale)
	if err != nil {
		return nil, err
	}
	if after != "" {
		after, err = NormalizeTaxonomySlug(after)
		if err != nil {
			return nil, err
		}
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	canonical, err := s.taxonomyCanonicalSlug(ctx, tx, site, termID, locale)
	if err != nil {
		return nil, err
	}
	// Drive the page directly from the owner index. Joining the
	// localization here can make the optimizer sort all aliases before LIMIT.
	table := "taxonomy_slug_claims"
	if s.engine != PostgreSQL {
		// InnoDB may prefer the clustered namespace index for a prolific
		// term, then scan the site's claims and sort before applying LIMIT.
		table += " FORCE INDEX (taxonomy_slug_claims_owner_idx)"
	}
	query := `SELECT normalized_slug FROM ` + table + `
		WHERE site_id=? AND locale=? AND term_id=? AND normalized_slug>? AND normalized_slug<>?
		ORDER BY normalized_slug LIMIT ?`
	rows, err := tx.QueryContext(ctx, s.bind(query), s.id(site), locale, s.id(termID), after, canonical, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	slugs := make([]string, 0, limit)
	for rows.Next() {
		var slug string
		if err := rows.Scan(&slug); err != nil {
			return nil, err
		}
		slugs = append(slugs, slug)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return slugs, tx.Commit()
}

// ReleaseTaxonomyAlias removes ownership of a historical slug. It serializes
// with edits to the logical term so the canonical slug cannot be released.
func (s *Store) ReleaseTaxonomyAlias(ctx context.Context, site, termID uuid.UUID, locale, slug string) error {
	if site == uuid.Nil || termID == uuid.Nil {
		return ErrInvalid
	}
	locale, err := normalizeLocale(locale)
	if err != nil {
		return err
	}
	slug, err = NormalizeTaxonomySlug(slug)
	if err != nil {
		return err
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		kind, gardenSlot, err := s.lockTaxonomyTermWithGarden(ctx, tx, site, termID)
		if err != nil {
			return err
		}
		canonical, err := s.taxonomyCanonicalSlug(ctx, tx, site, termID, locale)
		if err != nil {
			return err
		}
		if canonical == slug {
			return ErrConflict
		}
		result, err := tx.ExecContext(ctx, s.bind(`DELETE FROM taxonomy_slug_claims
			WHERE site_id=? AND garden_id=? AND locale=? AND kind=? AND normalized_slug=? AND term_id=?`),
			s.id(site), s.id(gardenSlot), locale, kind, slug, s.id(termID))
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err == nil && count == 0 {
			return ErrNotFound
		}
		return err
	})
}
