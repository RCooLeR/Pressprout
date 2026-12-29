package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"

	"github.com/google/uuid"
)

// ReadingSettingsChange distinguishes omitted values from explicit clearing.
// The locale set is replaced; omitted optional values retain their locked value.
type ReadingSettingsChange struct {
	DefaultLocale string
	PostsPerPage  *int
	FeedItems     *int
	FeedContent   *string
	Locales       []ReadingLocaleChange
}
type ReadingLocaleChange struct {
	Locale             string
	AddressCode        *string
	FormerAddressCodes *[]string
	ContentID          *uuid.UUID
	PostsPageID        *uuid.UUID
	SetPostsPage       bool
	SiteTitle          *string
	Tagline            *string
}

func (change ReadingSettingsChange) resolve(current ReadingSettings) (ReadingSettings, error) {
	result := ReadingSettings{DefaultLocale: change.DefaultLocale, PostsPerPage: current.PostsPerPage, FeedItems: current.FeedItems, FeedContent: current.FeedContent, Locales: make([]HomepageLocale, len(change.Locales))}
	if change.PostsPerPage != nil {
		result.PostsPerPage = *change.PostsPerPage
	}
	if change.FeedItems != nil {
		result.FeedItems = *change.FeedItems
	}
	if change.FeedContent != nil {
		result.FeedContent = *change.FeedContent
	}
	prior := make(map[string]HomepageLocale, len(current.Locales))
	for _, entry := range current.Locales {
		prior[entry.Locale] = entry
	}
	for i, entry := range change.Locales {
		old := prior[entry.Locale]
		next := HomepageLocale{
			Locale:             entry.Locale,
			AddressCode:        old.AddressCode,
			FormerAddressCodes: old.FormerAddressCodes,
			ContentID:          entry.ContentID,
			PostsPageID:        old.PostsPageID,
			SiteProfile:        old.SiteProfile,
		}
		if entry.AddressCode != nil {
			next.AddressCode = *entry.AddressCode
		}
		if entry.FormerAddressCodes != nil {
			next.FormerAddressCodes = *entry.FormerAddressCodes
		}
		if entry.SetPostsPage {
			next.PostsPageID = entry.PostsPageID
		}
		if entry.SiteTitle != nil {
			next.SiteTitle = *entry.SiteTitle
		}
		if entry.Tagline != nil {
			next.Tagline = *entry.Tagline
		}
		result.Locales[i] = next
	}
	result = mergeFormerAddressCodes(current, result)
	return result, result.validate()
}

type OperationReadingSettingsResult struct {
	Settings ReadingSettings
	Conflict bool
	Release  OperationRelease
}

func (s *Store) WriteOperationReadingSettings(ctx context.Context, a OperationAuthority, host uuid.UUID, expected int64, input ReadingSettingsChange) (OperationReadingSettingsResult, error) {
	if host == uuid.Nil || expected < 0 || expected == math.MaxInt64 {
		return OperationReadingSettingsResult{}, ErrInvalid
	}
	var result OperationReadingSettingsResult
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		result = OperationReadingSettingsResult{}
		grant, expiry, key, oauth, err := s.lockSiteOperation(ctx, tx, a, "setReadingSettings")
		if err != nil {
			return err
		}
		if !grant.Place(CapSettings, PlaceIn(host)) {
			return ErrForbidden
		}
		result.Release = OperationRelease{store: s, authority: a, operation: "setReadingSettings", access: grant, key: key, oauth: oauth, correlation: uuid.New()}
		current, err := s.readCompleteReadingSettings(ctx, tx, a.SiteID, host, true)
		if err != nil {
			return err
		}
		if current.Version != expected {
			result.Settings = current
			result.Conflict = true
		} else {
			replacement, err := input.resolve(current)
			if err != nil {
				return err
			}
			result.Settings, err = s.setReadingSettingsTx(ctx, tx, a.SiteID, host, expected, current, replacement)
			if errors.Is(err, ErrConflict) {
				result.Settings, err = s.readCompleteReadingSettings(ctx, tx, a.SiteID, host, true)
				result.Conflict = true
			}
			if err != nil {
				return err
			}
		}
		if !result.Conflict {
			result.Release.committed = true
			if err = s.siteOperationEvent(ctx, tx, result.Release, "operation_committed", "committed"); err != nil {
				return err
			}
		}
		if err = s.provisionPoint("reading-settings-operation:before-commit"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return OperationReadingSettingsResult{}, err
	}
	return result, nil
}
