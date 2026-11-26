package httpapi

import (
	"context"
	"net/http"

	"pressprout/internal/access"
	"pressprout/internal/content"
	"pressprout/internal/rendering"
	"pressprout/internal/storage"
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
	if !p.Allows(access.ReadDraft, p.Locale, p.ContentID) {
		problem(w, 403, "forbidden", "Listing article layouts requires editorial access.")
		return
	}
	layouts, err := a.themeLayouts(r.Context())
	if err != nil {
		failure(w, err)
		return
	}
	if layouts == nil {
		layouts = []rendering.Layout{}
	}
	writeJSON(w, 200, map[string][]rendering.Layout{"layouts": layouts})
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
