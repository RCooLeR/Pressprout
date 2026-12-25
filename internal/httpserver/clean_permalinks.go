package httpserver

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/seo"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type permalinkBasesReader interface {
	ReadPermalinkBases(context.Context, uuid.UUID) (storage.PermalinkBases, error)
}

func readPermalinkBases(ctx context.Context, source any, siteID uuid.UUID) storage.PermalinkBases {
	reader, ok := source.(permalinkBasesReader)
	if !ok || reader == nil || siteID == uuid.Nil {
		off := false
		return storage.PermalinkBases{TrailingSlash: &off}
	}
	bases, err := reader.ReadPermalinkBases(ctx, siteID)
	if err != nil {
		off := false
		return storage.PermalinkBases{TrailingSlash: &off}
	}
	return bases
}

func cleanTermURL(origin url.URL, policy address.Policy, bases storage.PermalinkBases, locale, kind, slug string) string {
	base := ""
	switch kind {
	case "category":
		base = bases.CategoryBase
	case "tag":
		base = bases.TagBase
	}
	if base == "" {
		if link, ok := seo.AbsoluteURL(origin, content.TaxonomyArchivePath(locale, kind, slug)); ok {
			return link.String()
		}
		return ""
	}
	return languageURL(origin, policy, locale, "/"+base+"/"+slug)
}

func cleanSearchURL(origin url.URL, policy address.Policy, bases storage.PermalinkBases, locale string) string {
	if bases.SearchBase == "" {
		return collectionURL(origin, locale, "search")
	}
	return languageURL(origin, policy, locale, "/"+bases.SearchBase)
}

func cleanFeedURL(origin url.URL, policy address.Policy, bases storage.PermalinkBases, locale, kind string) string {
	if bases.FeedBase == "" {
		return collectionURL(origin, locale, kind)
	}
	ext := strings.TrimPrefix(kind, "feed.")
	if ext == kind || (ext != "rss" && ext != "atom") {
		return collectionURL(origin, locale, kind)
	}
	return languageURL(origin, policy, locale, "/"+bases.FeedBase+"."+ext)
}

func escapedBase(base string) string {
	return (&url.URL{Path: base}).EscapedPath()
}

// serveCleanPermalink resolves configurable clean public URLs for categories,
// tags, site search, and RSS/Atom feeds after exact article lookup and typed
// archive slugs. Any published article at the same path always takes priority.
func (h *publicHandler) serveCleanPermalink(w http.ResponseWriter, r *http.Request, requestPath, lookupPath string) bool {
	ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
	defer cancel()
	bases := readPermalinkBases(ctx, h.lookup, h.siteID)
	if bases.CategoryBase == "" && bases.TagBase == "" && bases.SearchBase == "" && bases.FeedBase == "" {
		return false
	}
	layout, err := h.languages(ctx)
	if err != nil {
		publicReadError(w, r, err)
		return true
	}
	policy := layout.AddressPolicy(bases.UseTrailingSlash())
	resolved, valid := policy.ResolveRequest(requestPath)
	if !valid || resolved.Platform {
		return false
	}
	locale := resolved.Locale
	inside := resolved.InsidePath
	var trimmed string
	if locale != "" && locale != policy.DefaultLocale {
		trimmed = strings.TrimPrefix(strings.TrimPrefix(inside, "/"+locale), "/")
	} else {
		trimmed = strings.TrimPrefix(inside, "/")
	}
	if trimmed == "" {
		return false
	}
	if bases.SearchBase != "" && trimmed == bases.SearchBase {
		if h.search == nil {
			return false
		}
		targetStr := cleanSearchURL(h.origin, policy, bases, locale)
		if targetURL, err := url.Parse(targetStr); err == nil && targetURL.EscapedPath() != requestPath {
			redirectToArchive(w, r, targetStr)
			return true
		}
		return h.serveSearchWithAction(ctx, w, r, locale, targetStr)
	}
	if feed := bases.FeedBase; feed != "" {
		if trimmed == feed+".rss" || trimmed == feed {
			targetStr := cleanFeedURL(h.origin, policy, bases, locale, "feed.rss")
			if targetURL, err := url.Parse(targetStr); err == nil && trimmed == feed+".rss" && targetURL.EscapedPath() != requestPath {
				redirectToArchive(w, r, targetStr)
				return true
			}
			h.serveArticleFeed(w, r, locale, "feed.rss")
			return true
		}
		if trimmed == feed+".atom" {
			targetStr := cleanFeedURL(h.origin, policy, bases, locale, "feed.atom")
			if targetURL, err := url.Parse(targetStr); err == nil && targetURL.EscapedPath() != requestPath {
				redirectToArchive(w, r, targetStr)
				return true
			}
			h.serveSyndication(w, r, locale, "feed.atom", targetStr, nil)
			return true
		}
	}
	if bases.CategoryBase != "" {
		if slug, ok := strings.CutPrefix(trimmed, bases.CategoryBase+"/"); ok && slug != "" && !strings.Contains(slug, "/") {
			return h.serveCleanTerm(ctx, w, r, policy, bases, locale, "category", slug, requestPath)
		}
	}
	if bases.TagBase != "" {
		if slug, ok := strings.CutPrefix(trimmed, bases.TagBase+"/"); ok && slug != "" && !strings.Contains(slug, "/") {
			return h.serveCleanTerm(ctx, w, r, policy, bases, locale, "tag", slug, requestPath)
		}
	}
	return false
}

