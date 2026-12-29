package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

// Categories and tags belong to one garden, so whoever holds the taxonomy
// capability for that garden may manage them. A term is used in every language
// and by every type, which is why a grant limited to some of them is not enough.

// taxonomyGardenID turns the stored garden of a term into the garden's ID. Terms
// of the main garden are stored without one.
func (s *Store) taxonomyGardenID(ctx context.Context, q rowQueryer, site, stored uuid.UUID) (uuid.UUID, error) {
	if stored != uuid.Nil {
		return stored, nil
	}
	var main uuid.UUID
	err := q.QueryRowContext(ctx, s.bind(`SELECT garden_id FROM gardens WHERE site_id=? AND main_slot=1`), s.id(site)).Scan(&main)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	return main, err
}

// managesTerms checks acc against the garden that stores a term. A term outside
// the account's gardens is not found, whether it exists or not.
func (s *Store) managesTerms(ctx context.Context, q rowQueryer, acc Access, site, stored uuid.UUID) error {
	if acc.Site(CapTaxonomy) {
		return nil
	}
	garden, err := s.taxonomyGardenID(ctx, q, site, stored)
	if err != nil {
		return err
	}
	if !acc.Place(CapTaxonomy, PlaceIn(garden)) {
		return ErrNotFound
	}
	return nil
}

// CheckTermAccess reports whether acc may manage the term.
func (s *Store) CheckTermAccess(ctx context.Context, acc Access, site, term uuid.UUID) error {
	if acc.Site(CapTaxonomy) {
		return nil
	}
	if !acc.AnyPlace(CapTaxonomy) {
		return &CapabilityError{Capability: CapTaxonomy, Part: "Managing categories and tags"}
	}
	var stored uuid.UUID
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT garden_id FROM taxonomy_terms WHERE site_id=? AND term_id=?`), s.id(site), s.id(term)).Scan(&stored)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return s.managesTerms(ctx, s.db, acc, site, stored)
}

// checkNewTermGarden checks the garden of a term that is being created. An
// account of some gardens has to name one of them.
func (s *Store) checkNewTermGarden(ctx context.Context, tx *sql.Tx, acc Access, site, garden uuid.UUID) error {
	if acc.Site(CapTaxonomy) {
		return nil
	}
	named := garden != uuid.Nil
	garden, err := s.taxonomyGardenID(ctx, tx, site, garden)
	if err != nil {
		return err
	}
	if acc.Place(CapTaxonomy, PlaceIn(garden)) {
		return nil
	}
	if !named {
		return &FieldValidationError{FieldKey: "garden_id", Reason: "name the garden of the new category or tag, because this account does not manage those of the main garden"}
	}
	return &CapabilityError{Capability: CapTaxonomy, Part: "Creating categories and tags in this garden"}
}

// checkTermMenus refuses to change the menus of gardens that acc does not manage.
func (s *Store) checkTermMenus(ctx context.Context, tx *sql.Tx, acc Access, site, term uuid.UUID, locale string) error {
	if acc.Site(CapTaxonomy) {
		return nil
	}
	menus, err := s.linkedNavigationMenus(ctx, tx, site, "navigation_menu_term_targets", "term_id", term, locale)
	if err != nil {
		return err
	}
	for _, menu := range menus {
		if err := s.managesTerms(ctx, tx, acc, site, menu.gardenID); errors.Is(err, ErrNotFound) {
			return fmt.Errorf("%w: a menu of another garden links to this term; ask an administrator of the whole site", ErrConflict)
		} else if err != nil {
			return err
		}
	}
	return nil
}
