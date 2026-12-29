package storage

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

// TaxonomyTerm is one localization of a stable site-owned logical term.
// Description belongs to the localization; ParentID to the logical term, so
// every language shares one hierarchy. Count is set only by listings that
// ask for it.
type TaxonomyTerm struct {
	ID          uuid.UUID `json:"term_id"`
	GardenID    uuid.UUID `json:"garden_id,omitzero"`
	Kind        string    `json:"kind"`
	Locale      string    `json:"locale"`
	Label       string    `json:"label"`
	Slug        string    `json:"slug"`
	Description string    `json:"description,omitempty"`
	ParentID    uuid.UUID `json:"parent_id,omitzero"`
	Count       *int64    `json:"count,omitempty"`
}

// TaxonomyTermInput creates or updates a logical term's locale-specific label
// and slug. A nil Description or ParentID keeps the stored value; a ParentID of
// uuid.Nil moves the term to the top level.
type TaxonomyTermInput struct {
	SiteID, TermID, GardenID  uuid.UUID
	Kind, Locale, Label, Slug string
	Description               *string
	ParentID                  *uuid.UUID
	Expected                  *TaxonomyTermLocalization
}

// TaxonomyTermLocalization is the label and slug from an operator's last read.
// A Description in an expectation is compared too; a conflict reports the
// current description when it is not empty.
type TaxonomyTermLocalization struct {
	Label       string  `json:"label"`
	Slug        string  `json:"slug"`
	Description *string `json:"description,omitempty"`
}

// ErrTaxonomyParent rejects a parent from another taxonomy, a parent in a
// taxonomy without hierarchy, the term itself or one of its descendants.
var ErrTaxonomyParent = fmt.Errorf("invalid taxonomy parent: %w", ErrInvalid)

// maxTaxonomyDepth bounds the ancestor walk of a hierarchy change.
const maxTaxonomyDepth = 64

// maxTaxonomyDescription is the description column limit in characters.
const maxTaxonomyDescription = 4000

// TaxonomyLocalizationConflict reports the localization that replaced an operator's snapshot.
type TaxonomyLocalizationConflict struct {
	Current TaxonomyTermLocalization
}

func (e *TaxonomyLocalizationConflict) Error() string { return "taxonomy localization changed" }
func (e *TaxonomyLocalizationConflict) Unwrap() error { return ErrConflict }

func taxonomyKind(kind string) bool { return kind == "category" || kind == "tag" }

// HierarchicalTaxonomy reports whether terms of a kind can have a parent.
func HierarchicalTaxonomy(kind string) bool { return kind == "category" }

// ValidTaxonomyDescription accepts multi-line text up to the column limit.
func ValidTaxonomyDescription(description string) bool {
	return utf8.ValidString(description) && utf8.RuneCountInString(description) <= maxTaxonomyDescription &&
		strings.IndexFunc(description, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) < 0
}

func normalizeTaxonomyDescription(description *string) (*string, error) {
	if description == nil {
		return nil, nil
	}
	text := strings.ReplaceAll(*description, "\r\n", "\n")
	if !ValidTaxonomyDescription(text) {
		return nil, ErrInvalid
	}
	return &text, nil
}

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
func (s *Store) prepareTaxonomyTerm(in TaxonomyTermInput) (TaxonomyTerm, *TaxonomyTermLocalization, *string, error) {
	if in.SiteID == uuid.Nil || !taxonomyKind(in.Kind) {
		return TaxonomyTerm{}, nil, nil, ErrInvalid
	}
	term, err := normalizeTaxonomyLocalization(in.Locale, in.Label, in.Slug)
	if err != nil {
		return TaxonomyTerm{}, nil, nil, err
	}
	description, err := normalizeTaxonomyDescription(in.Description)
	if err != nil {
		return TaxonomyTerm{}, nil, nil, err
	}
	if in.ParentID != nil && *in.ParentID != uuid.Nil && (!HierarchicalTaxonomy(in.Kind) || *in.ParentID == in.TermID) {
		return TaxonomyTerm{}, nil, nil, ErrTaxonomyParent
	}
	id := in.TermID
	expected := in.Expected
	if expected != nil {
		priorSlug, err := NormalizeTaxonomySlug(expected.Slug)
		if err != nil || id == uuid.Nil || !ValidTaxonomyLabel(expected.Label) {
			return TaxonomyTerm{}, nil, nil, ErrInvalid
		}
		priorDescription, err := normalizeTaxonomyDescription(expected.Description)
		if err != nil {
			return TaxonomyTerm{}, nil, nil, err
		}
		expected = &TaxonomyTermLocalization{Label: expected.Label, Slug: priorSlug, Description: priorDescription}
	}
	if id == uuid.Nil {
		id, err = s.newID()
		if err != nil {
			return TaxonomyTerm{}, nil, nil, err
		}
	}
	term.ID, term.Kind = id, in.Kind
	return term, expected, description, nil
}

