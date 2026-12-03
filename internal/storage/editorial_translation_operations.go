package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"
)

type TranslationReadAccess struct {
	Scope   EditorialScope
	Release OperationRelease
}

// lockTranslationRead checks the exact per-call permission against the real
// source article; sibling restrictions are applied before cursor selection.
func (s *Store) lockTranslationRead(ctx context.Context, tx *sql.Tx, a OperationAuthority, source uuid.UUID) (TranslationReadAccess, time.Time, error) {
	if source == uuid.Nil {
		return TranslationReadAccess{}, time.Time{}, ErrNotFound
	}
	grant, expiry, key, oauth, err := s.lockOperationCredential(ctx, tx, a, "listTranslations")
	if err != nil {
		return TranslationReadAccess{}, time.Time{}, err
	}
	if !AllowsPerCallOperation(grant, "listTranslations") {
		return TranslationReadAccess{}, time.Time{}, ErrForbidden
	}
	initial, err := s.contentStatus(ctx, tx, a.SiteID, source)
	if err != nil {
		return TranslationReadAccess{}, time.Time{}, err
	}
	if initial.Trashed || !grant.Allows("content.read_draft", initial.Locale, source) || key.id != uuid.Nil && !key.policy.covers(initial) {
		return TranslationReadAccess{}, time.Time{}, ErrNotFound
	}
	if err = s.lockEditorialItem(ctx, tx, a.SiteID, source); err != nil {
		return TranslationReadAccess{}, time.Time{}, err
	}
	current, err := s.contentStatus(ctx, tx, a.SiteID, source)
	if err != nil {
		return TranslationReadAccess{}, time.Time{}, err
	}
	if current.Trashed || current.TypeID != initial.TypeID || current.Locale != initial.Locale {
		return TranslationReadAccess{}, time.Time{}, ErrNotFound
	}
	scope := EditorialScope{SiteID: a.SiteID, Locale: grant.Locale, ContentID: grant.ObjectID, FieldRole: grant.Role}
	if key.id != uuid.Nil {
		if key.policy.locale != "" {
			scope.Locale = key.policy.locale
		}
		if key.policy.content != uuid.Nil {
			scope.ContentID = key.policy.content
		}
		scope.TypeID = key.policy.typ
	}
	release := OperationRelease{store: s, authority: a, operation: "listTranslations", grant: grant, key: key, oauth: oauth, correlation: uuid.New(), content: source, typ: current.TypeID, locale: current.Locale}
	return TranslationReadAccess{Scope: scope, Release: release}, expiry, nil
}
func (s *Store) PrepareTranslationRead(ctx context.Context, a OperationAuthority, source uuid.UUID) (TranslationReadAccess, error) {
	var result TranslationReadAccess
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var expiry time.Time
		var err error
		result, expiry, err = s.lockTranslationRead(ctx, tx, a, source)
		if err != nil {
			return err
		}
		if err = s.siteOperationEvent(ctx, tx, result.Release, "operation_prepared", "prepared"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return TranslationReadAccess{}, err
	}
	return result, nil
}
