package storage

import (
	"context"

	"github.com/google/uuid"
)

// OptionPage reads one options page definition without its localized values.
func (s *Store) OptionPage(ctx context.Context, site uuid.UUID, key string) (OptionPageDefinition, error) {
	if site == uuid.Nil || !ValidOptionPageKey(key) {
		return OptionPageDefinition{}, ErrInvalid
	}
	return scanOptionPage(key, s.db.QueryRowContext(ctx, s.bind(readOptionPage), s.id(site), key))
}

// TaxonomyFieldGroup reads one taxonomy term field group without term values.
func (s *Store) TaxonomyFieldGroup(ctx context.Context, site uuid.UUID, kind, key string) (TaxonomyFieldGroupDefinition, error) {
	if site == uuid.Nil || !taxonomyKind(kind) || !ValidOptionPageKey(key) {
		return TaxonomyFieldGroupDefinition{}, ErrInvalid
	}
	return scanTaxonomyFieldGroup(kind, key, s.db.QueryRowContext(ctx, s.bind(readTaxonomyFieldGroup), s.id(site), kind, key))
}

// UserFieldGroup reads one account field group without account values.
func (s *Store) UserFieldGroup(ctx context.Context, site uuid.UUID, key string) (UserFieldGroupDefinition, error) {
	if site == uuid.Nil || !ValidOptionPageKey(key) {
		return UserFieldGroupDefinition{}, ErrInvalid
	}
	return scanUserFieldGroup(key, s.db.QueryRowContext(ctx, s.bind(readUserFieldGroup), s.id(site), key))
}
