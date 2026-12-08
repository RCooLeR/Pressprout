package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// editorPreferences reads or replaces the signed-in user's own edit screen layout and editor
// choices. Every desk account has one; nobody can read or change another account's.
func (a *API) editorPreferences(w http.ResponseWriter, r *http.Request, p access.Principal) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "private, no-store")
	var status storage.UserPreferencesStatus[storage.EditorPreferences]
	var err error
	if r.Method == http.MethodPut {
		expected, ok := requiredVersion(w, r, 0, "editor preferences")
		if !ok {
			return
		}
		var preferences storage.EditorPreferences
		if !decode(w, r, &preferences, 96<<10) {
			return
		}
		if err := storage.ValidateEditorPreferences(preferences); err != nil {
			problem(w, http.StatusUnprocessableEntity, "invalid", strings.TrimPrefix(err.Error(), storage.ErrInvalid.Error()+": "))
			return
		}
		status, err = a.store.SaveEditorPreferences(ctx, a.siteID, p.UserID, expected, preferences)
		if errors.Is(err, storage.ErrConflict) {
			if current, readErr := a.store.EditorPreferencesOf(ctx, a.siteID, p.UserID); readErr == nil {
				w.Header().Set("ETag", versionTag(current.Version))
			}
			problem(w, http.StatusPreconditionFailed, "stale", "Your editor layout changed in another window. Reload it before saving again.")
			return
		}
	} else {
		status, err = a.store.EditorPreferencesOf(ctx, a.siteID, p.UserID)
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(status.Version))
	writeJSON(w, http.StatusOK, status)
}
