package httpserver

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"pressprout/internal/content"
	"pressprout/internal/rendering"
	"pressprout/internal/seo"
	"pressprout/internal/storage"
)

// TaxonomyPrefix reserves localized term archives outside article routes.
const TaxonomyPrefix = content.TaxonomyPrefix

type taxonomyReader interface {
	PublicTaxonomyPage(context.Context, storage.ArchiveQuery, string, string) (storage.TaxonomyArchivePage, error)
}

// NewTaxonomy serves canonical archives of currently published term members.
func NewTaxonomy(site, host uuid.UUID, origin string, store *storage.Store) (http.Handler, error) {
	if store == nil {
		return nil, storage.ErrInvalid
	}
	return newTaxonomy(site, host, origin, store)
}

func newTaxonomy(site, host uuid.UUID, origin string, reader taxonomyReader) (http.Handler, error) {
	current, err := defaultCurrentTheme()
	if err != nil {
		return nil, err
	}
	return newTaxonomyWithThemes(site, host, origin, reader, current)
}

// NewTaxonomyWithThemes resolves the active immutable theme before rendering a term archive.
func NewTaxonomyWithThemes(site, host uuid.UUID, origin string, store *storage.Store, current func(context.Context) (*rendering.Renderer, error)) (http.Handler, error) {
	if store == nil {
		return nil, storage.ErrInvalid
	}
	return newTaxonomyWithThemes(site, host, origin, store, current)
}

func newTaxonomyWithThemes(site, host uuid.UUID, origin string, reader taxonomyReader, current currentTheme) (http.Handler, error) {
	if site == uuid.Nil || host == uuid.Nil || reader == nil || current == nil {
		return nil, storage.ErrInvalid
	}
	base, err := ParseOrigin(origin)
	if err != nil {
		return nil, err
	}
	h := &taxonomyHandler{site: site, host: host, base: base, reader: reader, theme: current}
	menus, _ := reader.(navigationReader)
	h.navigation = hostNavigation{site, host, menus}
	return AtOrigin(base, h, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		publicError(w, r, http.StatusNotFound)
	})), nil
}

type taxonomyHandler struct {
	site, host uuid.UUID
	base       *url.URL
	reader     taxonomyReader
	theme      currentTheme
	navigation hostNavigation
}

func (h *taxonomyHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		publicError(w, r, http.StatusMethodNotAllowed)
		return
	}
	rawPath := r.URL.EscapedPath()
	tail, found := strings.CutPrefix(rawPath, TaxonomyPrefix)
	segments := strings.Split(strings.TrimSuffix(tail, "/"), "/")
	if !found || len(segments) != 3 {
		publicError(w, r, http.StatusNotFound)
		return
	}
	locale, err := storage.CanonicalLocale(segments[0])
	if err != nil || locale != segments[0] || (segments[1] != "category" && segments[1] != "tag") {
		publicError(w, r, http.StatusNotFound)
		return
	}
	pageQuery, _ := campaignQuery(r.URL.RawQuery)
	after, valid := readArchiveCursor(pageQuery, true)
	if !valid || r.URL.ForceQuery {
		publicError(w, r, http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
	defer cancel()
	size, profile, err := hostArchivePresentation(ctx, h.reader, h.site, h.host, locale)
	if err != nil {
		publicReadError(w, r, err)
		return
	}
	archive, err := h.reader.PublicTaxonomyPage(ctx, storage.ArchiveQuery{SiteID: h.site, HostID: h.host, Locale: locale,
		Limit: size + 1, After: after}, segments[1], segments[2])
	if errors.Is(err, storage.ErrInvalid) {
		publicError(w, r, http.StatusNotFound)
		return
	}
	if errors.Is(err, storage.ErrNotFound) {
		writeNotFound(ctx, w, r, h.theme, locale)
		return
	}
	if err != nil {
		publicReadError(w, r, err)
		return
	}
	term, items := archive.Term, archive.Items
	canonical, ok := seo.AbsoluteURL(*h.base, content.TaxonomyArchivePath(term.Locale, term.Kind, term.Slug))
	if !ok {
		publicError(w, r, http.StatusServiceUnavailable)
		return
	}
	if canonical.EscapedPath() != rawPath {
		canonical.RawQuery = r.URL.RawQuery
		w.Header().Set("Location", canonical.String())
		w.WriteHeader(http.StatusPermanentRedirect)
		return
	}
	page := rendering.ArchivePage{Locale: term.Locale, Title: term.Label, CanonicalURL: canonical.String(),
		SiteTitle: profile.SiteTitle, Tagline: profile.Tagline, SiteURL: siteURL(*h.base),
		Taxonomy: term.Kind, TermSlug: term.Slug, NextLabel: "Older articles", EmptyLabel: "No published articles yet.", TranslationsLabel: "Languages"}
	if locale == "uk" || strings.HasPrefix(locale, "uk-") {
		page.NextLabel = "Попередні статті"
		page.EmptyLabel = "Опублікованих статей поки немає."
		page.TranslationsLabel = "Мови"
	}
	// A publication cursor belongs to its own language's chronology. Only
	// first pages form reciprocal translation sets across localized archives.
	if after == nil && len(archive.Translations) > 1 {
		page.Translations = make([]rendering.ArchiveTranslation, 0, len(archive.Translations))
		for _, localized := range archive.Translations {
			link, ok := seo.AbsoluteURL(*h.base, content.TaxonomyArchivePath(localized.Locale, localized.Kind, localized.Slug))
			if !ok {
				publicError(w, r, http.StatusServiceUnavailable)
				return
			}
			page.Translations = append(page.Translations, rendering.ArchiveTranslation{
				Locale: localized.Locale, Label: localized.Label, URL: link.String(),
			})
		}
	}
	if len(items) > size {
		items = items[:size]
		page.Next = canonical.String() + "?after=" + encodeArchiveCursor(items[len(items)-1])
	}
	page.Items = archiveItems(*h.base, items)
	if _, ok := h.reader.(searchReader); ok {
		archiveSearchLink(&page, *h.base)
	}
	writeArchive(ctx, w, r, h.theme, h.navigation, page, pageQuery)
}
