package httpapi

import (
	"bytes"
	"context"
	"net/http"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) themeLayouts(ctx context.Context) ([]rendering.Layout, error) {
	if a.currentTheme == nil {
		return nil, nil
	}
	theme, err := a.currentTheme(ctx)
	if err != nil {
		return nil, err
	}
	return theme.Layouts(), nil
}

func (a *API) layouts(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.ReadDraft, p.Locale) {
		problem(w, 403, "forbidden", "Listing article layouts requires editorial access.")
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	a.authorityLayouts(w, r, storage.OperationAuthority(authority))
}

// A theme switch may retire a layout while an editor still has the old
// article open. Editors can keep that assignment or explicitly clear it.
// Only a new assignment must match the currently activated theme.
func (a *API) allowLayout(w http.ResponseWriter, r *http.Request, key string, existing *storage.ContentStatus) bool {
	if key == "" {
		return true
	}
	if content.ValidLayoutKey(key) {
		layouts, err := a.themeLayouts(r.Context())
		if err != nil {
			failure(w, err)
			return false
		}
		for _, layout := range layouts {
			if layout.Key == key {
				return true
			}
		}
		if existing != nil {
			prior, err := a.store.GetRevision(r.Context(), existing.ContentID, existing.TypeID, existing.DraftRevision)
			if err != nil {
				failure(w, err)
				return false
			}
			if prior.LayoutKey == key {
				return true
			}
		}
	}
	problem(w, 422, "invalid-layout", "Choose an article layout offered by the active theme.")
	return false
}

// layoutPreview serves the image the active theme ships for a flexible
// layout, from the desk origin so the desk's img-src 'self' policy covers it.
// The layout catalog links it with a version that changes with the bytes.
func (a *API) layoutPreview(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.ReadDraft, p.Locale) {
		problem(w, 403, "forbidden", "Layout previews require editorial access.")
		return
	}
	var preview rendering.LayoutPreview
	found := false
	if a.currentTheme != nil {
		theme, err := a.currentTheme(r.Context())
		if err != nil {
			failure(w, err)
			return
		}
		if theme != nil {
			preview, found = theme.LayoutPreview(r.PathValue("key"))
		}
	}
	if !found {
		problem(w, http.StatusNotFound, "layout-preview", "The active theme has no preview for this layout.")
		return
	}
	w.Header().Set("Content-Type", preview.ContentType)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", `"`+preview.Version+`"`)
	// The version in the catalog's link changes with the bytes; private and
	// CDN-Cache-Control keep shared caches out, as for every desk response.
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("CDN-Cache-Control", "no-store")
	w.Header().Del("Pragma")
	w.Header().Del("Expires")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(preview.Data))
}
