package httpserver

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/i18n"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const maxSearchPageSize = 50

type searchReader interface {
	SearchPublishedPage(context.Context, storage.ArchiveQuery, string, bool) ([]storage.PublishedItem, bool, error)
}

type searchProfileReader interface {
	PublicSiteProfile(context.Context, uuid.UUID, uuid.UUID, string) (storage.SiteProfile, error)
}

// HybridSearch ranks a bounded set of public results without an archive cursor.
// The boolean reports whether the semantic index was successfully queried.
// Implementations return keyword results with false when the provider is unavailable.
type HybridSearch interface {
	SearchHybrid(context.Context, storage.ArchiveQuery, string) ([]storage.PublishedItem, bool, error)
}

type languageSearchReader interface {
	SearchLanguageLocales(context.Context, storage.ArchiveQuery) ([]string, error)
	SearchPublishedLanguages(context.Context, storage.ArchiveQuery, string) ([]storage.SearchEdition, error)
}

type hybridLanguageSearch interface {
	SearchLanguages(context.Context, storage.ArchiveQuery, string) ([]storage.SearchEdition, bool, bool, error)
}

// DefaultSearchPageSize also sets the candidate window for evaluating the
// public reader's first page. Hybrid ranking depends on the requested limit.
const DefaultSearchPageSize = archivePageSize

type searchRequest struct {
	text          string
	limit         int
	after         *storage.ArchiveCursor
	hybrid        bool
	allLanguages  bool
	subjectCursor bool
	textError     error
}

// Legacy cursors contain only base64url characters. A distinct search-only
// prefix keeps a subject match on its chosen stream across subsequent pages.
const subjectCursorPrefix = "s."

func parseSearchQuery(raw string) (searchRequest, bool) {
	return parseSearchQueryWithLimit(raw, maxSearchPageSize)
}

func parseSearchQueryWithLimit(raw string, maxPageSize int) (searchRequest, bool) {
	if maxPageSize < 1 {
		maxPageSize = maxSearchPageSize
	}
	query := searchRequest{limit: DefaultSearchPageSize}
	// A form character can occupy three UTF-8 bytes, each percent-encoded.
	if len(raw) > 9*storage.MaxSearchQueryBytes+128 {
		return query, false
	}
	for entry := range strings.SplitSeq(raw, "&") {
		if raw != "" && !strings.Contains(entry, "=") {
			return query, false
		}
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return query, false
	}
	if entries := values["q"]; len(entries) == 1 {
		value := entries[0]
		if !utf8.ValidString(value) || strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return query, false
		}
		query.text = value
		query.textError = storage.ValidateSearchQuery(value)
	}
	for key, entries := range values {
		if len(entries) != 1 {
			return query, false
		}
		value := entries[0]
		switch key {
		case "q":
			continue
		case "limit":
			limit, err := strconv.Atoi(value)
			if err != nil || limit < 1 || limit > maxPageSize || strconv.Itoa(limit) != value {
				return query, false
			}
			query.limit = limit
		case "after":
			value, query.subjectCursor = strings.CutPrefix(value, subjectCursorPrefix)
			after, ok := readArchiveCursor("after="+value, true)
			if !ok || after == nil {
				return query, false
			}
			query.after = after
		case "mode":
			if value != "hybrid" {
				return query, false
			}
			query.hybrid = true
		case "scope":
			if value != "all" {
				return query, false
			}
			query.allLanguages = true
		default:
			return query, false
		}
	}
	return query, query.textError == nil && (query.after == nil || !query.hybrid && !query.allLanguages && strings.TrimSpace(query.text) != "")
}

func searchLabels(locale string) rendering.SearchPage {
	return rendering.SearchPage{Locale: locale, Title: publicText(locale, "Search articles"), QueryLabel: publicText(locale, "Search terms"),
		SubmitLabel: publicText(locale, "Search"), ArchiveLabel: publicText(locale, "Browse published articles"),
		EmptyLabel: publicText(locale, "No articles match your search."), NextLabel: publicText(locale, "More results"),
		MaxQueryBytes: storage.MaxSearchQueryBytes, HybridLabel: publicText(locale, "Rank results by relevance"),
		KeywordLabel: publicText(locale, "Browse keyword results")}
}

func searchInputError(locale string) string {
	return publicText(locale, "Enter up to eight search words and check the page address.")
}

func searchFallbackLabel(locale string) string {
	return publicText(locale, "Keyword results are shown while ranked search is unavailable.")
}

// alternateSearchLabel names the other language's search in the page's language.
func alternateSearchLabel(locale, target string) string {
	name := target
	if page, err := language.Parse(locale); err == nil {
		if other, err := language.Parse(target); err == nil {
			if named := display.Tags(page).Name(other); named != "" {
				name = named
			}
		}
	}
	return i18n.Public.Format(locale, "public", "Search in {language}", map[string]string{"language": name})
}

