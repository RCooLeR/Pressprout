package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/content"
	"pressprout/internal/storage"
)

// A complete settings object with 256 content types at their text limits,
// with room for JSON escapes of supplementary characters.
const siteSEOBodyLimit = 512 << 10

// siteSEO reads and replaces the site's SEO defaults, the same versioned
// resource as `pressprout seo show` and `seo set`. A PUT sends the complete
// settings object; If-Match carries the version (0 before the first save).
func (a *API) siteSEO(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "SEO settings require a site-wide operator grant.")
		return
	}
	ctx := r.Context()
	var settings storage.SiteSEOSettings
	var err error
	if r.Method == http.MethodPut {
		expected, ok := requiredVersion(w, r, 0, "SEO settings")
		if !ok {
			return
		}
		var input content.SiteSEO
		if !decode(w, r, &input, siteSEOBodyLimit) {
			return
		}
		if err := input.Validate(); err != nil {
			problem(w, http.StatusUnprocessableEntity, "invalid-seo-settings", "The SEO settings are invalid: "+err.Error()+".")
			return
		}
		settings, err = a.store.SetSiteSEOSettings(ctx, a.siteID, expected, input)
		switch {
		case errors.Is(err, storage.ErrConflict):
			if latest, readErr := a.store.SiteSEOSettings(ctx, a.siteID); readErr == nil {
				w.Header().Set("ETag", versionTag(latest.Version))
			}
			problem(w, http.StatusConflict, "stale", "SEO settings have changed. Reload them before saving again.")
			return
		case errors.Is(err, storage.ErrSiteSEOImageUnavailable):
			problem(w, http.StatusUnprocessableEntity, "seo-image-unavailable",
				"Choose an image with a public rendition. Turn it on for the image version in the media library.")
			return
		}
	} else {
		settings, err = a.store.SiteSEOSettings(ctx, a.siteID)
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(settings.Version))
	writeJSON(w, http.StatusOK, settings)
}

// seoOverview counts the SEO state of the drafts the reader may edit, for the
// desk's SEO dashboard. It has the scope and capability check of /seo/drafts.
func (a *API) seoOverview(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.ReadDraft, p.Locale, p.ContentID) || !p.Allows(access.Edit, p.Locale, p.ContentID) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot edit draft SEO.")
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		problem(w, http.StatusBadRequest, "query", "The SEO overview takes no query.")
		return
	}
	overview, err := a.store.SEOOverview(r.Context(), scope(p), p.UserID)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, overview)
}