func (s *Store) registerTaxonomyTermTx(ctx context.Context, tx *sql.Tx, in TaxonomyTermInput, term *TaxonomyTerm, expected *TaxonomyTermLocalization, description *string) error {
	id := term.ID

	if in.TermID == uuid.Nil {
		slot, err := s.taxonomyGardenSlot(ctx, tx, in.SiteID, in.GardenID, in.GardenID != uuid.Nil)
		if err != nil {
			return err
		}
		term.GardenID = slot
		parent := uuid.Nil
		if in.ParentID != nil {
			parent = *in.ParentID
		}
		if parent != uuid.Nil {
			if err := s.checkTaxonomyParent(ctx, tx, in.SiteID, slot, id, in.Kind, parent); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO taxonomy_terms(site_id,term_id,garden_id,kind,parent_id) VALUES (?,?,?,?,?)`),
			s.id(in.SiteID), s.id(id), s.id(slot), in.Kind, s.nullableID(parent)); err != nil {
			if uniqueViolation(err) {
				return ErrConflict
			}
			return err
		}
		term.ParentID = parent
	} else {
		kind, slot, err := s.lockTaxonomyTermWithGarden(ctx, tx, in.SiteID, id)
		if err != nil {
			return err
		}
		if kind != in.Kind {
			return ErrConflict
		}
		if in.GardenID != uuid.Nil {
			reqSlot, err := s.taxonomyGardenSlot(ctx, tx, in.SiteID, in.GardenID, true)
			if err != nil {
				return err
			}
			if reqSlot != slot {
				return ErrConflict
			}
		}
		term.GardenID = slot
		if term.ParentID, err = s.setTaxonomyParent(ctx, tx, in.SiteID, slot, id, kind, in.ParentID); err != nil {
			return err
		}
	}
	stored, err := s.writeTermLocalization(ctx, tx, in.SiteID, *term, expected, false, description)
	term.Description = stored
	return err
}

func (s *Store) RegisterTaxonomyTerm(ctx context.Context, in TaxonomyTermInput) (TaxonomyTerm, error) {
	term, expected, description, err := s.prepareTaxonomyTerm(in)
	if err != nil {
		return TaxonomyTerm{}, err
	}
	err = s.runWrite(ctx, func(tx *sql.Tx) error { return s.registerTaxonomyTermTx(ctx, tx, in, &term, expected, description) })
	if err != nil {
		return TaxonomyTerm{}, err
	}
	return term, nil
}

// checkTaxonomyParent verifies that parent is a term of the same hierarchical
// taxonomy and that termID is not among its ancestors. Each ancestor is read
// with a share lock, so a concurrent move that would close a cycle waits for
// this transaction, or deadlocks and is retried.
func (s *Store) checkTaxonomyParent(ctx context.Context, tx *sql.Tx, site, gardenSlot, termID uuid.UUID, kind string, parent uuid.UUID) error {
	if !HierarchicalTaxonomy(kind) || parent == termID {
		return ErrTaxonomyParent
	}
	share := " FOR SHARE"
	if s.engine != PostgreSQL {
		share = " LOCK IN SHARE MODE"
	}
	for current, depth := parent, 0; current != uuid.Nil; depth++ {
		if depth >= maxTaxonomyDepth {
			return ErrTaxonomyParent
		}
		var ancestorKind string
		var ancestorGarden uuid.UUID
		var next uuid.NullUUID
		err := tx.QueryRowContext(ctx, s.bind(`SELECT kind,garden_id,parent_id FROM taxonomy_terms WHERE site_id=? AND term_id=?`+share),
			s.id(site), s.id(current)).Scan(&ancestorKind, &ancestorGarden, &next)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrTaxonomyParent
		}
		if err != nil {
			return err
		}
		if ancestorKind != kind || ancestorGarden != gardenSlot || (next.Valid && next.UUID == termID) {
			return ErrTaxonomyParent
		}
		current = uuid.Nil
		if next.Valid {
			current = next.UUID
		}
	}
	return nil
}

// setTaxonomyParent changes a locked term's parent when one is requested and
// returns the parent that applies afterwards.
func (s *Store) setTaxonomyParent(ctx context.Context, tx *sql.Tx, site, gardenSlot, termID uuid.UUID, kind string, requested *uuid.UUID) (uuid.UUID, error) {
	var prior uuid.NullUUID
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT parent_id FROM taxonomy_terms WHERE site_id=? AND term_id=?`),
		s.id(site), s.id(termID)).Scan(&prior); err != nil {
		return uuid.Nil, err
	}
	current := uuid.Nil
	if prior.Valid {
		current = prior.UUID
	}
	if requested == nil || *requested == current {
		return current, nil
	}
	if *requested != uuid.Nil {
		if err := s.checkTaxonomyParent(ctx, tx, site, gardenSlot, termID, kind, *requested); err != nil {
			return uuid.Nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE taxonomy_terms SET parent_id=? WHERE site_id=? AND term_id=?`),
		s.nullableID(*requested), s.id(site), s.id(termID)); err != nil {
		return uuid.Nil, err
	}
	return *requested, nil
}

// writeTermLocalization stores one localization and returns the description it
// holds afterwards: the requested one, or the stored one when description is nil.
func (s *Store) writeTermLocalization(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, term TaxonomyTerm, expected *TaxonomyTermLocalization,
	createOnly bool, description *string) (string, error) {
	// MariaDB/MySQL upserts also match a conflicting slug. Update only the
	// actual logical term, then insert when no locale row existed.
	var prior TaxonomyTermLocalization
	var priorDescription string
	err := tx.QueryRowContext(ctx, s.bind(`SELECT label,normalized_slug,description FROM taxonomy_localizations
		WHERE site_id=? AND locale=? AND term_id=?`), s.id(siteID), term.Locale, s.id(term.ID)).Scan(&prior.Label, &prior.Slug, &priorDescription)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if createOnly && err == nil {
		return "", ErrTaxonomyTranslationExists
	}
	if expected != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrConflict
		}
		if prior.Label != expected.Label || prior.Slug != expected.Slug ||
			(expected.Description != nil && *expected.Description != priorDescription) {
			current := prior
			if priorDescription != "" {
				current.Description = &priorDescription
			}
			return "", &TaxonomyLocalizationConflict{Current: current}
		}
	}
	stored := priorDescription
	if description != nil {
		stored = *description
	}
	if prior.Slug != term.Slug {
		if err := s.claimTaxonomySlug(ctx, tx, siteID, term); err != nil {
			return "", err
		}
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO taxonomy_localizations
			(site_id,term_id,garden_id,kind,locale,label,normalized_slug,description) VALUES (?,?,?,?,?,?,?,?)`),
			s.id(siteID), s.id(term.ID), s.id(term.GardenID), term.Kind, term.Locale, term.Label, term.Slug, stored)
	case err == nil:
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE taxonomy_localizations SET label=?,normalized_slug=?,description=?
			WHERE site_id=? AND locale=? AND term_id=?`), term.Label, term.Slug, stored, s.id(siteID), term.Locale, s.id(term.ID))
		if err == nil && prior.Slug != term.Slug {
			err = s.bumpNavigationTarget(ctx, tx, siteID, term.ID, term.Locale, "navigation_menu_term_targets", "term_id")
		}
	}
	if uniqueViolation(err) {
		return "", ErrConflict
	}
	if err == nil && (prior.Label != term.Label || prior.Slug != term.Slug) {
		// Article pages in this language show the term's label and archive link.
		err = s.advanceDependency(ctx, tx, siteID, articleTermsScope, term.Locale)
	}
	return stored, err
}

// ListTaxonomyTerms pages localized terms for selectors and trusted operators in the main garden.
func (s *Store) ListTaxonomyTerms(ctx context.Context, siteID uuid.UUID, locale, kind string, after uuid.UUID, limit int) ([]TaxonomyTerm, error) {
	return s.listTaxonomyTerms(ctx, siteID, uuid.Nil, locale, kind, after, limit, false)
}

// ListTaxonomyTermsWithCounts also counts, per term, the articles published in
// the locale whose published revision has the term (in the main garden).
func (s *Store) ListTaxonomyTermsWithCounts(ctx context.Context, siteID uuid.UUID, locale, kind string, after uuid.UUID, limit int) ([]TaxonomyTerm, error) {
	return s.listTaxonomyTerms(ctx, siteID, uuid.Nil, locale, kind, after, limit, true)
}

// ListTaxonomyTermsForGarden pages localized terms scoped to a specific garden (uuid.Nil = main garden).
func (s *Store) ListTaxonomyTermsForGarden(ctx context.Context, siteID, gardenID uuid.UUID, locale, kind string, after uuid.UUID, limit int, counts bool) ([]TaxonomyTerm, error) {
	return s.listTaxonomyTerms(ctx, siteID, gardenID, locale, kind, after, limit, counts)
}

func (s *Store) listTaxonomyTerms(ctx context.Context, siteID, gardenID uuid.UUID, locale, kind string, after uuid.UUID, limit int, counts bool) ([]TaxonomyTerm, error) {
	if siteID == uuid.Nil || (kind != "" && !taxonomyKind(kind)) || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	canonical, err := normalizeLocale(locale)
	if err != nil {
		return nil, err
	}
	slot, err := s.taxonomyGardenSlot(ctx, s.db, siteID, gardenID, false)
	if err != nil {
		return nil, err
	}
	columns := `SELECT l.term_id,t.garden_id,l.kind,l.locale,l.label,l.normalized_slug,l.description,t.parent_id`
	var args []any
	if counts {
		// The reverse assignment index drives each count; published_items is
		// read by its primary key and scoped to this garden's host.
		var countHost uuid.UUID
		if slot != uuid.Nil {
			countHost = slot
		} else {
			_ = s.db.QueryRowContext(ctx, s.bind(`SELECT garden_id FROM gardens WHERE site_id=? AND main_slot=1`), s.id(siteID)).Scan(&countHost)
		}
		if countHost != uuid.Nil {
			columns += `,(SELECT COUNT(*) FROM term_assignments a JOIN published_items p
				ON p.content_id=a.content_id AND p.revision=a.revision AND p.site_id=a.site_id
				WHERE a.site_id=l.site_id AND a.term_id=l.term_id AND p.locale=l.locale AND p.host_id=?)`
			args = append(args, s.id(countHost))
		} else {
			columns += `,(SELECT COUNT(*) FROM term_assignments a JOIN published_items p
				ON p.content_id=a.content_id AND p.revision=a.revision AND p.site_id=a.site_id
				WHERE a.site_id=l.site_id AND a.term_id=l.term_id AND p.locale=l.locale)`
		}
	}
	query := columns + ` FROM taxonomy_localizations l JOIN taxonomy_terms t ON t.site_id=l.site_id AND t.term_id=l.term_id
		WHERE l.site_id=? AND t.garden_id=? AND l.locale=? AND l.term_id>?`
	args = append(args, s.id(siteID), s.id(slot), canonical, s.id(after))
	if kind != "" {
		query += " AND l.kind=?"
		args = append(args, kind)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+" ORDER BY l.term_id LIMIT ?"), append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]TaxonomyTerm, 0, limit)
	for rows.Next() {
		var term TaxonomyTerm
		var parent uuid.NullUUID
		var count int64
		targets := []any{&term.ID, &term.GardenID, &term.Kind, &term.Locale, &term.Label, &term.Slug, &term.Description, &parent}
		if counts {
			targets = append(targets, &count)
		}
		if err := rows.Scan(targets...); err != nil {
			return nil, err
		}
		if parent.Valid {
			term.ParentID = parent.UUID
		}
		if counts {
			term.Count = &count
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
	slot, err := s.archiveGardenSlot(ctx, tx, q.SiteID, q.HostID)
	if err != nil {
		return TaxonomyArchivePage{}, err
	}
	term := TaxonomyTerm{GardenID: slot, Kind: kind, Locale: locale}
	const query = `SELECT l.term_id,l.label,l.normalized_slug,l.description FROM taxonomy_slug_claims c
		JOIN taxonomy_localizations l ON l.site_id=c.site_id AND l.locale=c.locale AND l.term_id=c.term_id
		WHERE c.site_id=? AND c.garden_id=? AND c.locale=? AND c.kind=? AND c.normalized_slug=?`
	started := time.Now()
	err = tx.QueryRowContext(ctx, s.bind(query), s.id(q.SiteID), s.id(slot), locale, kind, slug).Scan(&term.ID, &term.Label, &term.Slug, &term.Description)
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

func (s *Store) readRevisionTermsForGarden(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, siteID, gardenSlot, contentID uuid.UUID, revision int64) ([]uuid.UUID, error) {
	rows, err := q.QueryContext(ctx, s.bind(`SELECT ta.term_id FROM term_assignments ta
		JOIN taxonomy_terms t ON t.site_id=ta.site_id AND t.term_id=ta.term_id
		WHERE ta.site_id=? AND ta.content_id=? AND ta.revision=? AND t.garden_id=? ORDER BY ta.term_id`),
		s.id(siteID), s.id(contentID), revision, s.id(gardenSlot))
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
	maxTerms := s.Limits().MaxTermsPerRevision
	if len(snap.TermIDs) > maxTerms {
		return termsUnavailable(fmt.Sprintf("an article can have at most %d terms", maxTerms))
	}
	slot, err := s.archiveGardenSlot(ctx, tx, siteID, snap.GardenID)
	if err != nil {
		return err
	}
	ids := slices.Clone(snap.TermIDs)
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	args := []any{s.id(snap.ContentID), snap.Revision, s.id(siteID), s.id(slot), locale}
	for i, id := range ids {
		if id == uuid.Nil || (i > 0 && ids[i-1] == id) {
			return termsUnavailable("choose each term once")
		}
		args = append(args, s.id(id))
	}
	// Only terms with a localization in the revision's site, garden and locale can
	// become assignments. Incomplete inserts roll back with the draft.
	result, err := tx.ExecContext(ctx, s.bind(`INSERT INTO term_assignments(site_id,content_id,revision,term_id)
		SELECT site_id,?,?,term_id FROM taxonomy_localizations WHERE site_id=? AND garden_id=? AND locale=? AND term_id IN (`+
		strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+")"), args...)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != int64(len(ids)) {
		return termsUnavailable("a chosen category or tag is not available in this garden and language")
	}
	snap.TermIDs = ids
	return nil
}
