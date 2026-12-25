package httpserver

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/i18n"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func searchItems(origin url.URL, items []storage.PublishedItem, readerLocale string, showLanguage bool) []rendering.SearchItem {
	return searchItemsWithPolicy(origin, englishOnly.AddressPolicy(false), items, readerLocale, showLanguage)
}

func searchItemsWithPolicy(origin url.URL, policy address.Policy, items []storage.PublishedItem, readerLocale string, showLanguage bool) []rendering.SearchItem {
	results := make([]rendering.SearchItem, 0, len(items))
	for _, item := range items {
		cards := archiveItemsWithPolicy(origin, policy, []storage.PublishedItem{item})
		if len(cards) == 0 {
			continue
		}
		result := rendering.SearchItem{ArchiveItem: cards[0]}
		if showLanguage {
			result.Locale = item.Locale
			result.LanguageLabel = item.Locale
			page, err1 := language.Parse(readerLocale)
			edition, err2 := language.Parse(item.Locale)
			if err1 == nil && err2 == nil {
				result.LanguageLabel = display.Tags(page).Name(edition)
			}
		}
		results = append(results, result)
	}
	return results
}

func (h *publicHandler) serveLanguageSearch(ctx context.Context, w http.ResponseWriter, r *http.Request, page rendering.SearchPage, query searchRequest, reader languageSearchReader) bool {
	q := storage.ArchiveQuery{SiteID: h.siteID, HostID: h.hostID, Locale: page.Locale, Limit: query.limit}
	if _, err := reader.SearchLanguageLocales(ctx, q); err != nil {
		publicReadError(w, r, err)
		return true
	}
	// Like ranked single-language search, HEAD never invokes a model or query.
	if r.Method == http.MethodHead {
		h.writeSearch(ctx, w, r, page, http.StatusOK)
		return true
	}
	var items []storage.SearchEdition
	var ranked, partial bool
	var err error
	if service, ok := h.hybridSearch.(hybridLanguageSearch); page.Hybrid && ok {
		items, ranked, partial, err = service.SearchLanguages(ctx, q, query.text)
	} else {
		items, err = reader.SearchPublishedLanguages(ctx, q, query.text)
	}
	if err != nil {
		if errors.Is(err, storage.ErrInvalid) {
			page.ErrorLabel = searchInputError(page.Locale)
			h.writeSearch(ctx, w, r, page, http.StatusBadRequest)
		} else {
			publicReadError(w, r, err)
		}
		return true
	}
	if query.hybrid && !ranked {
		page.HybridFallback = searchFallbackLabel(page.Locale)
	}
	if partial {
		page.PartialLanguagesLabel = publicText(page.Locale, "Some language indexes are not ready. Keyword matches are still included.")
	}
	page.HybridSummary = i18n.Public.Format(page.Locale, "public", "This search shows up to {count} results.", map[string]string{"count": strconv.Itoa(query.limit)})
	publicItems := make([]storage.PublishedItem, len(items))
	for n, item := range items {
		publicItems[n] = item.PublishedItem
	}
	page.Items = searchItemsWithPolicy(h.origin, h.addressPolicyOrDefault(ctx), publicItems, page.Locale, true)
	// This link returns to the ordinary paginated keyword view of the reader's edition.
	page.AlternateURL = searchResultsURL(page.Action, query.text, query.limit, "", false)
	page.AlternateLocale = page.Locale
	page.AlternateLabel = publicText(page.Locale, "Search this language only")
	h.countSearch(r, page.Locale, query.text, len(items) == 0)
	h.writeSearch(ctx, w, r, page, http.StatusOK)
	return true
}
