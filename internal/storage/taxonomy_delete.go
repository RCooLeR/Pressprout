package storage

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"
)

// TaxonomyTermInUse refuses to delete a localization that a current article
// revision in its locale or a menu in its locale still uses.
type TaxonomyTermInUse struct {
	// Articles counts content items in the locale whose draft or published
	// revision has the term.
	Articles int64
	// Menus counts menus in the locale that link to the term's archive.
	Menus int64
}

func (e *TaxonomyTermInUse) Error() string { return "taxonomy term in use" }
func (e *TaxonomyTermInUse) Unwrap() error { return ErrConflict }

// DeleteTaxonomyLocalization removes one locale of a term: its label, slug,
// description, archive addresses and term field editions. Earlier article
// revisions keep their assignments, so the logical term stays as long as any
// revision names it. Deleting the last localization moves the term's children
// to its parent and removes the term when no revision names it.
func (s *Store) DeleteTaxonomyLocalization(ctx context.Context, site, termID uuid.UUID, locale string) error {
	if site == uuid.Nil || termID == uuid.Nil {
		return ErrInvalid
	}
	locale, err := normalizeLocale(locale)
	if err != nil {
		return err
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if _, err := s.lockTaxonomyTerm(ctx, tx, site, termID); err != nil {
			return err
		}
		var found int
		err := tx.QueryRowContext(ctx, s.bind(`SELECT 1 FROM taxonomy_localizations WHERE site_id=? AND locale=? AND term_id=? FOR UPDATE`),
			s.id(site), locale, s.id(termID)).Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var use TaxonomyTermInUse
		// Revisions become current through content_items and published_items;
		// both writers lock the article, not the term, so this reads committed
		// state. An assignment can only be added while the localization exists,
		// and the localization is locked above.
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM content_items c
			WHERE c.site_id=? AND c.locale=? AND (
				EXISTS (SELECT 1 FROM term_assignments a WHERE a.site_id=c.site_id AND a.term_id=? AND a.content_id=c.content_id AND a.revision=c.draft_revision)
				OR EXISTS (SELECT 1 FROM published_items p JOIN term_assignments a ON a.content_id=p.content_id AND a.revision=p.revision
					WHERE p.content_id=c.content_id AND a.site_id=c.site_id AND a.term_id=?))`),
			s.id(site), locale, s.id(termID), s.id(termID)).Scan(&use.Articles); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM navigation_menu_term_targets WHERE site_id=? AND term_id=? AND locale=?`),
			s.id(site), s.id(termID), locale).Scan(&use.Menus); err != nil {
			return err
		}
		if use.Articles > 0 || use.Menus > 0 {
			return &use
		}
		for _, statement := range []string{
			`DELETE FROM taxonomy_field_editions WHERE site_id=? AND term_id=? AND locale=?`,
			`DELETE FROM taxonomy_slug_claims WHERE site_id=? AND term_id=? AND locale=?`,
			`DELETE FROM taxonomy_localizations WHERE site_id=? AND term_id=? AND locale=?`,
		} {
			if _, err := tx.ExecContext(ctx, s.bind(statement), s.id(site), s.id(termID), locale); err != nil {
				return err
			}
		}
		var remaining bool
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM taxonomy_localizations WHERE site_id=? AND term_id=?)`),
			s.id(site), s.id(termID)).Scan(&remaining); err != nil || remaining {
			return err
		}
		return s.retireTaxonomyTerm(ctx, tx, site, termID)
	})
}

// retireTaxonomyTerm handles a locked term that lost its last localization.
func (s *Store) retireTaxonomyTerm(ctx context.Context, tx *sql.Tx, site, termID uuid.UUID) error {
	var parent uuid.NullUUID
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT parent_id FROM taxonomy_terms WHERE site_id=? AND term_id=?`),
		s.id(site), s.id(termID)).Scan(&parent); err != nil {
		return err
	}
	grandparent := uuid.Nil
	if parent.Valid {
		grandparent = parent.UUID
	}
	// Children move up one level, as in WordPress.
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE taxonomy_terms SET parent_id=? WHERE site_id=? AND parent_id=?`),
		s.nullableID(grandparent), s.id(site), s.id(termID)); err != nil {
		return err
	}
	var assigned bool
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM term_assignments WHERE site_id=? AND term_id=?)`),
		s.id(site), s.id(termID)).Scan(&assigned); err != nil {
		return err
	}
	if assigned {
		// Earlier revisions still name the term. It stays without a
		// localization, so no list, selector or archive shows it.
		_, err := tx.ExecContext(ctx, s.bind(`UPDATE taxonomy_terms SET parent_id=NULL WHERE site_id=? AND term_id=?`),
			s.id(site), s.id(termID))
		return err
	}
	_, err := tx.ExecContext(ctx, s.bind(`DELETE FROM taxonomy_terms WHERE site_id=? AND term_id=?`), s.id(site), s.id(termID))
	return err
}
