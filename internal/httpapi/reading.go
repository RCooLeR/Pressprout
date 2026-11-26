package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

// Allow 32 profiles at their limits even when supplementary Unicode characters
// are encoded as JSON surrogate pairs, along with locale and page assignments.
const readingSettingsBodyLimit = 192 << 10

func (a *API) reading(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "Reading settings require a site-wide operator grant.")
		return
	}
	ctx := r.Context()
	var settings storage.ReadingSettings
	var err error
	if r.Method == http.MethodPut {
		expected, ok := requiredVersion(w, r, 0, "reading settings")
		if !ok {
			return
		}
		current, readErr := a.store.ReadingSettings(ctx, a.siteID, a.hostID)
		if readErr != nil {
			failure(w, readErr)
			return
		}
		if current.Version != expected {
			readingConflict(w, &current)
			return
		}
		input, ok := decodeReadingSettings(w, r, current)
		if !ok {
			return
		}
		settings, err = a.store.SetReadingSettings(ctx, a.siteID, a.hostID, expected, input)
		if errors.Is(err, storage.ErrConflict) {
			latest, readErr := a.store.ReadingSettings(ctx, a.siteID, a.hostID)
			if readErr != nil {
				readingConflict(w, nil)
			} else {
				readingConflict(w, &latest)
			}
			return
		}
	} else {
		settings, err = a.store.ReadingSettings(ctx, a.siteID, a.hostID)
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(settings.Version))
	writeJSON(w, http.StatusOK, settings)
}

func readingConflict(w http.ResponseWriter, current *storage.ReadingSettings) {
	if current != nil {
		w.Header().Set("ETag", versionTag(current.Version))
	}
	problem(w, http.StatusConflict, "stale", "Reading settings have changed. Reload them before saving again.")
}

func decodeReadingSettings(w http.ResponseWriter, r *http.Request, current storage.ReadingSettings) (storage.ReadingSettings, bool) {
	var input struct {
		DefaultLocale string          `json:"default_locale"`
		PostsPerPage  json.RawMessage `json:"posts_per_page"`
		FeedItems     json.RawMessage `json:"feed_items"`
		FeedContent   json.RawMessage `json:"feed_content"`
		Locales       []*struct {
			Locale      string          `json:"locale"`
			ContentID   json.RawMessage `json:"content_id"`
			PostsPageID json.RawMessage `json:"posts_page_id"`
			SiteTitle   json.RawMessage `json:"site_title"`
			Tagline     json.RawMessage `json:"tagline"`
		} `json:"locales"`
	}
	if !decode(w, r, &input, readingSettingsBodyLimit) {
		return storage.ReadingSettings{}, false
	}
	if input.DefaultLocale == "" || input.Locales == nil {
		problem(w, http.StatusBadRequest, "json", "Supply default_locale and a locales array.")
		return storage.ReadingSettings{}, false
	}
	settings := storage.ReadingSettings{DefaultLocale: input.DefaultLocale, FeedContent: current.FeedContent,
		Locales: make([]storage.HomepageLocale, len(input.Locales))}
	var ok bool
	settings.PostsPerPage, ok = readingPageSize(w, input.PostsPerPage, current.PostsPerPage, "posts_per_page")
	if !ok {
		return storage.ReadingSettings{}, false
	}
	settings.FeedItems, ok = readingPageSize(w, input.FeedItems, current.FeedItems, "feed_items")
	if !ok {
		return storage.ReadingSettings{}, false
	}
	if len(input.FeedContent) != 0 {
		var mode *string
		if err := json.Unmarshal(input.FeedContent, &mode); err != nil || mode == nil {
			problem(w, http.StatusBadRequest, "json", "A supplied feed_content must be a string.")
			return storage.ReadingSettings{}, false
		}
		switch *mode {
		case "links", "excerpt", "full":
			settings.FeedContent = *mode
		default:
			failure(w, storage.ErrInvalid)
			return storage.ReadingSettings{}, false
		}
	}
	prior := make(map[string]storage.HomepageLocale, len(current.Locales))
	for _, entry := range current.Locales {
		prior[entry.Locale] = entry
	}
	for i, locale := range input.Locales {
		if locale == nil || locale.Locale == "" {
			problem(w, http.StatusBadRequest, "json", "Each locale entry must specify a locale.")
			return storage.ReadingSettings{}, false
		}
		previous := prior[locale.Locale]
		entry := storage.HomepageLocale{Locale: locale.Locale}
		entry.SiteTitle, ok = readingProfileText(w, locale.SiteTitle, previous.SiteTitle, "site_title")
		if !ok {
			return storage.ReadingSettings{}, false
		}
		entry.Tagline, ok = readingProfileText(w, locale.Tagline, previous.Tagline, "tagline")
		if !ok {
			return storage.ReadingSettings{}, false
		}
		if len(locale.ContentID) != 0 {
			var id uuid.UUID
			if err := json.Unmarshal(locale.ContentID, &id); err != nil || id == uuid.Nil {
				problem(w, http.StatusBadRequest, "json", "A supplied content_id must be a nonzero UUID.")
				return storage.ReadingSettings{}, false
			}
			entry.ContentID = &id
		}
		if len(locale.PostsPageID) == 0 {
			entry.PostsPageID = previous.PostsPageID
		} else if string(locale.PostsPageID) != "null" {
			var id uuid.UUID
			if err := json.Unmarshal(locale.PostsPageID, &id); err != nil || id == uuid.Nil {
				problem(w, http.StatusBadRequest, "json", "A supplied posts_page_id must be null or a nonzero UUID.")
				return storage.ReadingSettings{}, false
			}
			entry.PostsPageID = &id
		}
		settings.Locales[i] = entry
	}
	return settings, true
}

