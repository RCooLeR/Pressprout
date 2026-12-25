package httpserver

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// typeArchiveResolver reads where a content type's archive lives: the default address under
// /_pressprout/, its own slug below the locale, or nowhere when the type has none.
type typeArchiveResolver interface {
	TypeArchive(context.Context, uuid.UUID, uuid.UUID) (storage.TypeArchive, error)
	TypeArchiveByKey(context.Context, uuid.UUID, string, string) (storage.TypeArchive, error)
	TypeArchiveBySlug(context.Context, uuid.UUID, string) (storage.TypeArchive, error)
}

type gardenTypeArchiveResolver interface {
	TypeArchiveForGarden(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (storage.TypeArchive, error)
	TypeArchiveByKeyForGarden(context.Context, uuid.UUID, uuid.UUID, string, string) (storage.TypeArchive, error)
	TypeArchiveBySlugForGarden(context.Context, uuid.UUID, uuid.UUID, string) (storage.TypeArchive, error)
}

func (h *publicHandler) typeArchive(ctx context.Context, typeID uuid.UUID) (storage.TypeArchive, bool, error) {
	if r, ok := h.collections.(gardenTypeArchiveResolver); ok {
		a, err := r.TypeArchiveForGarden(ctx, h.siteID, h.hostID, typeID)
		return a, true, err
	}
	if r, ok := h.collections.(typeArchiveResolver); ok {
		a, err := r.TypeArchive(ctx, h.siteID, typeID)
		return a, true, err
	}
	return storage.TypeArchive{}, false, nil
}

func (h *publicHandler) typeArchiveByKey(ctx context.Context, namespace, key string) (storage.TypeArchive, bool, error) {
	if r, ok := h.collections.(gardenTypeArchiveResolver); ok {
		a, err := r.TypeArchiveByKeyForGarden(ctx, h.siteID, h.hostID, namespace, key)
		return a, true, err
	}
	if r, ok := h.collections.(typeArchiveResolver); ok {
		a, err := r.TypeArchiveByKey(ctx, h.siteID, namespace, key)
		return a, true, err
	}
	return storage.TypeArchive{}, false, nil
}

func (h *publicHandler) typeArchiveBySlug(ctx context.Context, slug string) (storage.TypeArchive, bool, error) {
	if r, ok := h.collections.(gardenTypeArchiveResolver); ok {
		a, err := r.TypeArchiveBySlugForGarden(ctx, h.siteID, h.hostID, slug)
		return a, true, err
	}
	if r, ok := h.collections.(typeArchiveResolver); ok {
		a, err := r.TypeArchiveBySlug(ctx, h.siteID, slug)
		return a, true, err
	}
	return storage.TypeArchive{}, false, nil
}

// typeArchiveURL is the absolute address of a type's archive in locale, or "" when the type
// has no public archive. A slug lives at /{slug} in the host's default language and at
// /{locale-or-code}/{slug} in the others, with trailing slash according to policy.
func typeArchiveURL(origin url.URL, policy address.Policy, locale string, archive storage.TypeArchive) string {
	if !archive.Enabled {
		return ""
	}
	if archive.Slug == "" {
		return gardenCollectionURL(origin, policy, locale, "archive/"+archive.Namespace+"/"+archive.Key)
	}
	return languageURL(origin, policy, locale, "/"+archive.Slug)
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

// serveSlugArchive answers /{slug} in the host's default language and /{locale-or-code}/{slug}
// in another when no article owns the path: the archive of the type that uses the slug now,
// or a redirect from a slug it used before. Comparing canonical escaped paths directly fixes W1
// so non-Latin archive slugs serve 200 instead of redirecting to themselves.
func (h *publicHandler) serveSlugArchive(w http.ResponseWriter, r *http.Request, requestPath, lookupPath string) bool {
	typedReader, typed := h.collections.(typedCollectionReader)
	if !typed {
		return false
	}
	if _, hasGarden := h.collections.(gardenTypeArchiveResolver); !hasGarden {
		if _, hasLegacy := h.collections.(typeArchiveResolver); !hasLegacy {
			return false
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
	defer cancel()
	policy, err := h.addressPolicy(ctx)
	if err != nil {
		publicReadError(w, r, err)
		return true
	}
	resolved, valid := policy.ResolveRequest(requestPath)
	if !valid || resolved.Platform {
		return false
	}
	locale := resolved.Locale
	inside := resolved.InsidePath
	var slug string
	if locale != "" && locale != policy.DefaultLocale {
		rest := strings.TrimPrefix(inside, "/"+locale)
		slug = strings.TrimPrefix(rest, "/")
	} else {
		slug = strings.TrimPrefix(inside, "/")
	}
	if slug == "" {
		return false
	}
	archive, _, err := h.typeArchiveBySlug(ctx, slug)
	switch {
	case errors.Is(err, storage.ErrNotFound):
		return false
	case err != nil:
		publicReadError(w, r, err)
		return true
	case !archive.Enabled:
		return false
	}
	targetURL, targetOK := policy.PublicLanguageURL(h.origin, locale, "/"+archive.Slug)
	if archive.Slug == "" {
		// Type archive has moved back to default /_pressprout/ URL.
		target := gardenCollectionURL(h.origin, policy, locale, "archive/"+archive.Namespace+"/"+archive.Key)
		redirectToArchive(w, r, target)
		return true
	}
	if !targetOK || archive.Redirect || targetURL.EscapedPath() != requestPath {
		redirectToArchive(w, r, targetURL.String())
		return true
	}
	kind := "archive/" + archive.Namespace + "/" + archive.Key
	return h.serveArchive(ctx, w, r, locale, kind, true, true, false, archive.Namespace, archive.Key, typedReader, targetURL.String(), archive.Slug, nil)
}
