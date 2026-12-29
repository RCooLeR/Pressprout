package storage

import (
	"context"
	"database/sql"
	"slices"
	"time"

	"github.com/google/uuid"
)

type TranslationReadAccess struct {
	Scope   EditorialScope
	Release OperationRelease
	Source  ContentStatus
}

// TranslatableLocales lists the languages of the garden in which the reader may
// add a version of the article. It does not leave out the languages that have
// one already, because the reader may be unable to see all of them.
func (s *Store) TranslatableLocales(ctx context.Context, site uuid.UUID, acc Access, source ContentStatus) ([]string, error) {
	layout, err := s.LanguageLayout(ctx, site, source.GardenID)
	if err != nil {
		return nil, err
	}
	var locales []string
	for _, locale := range layout.Locales {
		if acc.Item(CapContent, TargetFor(source.GardenID, locale, source.TypeID, acc.userID)) {
			locales = append(locales, locale)
		}
	}
	return locales, nil
}

// TranslatableLocales does the same for a credential, whose key may be limited
// to one language.
func (t TranslationReadAccess) TranslatableLocales(ctx context.Context) ([]string, error) {
	locales, err := t.Release.store.TranslatableLocales(ctx, t.Release.authority.SiteID, t.Release.access, t.Source)
	if err != nil || t.Release.key.id == uuid.Nil || t.Release.key.policy.locale == "" {
		return locales, err
	}
	return slices.DeleteFunc(locales, func(locale string) bool { return locale != t.Release.key.policy.locale }), nil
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
	if !allowsOperationAccess(grant, "listTranslations") {
		return TranslationReadAccess{}, time.Time{}, ErrForbidden
	}
	initial, err := s.contentStatus(ctx, tx, a.SiteID, source)
	if err != nil {
		return TranslationReadAccess{}, time.Time{}, err
	}
	if initial.Trashed || !grant.Item(CapReadDraft, initial.Target()) || key.id != uuid.Nil && !key.policy.covers(initial) {
		return TranslationReadAccess{}, time.Time{}, ErrNotFound
	}
	if err = s.lockEditorialItem(ctx, tx, a.SiteID, source); err != nil {
		return TranslationReadAccess{}, time.Time{}, err
	}
	current, err := s.contentStatus(ctx, tx, a.SiteID, source)
	if err != nil {
		return TranslationReadAccess{}, time.Time{}, err
	}
	if current.Trashed || current.TypeID != initial.TypeID || current.Locale != initial.Locale || current.GardenID != initial.GardenID || current.OwnerID != initial.OwnerID {
		return TranslationReadAccess{}, time.Time{}, ErrNotFound
	}
	reach := grant.Reach(CapReadDraft)
	if key.id != uuid.Nil {
		reach = reach.Narrow(key.policy.locale)
	}
	scope := EditorialScope{SiteID: a.SiteID, Reach: reach}
	release := OperationRelease{store: s, authority: a, operation: "listTranslations", access: grant, key: key, oauth: oauth, correlation: uuid.New(), content: source, typ: current.TypeID, locale: current.Locale}
	return TranslationReadAccess{Scope: scope, Release: release, Source: current}, expiry, nil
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
