package storage

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// WordPressTermTarget identifies an existing destination category or tag.
type WordPressTermTarget struct {
	TermID uuid.UUID
	Kind   string
}

// EnsureWordPressTerm registers a missing localized term by slug. An existing
// term with a different label requires the operator to reconcile it explicitly.
func (s *Store) EnsureWordPressTerm(ctx context.Context, in TaxonomyTermInput) (TaxonomyTerm, bool, error) {
	if in.TermID != uuid.Nil || in.SiteID == uuid.Nil || !taxonomyKind(in.Kind) || !ValidTaxonomyLabel(in.Label) {
		return TaxonomyTerm{}, false, ErrInvalid
	}
	locale, err := normalizeLocale(in.Locale)
	if err != nil {
		return TaxonomyTerm{}, false, err
	}
	slug, err := NormalizeTaxonomySlug(in.Slug)
	if err != nil {
		return TaxonomyTerm{}, false, err
	}
	slot, err := s.taxonomyGardenSlot(ctx, s.db, in.SiteID, in.GardenID, false)
	if err != nil {
		return TaxonomyTerm{}, false, err
	}
	find := func() (TaxonomyTerm, error) {
		term := TaxonomyTerm{GardenID: slot, Locale: locale, Kind: in.Kind, Slug: slug}
		err := s.db.QueryRowContext(ctx, s.bind(`SELECT term_id,label FROM taxonomy_localizations
			WHERE site_id=? AND garden_id=? AND locale=? AND kind=? AND normalized_slug=?`),
			s.id(in.SiteID), s.id(slot), locale, in.Kind, slug).Scan(&term.ID, &term.Label)
		if err != nil {
			return TaxonomyTerm{}, err
		}
		if term.Label != in.Label {
			return TaxonomyTerm{}, ErrConflict
		}
		return term, nil
	}
	term, err := find()
	if !errors.Is(err, sql.ErrNoRows) {
		return term, false, err
	}
	term, err = s.RegisterTaxonomyTerm(ctx, in)
	if !errors.Is(err, ErrConflict) {
		return term, err == nil, err
	}
	term, err = find()
	if errors.Is(err, sql.ErrNoRows) {
		return TaxonomyTerm{}, false, ErrConflict
	}
	return term, false, err
}

// WordPressTermMatches separates bindable canonical terms from reservations
// that block automatic creation but do not identify a canonical match.
type WordPressTermMatches struct {
	Canonical         map[string]TaxonomyTerm
	HistoricalAliases map[string]bool
}

// LookupWordPressTerms checks destination occupancy by normalized slug in the main garden.
func (s *Store) LookupWordPressTerms(ctx context.Context, siteID uuid.UUID, locale, kind string, slugs []string) (WordPressTermMatches, error) {
	return s.LookupWordPressTermsForGarden(ctx, siteID, uuid.Nil, locale, kind, slugs)
}

// LookupWordPressTermsForGarden checks destination occupancy by normalized slug in a specific garden.
func (s *Store) LookupWordPressTermsForGarden(ctx context.Context, siteID, gardenID uuid.UUID, locale, kind string, slugs []string) (WordPressTermMatches, error) {
	if siteID == uuid.Nil || !taxonomyKind(kind) {
		return WordPressTermMatches{}, ErrInvalid
	}
	canonical, err := normalizeLocale(locale)
	if err != nil {
		return WordPressTermMatches{}, err
	}
	slot, err := s.taxonomyGardenSlot(ctx, s.db, siteID, gardenID, false)
	if err != nil {
		return WordPressTermMatches{}, err
	}
	seen := make(map[string]bool, len(slugs))
	distinct := make([]string, 0, len(slugs))
	for _, raw := range slugs {
		slug, err := NormalizeTaxonomySlug(raw)
		if err != nil {
			return WordPressTermMatches{}, err
		}
		if !seen[slug] {
			seen[slug] = true
			distinct = append(distinct, slug)
		}
	}
	found := WordPressTermMatches{Canonical: make(map[string]TaxonomyTerm), HistoricalAliases: make(map[string]bool)}
	for batch := range slices.Chunk(distinct, 200) {
		if err := s.lookupWordPressTermBatch(ctx, siteID, slot, canonical, kind, batch, found); err != nil {
			return WordPressTermMatches{}, err
		}
	}
	return found, nil
}

