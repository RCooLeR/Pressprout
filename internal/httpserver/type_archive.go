package httpserver

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/seo"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// typeArchiveResolver reads where a content type's archive lives: the default address under
// /_pressprout/, its own slug below the locale, or nowhere when the type has none.
type typeArchiveResolver interface {
	TypeArchive(context.Context, uuid.UUID, uuid.UUID) (storage.TypeArchive, error)
	TypeArchiveByKey(context.Context, uuid.UUID, string, string) (storage.TypeArchive, error)
	TypeArchiveBySlug(context.Context, uuid.UUID, string) (storage.TypeArchive, error)
}

// typeArchiveURL is the absolute address of a type's archive in locale, or "" when the type
// has no public archive. A slug lives at /{slug} in the host's default language and at
// /{locale}/{slug} in the others.
func typeArchiveURL(origin url.URL, layout storage.LanguageLayout, locale string, archive storage.TypeArchive) string {
	if !archive.Enabled {
		return ""
	}
	if archive.Slug == "" {
		return collectionURL(origin, locale, "archive/"+archive.Namespace+"/"+archive.Key)
	}
	return languageURL(origin, layout, locale, "/"+archive.Slug)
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

// serveSlugArchive answers /{slug} in the host's default language and /{locale}/{slug} in
// another when no article owns the path: the archive of the type that uses the slug now, or a
// redirect from a slug it used before.
func (h *publicHandler) serveSlugArchive(w http.ResponseWriter, r *http.Request, path string) bool {
	resolver, ok := h.collections.(typeArchiveResolver)
	typedReader, typed := h.collections.(typedCollectionReader)
	if !ok || !typed {
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
	defer cancel()
	layout, err := h.languages(ctx)
	if err != nil {
		publicReadError(w, r, err)
		return true
	}
	locale, rest := layout.LocaleOf(path)
	slug, err := url.PathUnescape(strings.TrimSuffix(strings.TrimPrefix(rest, "/"), "/"))
	if err != nil || slug == "" {
		return false
	}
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
	target := typeArchiveURL(h.origin, layout, locale, archive)
	if current, ok := seo.AbsoluteURL(h.origin, path); archive.Redirect || !ok || current.String() != target {
		redirectToArchive(w, r, target)
		return true
	}
	kind := "archive/" + archive.Namespace + "/" + archive.Key
	return h.serveArchive(ctx, w, r, locale, kind, true, true, false, archive.Namespace, archive.Key, typedReader, target, archive.Slug, nil)
}
