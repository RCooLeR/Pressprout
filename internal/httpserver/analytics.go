package httpserver

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/analytics"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/quality"
)

// writeArticle writes an article page (200 or 304) and counts the view for the
// site's statistics. Desk diagnostics and the link checker are not counted;
// the recorder drops bots, prefetches and Do Not Track or GPC requests.
func (h *publicHandler) writeArticle(w http.ResponseWriter, r *http.Request, value representation, anonymous bool) {
	if value.aggregates != nil {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Del("ETag")
		w.Header().Del("Last-Modified")
		ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
		err := recheckPublicAggregateResponse(ctx, h.lookup, value.aggregates)
		cancel()
		if err != nil {
			publicReadError(w, r, err)
			return
		}
		anonymous = false
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Del("ETag")
	}
	writePage(w, r, value, anonymous)
	if h.analytics != nil && !diagnostics.IsDebug(r.Context()) && !quality.IsLinkProbe(r.Context()) {
		h.analytics.View(r, h.siteID, h.hostID, h.origin.Hostname(), value.contentID, value.language)
	}
}

// countListing counts a listing page answered with 200 or 304: a home page, an
// archive, the posts page or a type archive.
func (h *publicHandler) countListing(r *http.Request, kind, ref, locale string) {
	countListing(h.analytics, r, h.siteID, h.hostID, h.origin.Hostname(), kind, ref, locale)
}

func countListing(statistics *analytics.Recorder, r *http.Request, site, host uuid.UUID, ownHost, kind, ref, locale string) {
	if statistics != nil && !diagnostics.IsDebug(r.Context()) && !quality.IsLinkProbe(r.Context()) {
		statistics.Listing(r, site, host, ownHost, kind, ref, locale)
	}
}

// countSearch counts a first-page site search for the site's statistics.
func (h *publicHandler) countSearch(r *http.Request, locale, text string, empty bool) {
	if h.analytics != nil && !diagnostics.IsDebug(r.Context()) && !quality.IsLinkProbe(r.Context()) {
		h.analytics.Search(r, h.siteID, h.hostID, locale, text, empty)
	}
}
