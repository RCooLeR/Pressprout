package httpserver

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"pressprout/internal/rendering"
	"pressprout/internal/seo"
	"pressprout/internal/storage"
)

type archiveSizeReader interface {
	ArchivePageSize(context.Context, uuid.UUID, uuid.UUID) (int, error)
}

type archivePresentationReader interface {
	ArchivePresentation(context.Context, uuid.UUID, uuid.UUID, string) (int, storage.SiteProfile, error)
}

func hostArchivePresentation(ctx context.Context, source any, site, host uuid.UUID, locale string) (int, storage.SiteProfile, error) {
	size := archivePageSize
	var profile storage.SiteProfile
	var err error
	if settings, ok := source.(archivePresentationReader); ok {
		size, profile, err = settings.ArchivePresentation(ctx, site, host, locale)
	} else if settings, ok := source.(archiveSizeReader); ok {
		size, err = settings.ArchivePageSize(ctx, site, host)
	}
	if err == nil && (size < 1 || size > 100) {
		err = errors.New("archive reader returned an invalid page size")
	}
	return size, profile, err
}

type postsPageReader interface {
	ReadPostsPage(context.Context, uuid.UUID, uuid.UUID, string, *storage.ArchiveCursor) (storage.PostsPage, error)
}

// ReadHTTPArticleRender skips the assigned Page's body and article-only
// dependencies. Other consumers can still request its full published snapshot.
type httpArticleReader interface {
	ReadHTTPArticleRender(context.Context, uuid.UUID, uuid.UUID, string, bool, storage.NavigationSelector) (storage.PublicRenderGate, storage.PublicPage, error)
}

// The route gate has already resolved aliases and checked visibility. Recheck
// the Page identity alongside the list so a concurrent route move cannot
// expose another Page under a diagnostic probe for the original one.
func (h *publicHandler) servePostsPage(w http.ResponseWriter, r *http.Request, path string, expected uuid.UUID) {
	pageQuery, _ := campaignQuery(r.URL.RawQuery)
	after, ok := readArchiveCursorWithOrder(pageQuery, true, true)
	if !ok || r.URL.ForceQuery {
		publicError(w, r, http.StatusBadRequest)
		return
	}
	reader, ok := h.lookup.(postsPageReader)
	if !ok {
		publicError(w, r, http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
	defer cancel()
	result, err := reader.ReadPostsPage(ctx, h.siteID, h.hostID, path, after)
	if errors.Is(err, storage.ErrNotFound) || (err == nil && result.Page.ContentID != expected) {
		publicError(w, r, http.StatusNotFound)
		return
	}
	if err != nil {
		publicReadError(w, r, err)
		return
	}
	canonical, ok := seo.AbsoluteURL(h.origin, result.Page.Path)
	if !ok || canonical.EscapedPath() != path || result.PostsPerPage < 1 || result.PostsPerPage > 100 {
		publicError(w, r, http.StatusServiceUnavailable)
		return
	}
	page := rendering.ArchivePage{
		Locale: result.Page.Locale, Title: result.Page.Title, CanonicalURL: canonical.String(),
		SEOTitle: result.SEO.Title, Description: result.SEO.Description,
		SiteTitle: result.SiteTitle, Tagline: result.Tagline, SiteURL: siteURL(h.origin),
		Namespace: "core", TypeKey: "post", NoIndex: result.NoIndex,
		NextLabel: "Older posts", EmptyLabel: "No published posts yet.",
	}
	if page.Locale == "uk" || strings.HasPrefix(page.Locale, "uk-") {
		page.NextLabel, page.EmptyLabel = "Попередні дописи", "Опублікованих дописів поки немає."
	}
	rows := result.Items
	if len(rows) > result.PostsPerPage {
		rows = rows[:result.PostsPerPage]
		page.Next = page.CanonicalURL + "?after=" + encodeArchiveCursorWithOrder(rows[len(rows)-1], true)
	}
	page.Items = archiveItems(h.origin, rows)
	if h.search != nil {
		archiveSearchLink(&page, h.origin)
	}
	if result.NoIndex {
		// Custom themes may omit .Head. Crawlers must still see the Page policy.
		w.Header().Set("X-Robots-Tag", "noindex, follow")
	}
	writeArchive(ctx, w, r, h.theme, h.navigation, page, pageQuery)
}