func (h *publicHandler) serveSearch(ctx context.Context, w http.ResponseWriter, r *http.Request, path string) bool {
	tail, public := strings.CutPrefix(path, collectionPrefix)
	locale, kind, ok := strings.Cut(tail, "/")
	if !public || !ok || kind != "search" {
		return false
	}
	if canonical, err := storage.CanonicalLocale(locale); err == nil && canonical == locale {
		bases := readPermalinkBases(ctx, h.lookup, h.siteID)
		if bases.SearchBase != "" {
			if policy, err := h.addressPolicy(ctx); err == nil {
				redirectToArchive(w, r, cleanSearchURL(h.origin, policy, bases, locale))
				return true
			}
		}
	}
	policy := h.addressPolicyOrDefault(ctx)
	return h.serveSearchWithAction(ctx, w, r, locale, gardenCollectionURL(h.origin, policy, locale, kind))
}

func (h *publicHandler) serveSearchWithAction(ctx context.Context, w http.ResponseWriter, r *http.Request, locale, actionURL string) bool {
	w.Header().Set("X-Robots-Tag", "noindex")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if canonical, err := storage.CanonicalLocale(locale); err != nil || canonical != locale || h.search == nil {
		publicError(w, r, http.StatusNotFound)
		return true
	}
	page := searchLabels(locale)
	page.Modules = builtinmodules.FromContext(ctx)
	if reader, ok := h.search.(searchProfileReader); ok {
		profile, err := reader.PublicSiteProfile(ctx, h.siteID, h.hostID, locale)
		if err != nil {
			publicReadError(w, r, err)
			return true
		}
		page.SiteTitle, page.Tagline = profile.SiteTitle, profile.Tagline
	}
	policy := h.addressPolicyOrDefault(ctx)
	page.Action, page.Archive = actionURL, gardenCollectionURL(h.origin, policy, locale, "archive")
	page.HybridAvailable = h.hybridSearch != nil
	if policy, ok := h.hybridSearch.(interface {
		HybridEnabled(context.Context, uuid.UUID, uuid.UUID) (bool, error)
	}); ok {
		enabled, err := policy.HybridEnabled(ctx, h.siteID, h.hostID)
		page.HybridAvailable = err == nil && enabled
	}
	if !page.HybridAvailable {
		page.HybridLabel, page.KeywordLabel = "", ""
	}
	maxLimit := maxSearchPageSize
	if lr, ok := h.lookup.(interface{ Limits() storage.LimitsSettings }); ok {
		if n := lr.Limits().MaxPublicAPIPageSize; n > 0 {
			maxLimit = n
		}
	}
	query, ok := parseSearchQueryWithLimit(r.URL.RawQuery, maxLimit)
	page.Query = query.text
	page.AllLanguages = query.allLanguages
	languages, languageReader := h.search.(languageSearchReader)
	if languageReader {
		layout, err := h.languages(ctx)
		if err != nil {
			publicReadError(w, r, err)
			return true
		}
		page.AllLanguagesAvailable = layout.Includes(locale) && len(layout.Locales) > 1
		if page.AllLanguagesAvailable {
			page.AllLanguagesLabel = publicText(locale, "Include other site languages")
		}
	}
	page.Hybrid = query.hybrid && page.HybridAvailable
	if query.limit != DefaultSearchPageSize {
		page.Limit = query.limit
	}
	if !ok || r.URL.ForceQuery {
		page.ErrorLabel = searchInputError(locale)
		if query.textError == storage.ErrSearchPairs {
			page.ErrorLabel = publicText(locale, "Try a shorter phrase with fewer character pairs.")
		} else if len(query.text) > storage.MaxSearchQueryBytes {
			page.ErrorLabel = publicText(locale, "Shorten your search to 256 bytes or fewer.")
			runes := []rune(query.text)
			page.Query = string(runes[:min(len(runes), storage.MaxSearchQueryBytes)])
		}
		h.writeSearch(ctx, w, r, page, http.StatusBadRequest)
		return true
	}
	if query.allLanguages && !languageReader {
		publicError(w, r, http.StatusBadRequest)
		return true
	}
	page.Submitted = strings.TrimSpace(query.text) != ""
	// Bookmarked ranked URLs remain usable on hosts that disable the optional
	// service. Use the ordinary word-search cursor for subsequent pages.
	if page.Submitted && query.hybrid && !page.HybridAvailable {
		page.HybridFallback = searchFallbackLabel(locale)
	}
	if page.Submitted && page.Hybrid {
		page.KeywordURL = searchResultsURL(page.Action, query.text, query.limit, "", false)
		if query.allLanguages {
			page.KeywordURL += "&scope=all"
		}
	}
	if query.allLanguages && page.Submitted {
		return h.serveLanguageSearch(ctx, w, r, page, query, languages)
	}
	// HEAD does not need ranked results or the work required to produce them.
	if page.Submitted && (!page.Hybrid || r.Method != http.MethodHead) {
		archive := storage.ArchiveQuery{SiteID: h.siteID, HostID: h.hostID, Locale: locale, Limit: query.limit, After: query.after}
		var items []storage.PublishedItem
		var err error
		var ranked, subject bool
		if page.Hybrid {
			items, ranked, err = h.hybridSearch.SearchHybrid(ctx, archive, query.text)
		} else {
			archive.Limit++ // Fetch one extra item to detect the next keyword page.
			items, subject, err = h.search.SearchPublishedPage(ctx, archive, query.text, query.subjectCursor)
		}
		if err != nil {
			if errors.Is(err, storage.ErrInvalid) {
				page.Submitted, page.ErrorLabel = false, searchInputError(locale)
				h.writeSearch(ctx, w, r, page, http.StatusBadRequest)
			} else {
				publicReadError(w, r, err)
			}
			return true
		}
		if page.Hybrid {
			if ranked {
				page.HybridSummary = i18n.Public.Format(locale, "public", "This search shows up to {count} results.",
					map[string]string{"count": strconv.Itoa(query.limit)})
			} else {
				page.HybridFallback = searchFallbackLabel(locale)
			}
		}
		if len(items) > query.limit {
			items = items[:query.limit]
			if !page.Hybrid {
				cursor := encodeArchiveCursor(items[len(items)-1])
				if subject {
					cursor = subjectCursorPrefix + cursor
				}
				page.Next = searchResultsURL(page.Action, query.text, query.limit, cursor, false)
			}
		}
		page.Items = searchItemsWithPolicy(h.origin, h.addressPolicyOrDefault(ctx), items, locale, false)
		if query.after == nil {
			h.countSearch(r, locale, query.text, len(items) == 0)
		}
		if fallback := h.activeSearchFallback(); r.Method == http.MethodGet && query.after == nil && len(items) == 0 &&
			fallback != "" && fallback != locale {
			page.AlternateLocale = fallback
			altAction := gardenCollectionURL(h.origin, policy, fallback, "search")
			bases := readPermalinkBases(ctx, h.lookup, h.siteID)
			if bases.SearchBase != "" {
				if p, err := h.addressPolicy(ctx); err == nil {
					altAction = cleanSearchURL(h.origin, p, bases, fallback)
				}
			}
			page.AlternateURL = searchResultsURL(altAction, query.text, query.limit, "", query.hybrid)
			page.AlternateLabel = alternateSearchLabel(locale, fallback)
		}
	}
	h.writeSearch(ctx, w, r, page, http.StatusOK)
	return true
}

