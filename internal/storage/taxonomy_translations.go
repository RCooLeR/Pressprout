package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

// ErrTaxonomyTranslationExists identifies an already-localized logical term.
var ErrTaxonomyTranslationExists = fmt.Errorf("taxonomy translation already exists: %w", ErrConflict)

// CreateTaxonomyTranslation adds a locale, with its label, slug and description,
// to an existing term and preserves its other localizations. An existing
// destination locale always conflicts.
func (s *Store) CreateTaxonomyTranslation(ctx context.Context, site, termID uuid.UUID, locale, label, slug, description string) (TaxonomyTerm, error) {
	if site == uuid.Nil || termID == uuid.Nil {
		return TaxonomyTerm{}, ErrInvalid
	}
	term, err := normalizeTaxonomyLocalization(locale, label, slug)
	if err != nil {
		return TaxonomyTerm{}, err
	}
	text := strings.ReplaceAll(description, "\r\n", "\n")
	if !ValidTaxonomyDescription(text) {
		return TaxonomyTerm{}, ErrInvalid
	}
	term.ID = termID
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		kind, gardenSlot, err := s.lockTaxonomyTermWithGarden(ctx, tx, site, termID)
		if err != nil {
			return err
		}
		term.Kind = kind
		term.GardenID = gardenSlot
		term.Description, err = s.writeTermLocalization(ctx, tx, site, term, nil, true, &text)
		return err
	})
	if err != nil {
		return TaxonomyTerm{}, err
	}
	return term, nil
}

// ListTaxonomyTranslations returns a term's localizations in binary locale
// order. A cursor names the last locale of the previous page.
func (s *Store) ListTaxonomyTranslations(ctx context.Context, site, termID uuid.UUID, after string, limit int) ([]TaxonomyTerm, error) {
	if site == uuid.Nil || termID == uuid.Nil || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	if after != "" {
		var err error
		after, err = normalizeLocale(after)
		if err != nil {
			return nil, err
		}
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var kind string
	err = tx.QueryRowContext(ctx, s.bind("SELECT kind FROM taxonomy_terms WHERE site_id=? AND term_id=?"),
		s.id(site), s.id(termID)).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	terms, err := s.taxonomyTranslationWindow(ctx, tx, site, termID, kind, after, limit)
	if err != nil {
		return nil, err
	}
	return terms, tx.Commit()
}

func (s *Store) taxonomyTranslationWindow(ctx context.Context, tx *sql.Tx, site, termID uuid.UUID, kind, after string, limit int) ([]TaxonomyTerm, error) {
	table := "taxonomy_localizations"
	if s.engine != PostgreSQL {
		// The locale-leading primary key can scan unrelated terms before LIMIT.
		table += " FORCE INDEX (taxonomy_localizations_term_locale_idx)"
	}
	query := `SELECT locale,label,normalized_slug FROM ` + table + `
		WHERE site_id=? AND term_id=? AND locale>? ORDER BY locale LIMIT ?`
	started := time.Now()
	defer diagnostics.SQL(ctx, "taxonomy_translation_window", query, started)
	rows, err := tx.QueryContext(ctx, s.bind(query), s.id(site), s.id(termID), after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]TaxonomyTerm, 0, min(limit, 4))
	for rows.Next() {
		term := TaxonomyTerm{ID: termID, Kind: kind}
		if err := rows.Scan(&term.Locale, &term.Label, &term.Slug); err != nil {
			return nil, err
		}
		items = append(items, term)
	}
	return items, rows.Err()
}