func (h *publicHandler) serveCleanTerm(ctx context.Context, w http.ResponseWriter, r *http.Request, policy address.Policy,
	bases storage.PermalinkBases, locale, kind, rawSlug, rawPath string) bool {
	reader, ok := h.lookup.(taxonomyReader)
	if !ok {
		return false
	}
	pageQuery, _ := campaignQuery(r.URL.RawQuery)
	after, valid := readArchiveCursor(pageQuery, true)
	if !valid || r.URL.ForceQuery {
		publicError(w, r, http.StatusBadRequest)
		return true
	}
	size, profile, err := hostArchivePresentation(ctx, h.lookup, h.siteID, h.hostID, locale)
	if err != nil {
		publicReadError(w, r, err)
		return true
	}
	archive, err := reader.PublicTaxonomyPage(ctx, storage.ArchiveQuery{
		SiteID: h.siteID, HostID: h.hostID, Locale: locale, Limit: size + 1, After: after,
	}, kind, rawSlug)
	if errors.Is(err, storage.ErrInvalid) {
		return false
	}
	if errors.Is(err, storage.ErrNotFound) {
		h.captureNotFound(r, rawPath)
		writeNotFound(ctx, w, r, h.theme, locale)
		return true
	}
	if err != nil {
		publicReadError(w, r, err)
		return true
	}
	term, items := archive.Term, archive.Items
	canonicalStr := cleanTermURL(h.origin, policy, bases, term.Locale, term.Kind, term.Slug)
	canonical, err := url.Parse(canonicalStr)
	if err != nil || canonicalStr == "" {
		publicError(w, r, http.StatusServiceUnavailable)
		return true
	}
	if canonical.EscapedPath() != rawPath {
		canonical.RawQuery = r.URL.RawQuery
		w.Header().Set("Location", canonical.String())
		w.WriteHeader(http.StatusPermanentRedirect)
		return true
	}
	page := rendering.ArchivePage{Modules: builtinmodules.FromContext(ctx),
		Locale: term.Locale, Title: term.Label, CanonicalURL: canonical.String(),
		SiteTitle: profile.SiteTitle, Tagline: profile.Tagline, SiteURL: siteURL(h.origin),
		Taxonomy: term.Kind, TermSlug: term.Slug, TermDescription: term.Description, NextLabel: publicText(locale, "Older articles"),
		EmptyLabel: publicText(locale, "No published articles yet."), TranslationsLabel: publicText(locale, "Languages"),
	}
	if after == nil && len(archive.Translations) > 1 {
		page.Translations = make([]rendering.ArchiveTranslation, 0, len(archive.Translations))
		for _, localized := range archive.Translations {
			u := cleanTermURL(h.origin, policy, bases, localized.Locale, localized.Kind, localized.Slug)
			if u == "" {
				continue
			}
			page.Translations = append(page.Translations, rendering.ArchiveTranslation{
				Locale: localized.Locale, Label: localized.Label, URL: u,
			})
		}
	}
	if len(items) > size {
		items = items[:size]
		page.Next = canonical.String() + "?after=" + encodeArchiveCursor(items[len(items)-1])
	}
	page.Items = archiveItemsWithPolicy(h.origin, policy, items)
	if h.search != nil {
		page.SearchURL = cleanSearchURL(h.origin, policy, bases, page.Locale)
		page.SearchLabel = searchLabels(page.Locale).Title
	}
	if writeArchive(ctx, w, r, h.theme, h.navigation, page, pageQuery) {
		countListing(h.analytics, r, h.siteID, h.hostID, h.origin.Hostname(), storage.ListingTerm, term.ID.String(), term.Locale)
	}
	return true
}