func (s *Store) lookupWordPressTermBatch(ctx context.Context, siteID, gardenSlot uuid.UUID, locale, kind string, slugs []string, found WordPressTermMatches) error {
	args := []any{s.id(siteID), s.id(gardenSlot), locale, kind}
	for _, slug := range slugs {
		args = append(args, slug)
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(slugs)), ",")
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT c.term_id,l.label,c.normalized_slug
		FROM taxonomy_slug_claims c
		LEFT JOIN taxonomy_localizations l ON l.site_id=c.site_id AND l.locale=c.locale AND l.term_id=c.term_id
			AND l.kind=c.kind AND l.normalized_slug=c.normalized_slug
		WHERE c.site_id=? AND c.garden_id=? AND c.locale=? AND c.kind=? AND c.normalized_slug IN (`+placeholders+")"), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		term := TaxonomyTerm{Locale: locale, Kind: kind}
		var label sql.NullString
		if err := rows.Scan(&term.ID, &label, &term.Slug); err != nil {
			return err
		}
		if label.Valid {
			term.Label = label.String
			found.Canonical[term.Slug] = term
		} else {
			found.HistoricalAliases[term.Slug] = true
		}
	}
	return rows.Err()
}

func normalizeWordPressTermTargets(targets []WordPressTermTarget, draftIDs []uuid.UUID) ([]WordPressTermTarget, []uuid.UUID, error) {
	return normalizeWordPressTermTargetsWithMax(targets, draftIDs, MaxTermsPerRevision)
}

func normalizeWordPressTermTargetsWithMax(targets []WordPressTermTarget, draftIDs []uuid.UUID, maxTerms int) ([]WordPressTermTarget, []uuid.UUID, error) {
	if maxTerms <= 0 {
		maxTerms = MaxTermsPerRevision
	}
	if (targets == nil) != (draftIDs == nil) || len(targets) != len(draftIDs) || len(targets) > maxTerms {
		return nil, nil, ErrInvalid
	}
	ordered := slices.Clone(targets)
	ids := slices.Clone(draftIDs)
	slices.SortFunc(ordered, func(a, b WordPressTermTarget) int { return bytes.Compare(a.TermID[:], b.TermID[:]) })
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	for i, target := range ordered {
		if target.TermID == uuid.Nil || target.TermID != ids[i] || !taxonomyKind(target.Kind) || (i > 0 && ids[i-1] == ids[i]) {
			return nil, nil, ErrInvalid
		}
	}
	return ordered, ids, nil
}

func (s *Store) verifyWordPressTermTargets(ctx context.Context, tx *sql.Tx, siteID, gardenID uuid.UUID, locale string, targets []WordPressTermTarget) error {
	if len(targets) == 0 {
		return nil
	}
	slot, err := s.taxonomyGardenSlot(ctx, tx, siteID, gardenID, false)
	if err != nil {
		return err
	}
	ids := make([]uuid.UUID, len(targets))
	for i, target := range targets {
		ids[i] = target.TermID
	}
	kinds := make(map[uuid.UUID]string, len(ids))
	if err := s.lookupWordPressTermKindBatch(ctx, tx, siteID, slot, locale, ids, kinds); err != nil {
		return err
	}
	for _, target := range targets {
		if kinds[target.TermID] != target.Kind {
			return ErrInvalid
		}
	}
	return nil
}

// LookupWordPressTermKinds returns the kinds of already bound UUIDs present in
// the requested destination site and locale (main garden slot).
func (s *Store) LookupWordPressTermKinds(ctx context.Context, siteID uuid.UUID, locale string, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	return s.LookupWordPressTermKindsForGarden(ctx, siteID, uuid.Nil, locale, ids)
}

// LookupWordPressTermKindsForGarden returns the kinds of already bound UUIDs
// present in the requested destination site, garden, and locale.
func (s *Store) LookupWordPressTermKindsForGarden(ctx context.Context, siteID, gardenID uuid.UUID, locale string, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	if siteID == uuid.Nil || slices.Contains(ids, uuid.Nil) {
		return nil, ErrInvalid
	}
	locale, err := normalizeLocale(locale)
	if err != nil {
		return nil, err
	}
	slot, err := s.taxonomyGardenSlot(ctx, s.db, siteID, gardenID, false)
	if err != nil {
		return nil, err
	}
	found := make(map[uuid.UUID]string)
	for batch := range slices.Chunk(ids, 200) {
		if err := s.lookupWordPressTermKindBatch(ctx, s.db, siteID, slot, locale, batch, found); err != nil {
			return nil, err
		}
	}
	return found, nil
}

func (s *Store) lookupWordPressTermKindBatch(ctx context.Context, q wordpressTargetQueryer, siteID, gardenSlot uuid.UUID, locale string, ids []uuid.UUID, kinds map[uuid.UUID]string) error {
	args := []any{s.id(siteID), s.id(gardenSlot), locale}
	for _, id := range ids {
		args = append(args, s.id(id))
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	rows, err := q.QueryContext(ctx, s.bind(`SELECT term_id,kind FROM taxonomy_localizations
		WHERE site_id=? AND garden_id=? AND locale=? AND term_id IN (`+placeholders+")"), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var kind string
		if err := rows.Scan(&id, &kind); err != nil {
			return err
		}
		kinds[id] = kind
	}
	return rows.Err()
}