func readingProfileText(w http.ResponseWriter, value json.RawMessage, fallback, field string) (string, bool) {
	if len(value) == 0 {
		return fallback, true
	}
	var input *string
	if err := json.Unmarshal(value, &input); err != nil || input == nil {
		problem(w, http.StatusBadRequest, "json", "A supplied "+field+" must be a string.")
		return "", false
	}
	return *input, true
}

func readingPageSize(w http.ResponseWriter, value json.RawMessage, fallback int, field string) (int, bool) {
	if len(value) == 0 {
		return fallback, true
	}
	var size *int
	if err := json.Unmarshal(value, &size); err != nil || size == nil {
		problem(w, http.StatusBadRequest, "json", "A supplied "+field+" must be an integer.")
		return 0, false
	}
	if *size < 1 || *size > 100 {
		failure(w, storage.ErrInvalid)
		return 0, false
	}
	return *size, true
}

type readingTarget struct {
	ContentID uuid.UUID `json:"content_id"`
	Title     string    `json:"title"`
	Path      string    `json:"path"`
}

// Reuse the canonical public destination lookup. Return only published
// identity and labels, including for a current selection outside the page.
func (a *API) readingTargets(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "Reading settings require a site-wide operator grant.")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		problem(w, http.StatusBadRequest, "query", "Invalid query encoding.")
		return
	}
	for key, values := range query {
		if len(values) != 1 || (values[0] == "" && key != "q") ||
			(key != "locale" && key != "q" && key != "after" && key != "limit" && key != "content_id" && key != "kind") {
			problem(w, http.StatusBadRequest, "query", "Invalid reading target query.")
			return
		}
	}
	locale, err := storage.CanonicalLocale(query.Get("locale"))
	if err != nil || locale != query.Get("locale") {
		problem(w, http.StatusBadRequest, "locale", "Supply a canonical locale.")
		return
	}
	filter := storage.EditorialScope{SiteID: a.siteID, Locale: locale}
	if query.Has("kind") {
		if query.Get("kind") != "posts-page" {
			problem(w, http.StatusBadRequest, "query", "The reading target kind must be posts-page.")
			return
		}
		filter.TypeNamespace, filter.TypeKey = "core", "page"
	}
	if query.Has("content_id") {
		id, err := uuid.Parse(query.Get("content_id"))
		if err != nil || id == uuid.Nil || query.Has("q") || query.Has("after") {
			problem(w, http.StatusBadRequest, "query", "Use content_id without a search query or page cursor.")
			return
		}
		filter.ContentID = id
	}
	after, limit, ok := pageParams(w, query)
	if !ok {
		return
	}
	items, err := a.store.ArticleRedirectDestinations(r.Context(), filter, a.hostID, after, limit+1, query.Get("q"))
	if err != nil {
		failure(w, err)
		return
	}
	targets := make([]readingTarget, 0, len(items))
	for _, item := range items {
		if item.Path != nil {
			targets = append(targets, readingTarget{item.ContentID, item.Title, *item.Path})
		}
	}
	writeUUIDPage(w, targets, limit, func(item readingTarget) uuid.UUID { return item.ContentID })
}
