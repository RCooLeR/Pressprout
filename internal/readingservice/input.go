package readingservice

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// BodyLimit permits up to 100 locale profiles at their native limits even when
// supplementary Unicode characters use JSON surrogate-pair escapes.
const BodyLimit = 640 << 10

var ErrInput = errors.New("invalid reading settings JSON fields")

type Input struct {
	DefaultLocale string          `json:"default_locale"`
	PostsPerPage  json.RawMessage `json:"posts_per_page"`
	FeedItems     json.RawMessage `json:"feed_items"`
	FeedContent   json.RawMessage `json:"feed_content"`
	Locales       []*LocaleInput  `json:"locales"`
}
type LocaleInput struct {
	Locale             string          `json:"locale"`
	AddressCode        json.RawMessage `json:"address_code"`
	FormerAddressCodes json.RawMessage `json:"former_address_codes"`
	ContentID          json.RawMessage `json:"content_id"`
	PostsPageID        json.RawMessage `json:"posts_page_id"`
	SiteTitle          json.RawMessage `json:"site_title"`
	Tagline            json.RawMessage `json:"tagline"`
}

func optional[T any](raw json.RawMessage) (*T, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var value *T
	if json.Unmarshal(raw, &value) != nil || value == nil {
		return nil, ErrInput
	}
	return value, nil
}
func (input Input) Change() (storage.ReadingSettingsChange, error) {
	if input.DefaultLocale == "" || input.Locales == nil {
		return storage.ReadingSettingsChange{}, ErrInput
	}
	result := storage.ReadingSettingsChange{DefaultLocale: input.DefaultLocale, Locales: make([]storage.ReadingLocaleChange, len(input.Locales))}
	var err error
	if result.PostsPerPage, err = optional[int](input.PostsPerPage); err != nil {
		return result, err
	}
	if result.FeedItems, err = optional[int](input.FeedItems); err != nil {
		return result, err
	}
	if result.FeedContent, err = optional[string](input.FeedContent); err != nil {
		return result, err
	}
	for _, n := range []*int{result.PostsPerPage, result.FeedItems} {
		if n != nil && (*n < 1 || *n > content.MaxArchivePageSize) {
			return result, storage.ErrInvalid
		}
	}
	if result.FeedContent != nil && *result.FeedContent != "links" && *result.FeedContent != "excerpt" && *result.FeedContent != "full" {
		return result, storage.ErrInvalid
	}
	for i, entry := range input.Locales {
		if entry == nil || entry.Locale == "" {
			return result, ErrInput
		}
		next := storage.ReadingLocaleChange{Locale: entry.Locale}
		if len(entry.AddressCode) != 0 {
			if bytes.Equal(bytes.TrimSpace(entry.AddressCode), []byte("null")) {
				empty := ""
				next.AddressCode = &empty
			} else if next.AddressCode, err = optional[string](entry.AddressCode); err != nil {
				return result, err
			}
		}
		if len(entry.FormerAddressCodes) != 0 {
			if bytes.Equal(bytes.TrimSpace(entry.FormerAddressCodes), []byte("null")) {
				empty := []string{}
				next.FormerAddressCodes = &empty
			} else if next.FormerAddressCodes, err = optional[[]string](entry.FormerAddressCodes); err != nil {
				return result, err
			}
		}
		if next.ContentID, err = optional[uuid.UUID](entry.ContentID); err != nil {
			return result, err
		}
		if next.ContentID != nil && *next.ContentID == uuid.Nil {
			return result, ErrInput
		}
		if len(entry.PostsPageID) != 0 {
			next.SetPostsPage = true
			if !bytes.Equal(bytes.TrimSpace(entry.PostsPageID), []byte("null")) {
				if next.PostsPageID, err = optional[uuid.UUID](entry.PostsPageID); err != nil {
					return result, err
				}
				if next.PostsPageID == nil || *next.PostsPageID == uuid.Nil {
					return result, ErrInput
				}
			}
		}
		if next.SiteTitle, err = optional[string](entry.SiteTitle); err != nil {
			return result, err
		}
		if next.Tagline, err = optional[string](entry.Tagline); err != nil {
			return result, err
		}
		result.Locales[i] = next
	}
	return result, nil
}
