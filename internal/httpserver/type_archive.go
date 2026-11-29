package httpserver

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"pressprout/internal/seo"
	"pressprout/internal/storage"
)

// typeArchiveResolver reads where a content type's archive lives: the default address under
// /_pressprout/, its own slug below the locale, or nowhere when the type has none.
type typeArchiveResolver interface {
	TypeArchive(context.Context, uuid.UUID, uuid.UUID) (storage.TypeArchive, error)
	TypeArchiveByKey(context.Context, uuid.UUID, string, string) (storage.TypeArchive, error)
	TypeArchiveBySlug(context.Context, uuid.UUID, string) (storage.TypeArchive, error)
}

// typeArchiveURL is the absolute address of a type's archive in locale, or "" when the type
// has no public archive.
func typeArchiveURL(origin url.URL, locale string, archive storage.TypeArchive) string {
	if !archive.Enabled {
		return ""
	}
	if archive.Slug == "" {
		return collectionURL(origin, locale, "archive/"+archive.Namespace+"/"+archive.Key)
	}
	link, ok := seo.AbsoluteURL(origin, (&url.URL{Path: "/" + locale + "/" + archive.Slug}).EscapedPath())
	if !ok {
		return ""
	}
	return link.String()
}

// redirectToArchive answers a former archive address with 308, keeping the page cursor.
func redirectToArchive(w http.ResponseWriter, r *http.Request, target string) {
	if target == "" {
		publicError(w, r, http.StatusServiceUnavailable)
		return
	}
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	w.Header().Set("Location", target)
	w.WriteHeader(http.StatusPermanentRedirect)
}

// serveSlugArchive answers /{locale}/{slug} when no article owns the path: the archive of
// the type that uses the slug now, or a redirect from a slug it used before.
func (h *publicHandler) serveSlugArchive(w http.ResponseWriter, r *http.Request, path string) bool {
	resolver, ok := h.collections.(typeArchiveResolver)
	typedReader, typed := h.collections.(typedCollectionReader)
	if !ok || !typed {
		return false
	}
	locale, rest, found := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	if !found || rest == "" {
		return false
	}
	if canonical, err := storage.CanonicalLocale(locale); err != nil || canonical != locale {
		return false
	}
	slug, err := url.PathUnescape(strings.TrimSuffix(rest, "/"))
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
	defer cancel()
	archive, err := resolver.TypeArchiveBySlug(ctx, h.siteID, slug)
	switch {
	case errors.Is(err, storage.ErrNotFound):
		return false
	case err != nil:
		publicReadError(w, r, err)
		return true
	case !archive.Enabled:
		return false
	}
	target := typeArchiveURL(h.origin, locale, archive)
	if current, ok := seo.AbsoluteURL(h.origin, path); archive.Redirect || !ok || current.String() != target {
		redirectToArchive(w, r, target)
		return true
	}
	kind := "archive/" + archive.Namespace + "/" + archive.Key
	return h.serveArchive(ctx, w, r, locale, kind, true, true, archive.Namespace, archive.Key, typedReader, target)
}