func searchResultsURL(action, text string, limit int, after string, hybrid bool) string {
	values := url.Values{"q": {text}}
	if limit != DefaultSearchPageSize {
		values.Set("limit", strconv.Itoa(limit))
	}
	if after != "" {
		values.Set("after", after)
	}
	if hybrid {
		values.Set("mode", "hybrid")
	}
	return action + "?" + values.Encode()
}

func (h *publicHandler) writeSearch(ctx context.Context, w http.ResponseWriter, r *http.Request, page rendering.SearchPage, status int) {
	theme, err := h.theme(ctx)
	if err != nil || theme == nil {
		publicError(w, r, http.StatusServiceUnavailable)
		return
	}
	page.Navigation, err = h.navigation.links(ctx, page.Locale, theme.NavigationMenu(theme.SearchTemplateName()))
	if err == nil {
		page.Dates, err = h.navigation.dates(ctx)
	}
	if err != nil {
		publicReadError(w, r, err)
		return
	}
	var body bytes.Buffer
	if err := theme.RenderSearch(&body, withSearchConsent(page, h.consentSlot(consentEligibleRequest(r)))); err != nil {
		publicError(w, r, http.StatusInternalServerError)
		return
	}
	if status == http.StatusOK {
		addPublicAnnouncements(&body, r, page.Locale)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Language", page.Locale)
	if r.Method != http.MethodHead || !page.Hybrid && !page.AllLanguages {
		w.Header().Set("Content-Length", strconv.Itoa(body.Len()))
	}
	w.WriteHeader(status)
	if r.Method == http.MethodGet {
		w.Write(body.Bytes())
	}
}

func archiveSearchLink(page *rendering.ArchivePage, origin url.URL) {
	page.SearchURL = collectionURL(origin, page.Locale, "search")
	page.SearchLabel = searchLabels(page.Locale).Title
}

func archiveSearchLinkWithPolicy(page *rendering.ArchivePage, origin url.URL, policy address.Policy) {
	page.SearchURL = gardenCollectionURL(origin, policy, page.Locale, "search")
	page.SearchLabel = searchLabels(page.Locale).Title
}
