package httpserver

import (
	"cmp"
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/seo"
	"github.com/RCooLeR/Pressprout/internal/storage"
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
	if err == nil && (size < 1 || size > content.MaxArchivePageSize) {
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
func (h *publicHandler) servePostsPage(w http.ResponseWriter, r *http.Request, requestPath, lookupPath string, expected uuid.UUID) {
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
	result, err := reader.ReadPostsPage(ctx, h.siteID, h.hostID, lookupPath, after)
	if errors.Is(err, storage.ErrNotFound) || (err == nil && result.Page.ContentID != expected) {
		publicError(w, r, http.StatusNotFound)
		return
	}
	if err != nil {
		publicReadError(w, r, err)
		return
	}
	policy, err := h.addressPolicy(ctx)
	if err != nil {
		publicReadError(w, r, err)
		return
	}
	canonical, ok := policy.PublicURL(h.origin, result.Page.Path)
	if !ok || canonical.EscapedPath() != requestPath || result.PostsPerPage < 1 || result.PostsPerPage > content.MaxArchivePageSize {
		publicError(w, r, http.StatusServiceUnavailable)
		return
	}
	override := seo.Resolve(seo.Page{Title: result.Page.Title, TypeKey: "page", SiteTitle: result.SiteTitle, Settings: result.SEOSettings, Override: result.SEO})
	preferred, err := h.canonicalOverride(ctx, override.CanonicalContentID)
	if err != nil {
		publicReadError(w, r, err)
		return
	}
	override.NoIndex = override.NoIndex || result.NoIndex
	if err := h.archiveMetadata(ctx, result.Page, cmp.Or(preferred, archiveCanonicalURL(canonical.String(), pageQuery)), &override); err != nil {
		publicReadError(w, r, err)
		return
	}
	page := rendering.ArchivePage{Modules: builtinmodules.FromContext(r.Context()),
		Locale: result.Page.Locale, Title: result.Page.Title, CanonicalURL: canonical.String(),
		SEOTitle: override.Title, Description: override.Description, Sharing: &override, SEOCanonical: preferred,
		SiteTitle: result.SiteTitle, Tagline: result.Tagline, SiteURL: siteURL(h.origin),
		Namespace: "core", TypeKey: "post", NoIndex: override.NoIndex, Robots: seo.PublicRobots(override),
		NextLabel: publicText(result.Page.Locale, "Older posts"), EmptyLabel: publicText(result.Page.Locale, "No published posts yet."),
	}
	rows := result.Items
	if len(rows) > result.PostsPerPage {
		rows = rows[:result.PostsPerPage]
		page.Next = page.CanonicalURL + "?after=" + encodeArchiveCursorWithOrder(rows[len(rows)-1], true)
	}
	page.Items = h.publicArchiveItems(ctx, rows)
	if h.search != nil {
		archiveSearchLinkWithPolicy(&page, h.origin, policy)
	}
	if writeArchive(ctx, w, r, h.theme, h.navigation, page, pageQuery) {
		h.countListing(r, storage.ListingPosts, result.Page.ContentID.String(), result.Page.Locale)
	}
}
