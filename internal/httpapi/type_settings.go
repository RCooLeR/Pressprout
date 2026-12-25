package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// typeSettings reads and replaces a type's desk presentation: plural and menu labels, the
// admin menu section and the editor boxes it supports. Only site operators manage types.
func (a *API) typeSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Content type settings require an administrator.")
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		a.nativeSchemaConfiguration(w, r, p, "getTypeSettings")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var status storage.TypeSettingsStatus
	var err error
	if r.Method == http.MethodPut {
		expected, ok := requiredVersion(w, r, 0, "type settings")
		if !ok {
			return
		}
		var settings storage.TypeSettings
		if !decode(w, r, &settings, 16<<10) {
			return
		}
		if err := storage.ValidateTypeSettings(settings); err != nil {
			problem(w, http.StatusUnprocessableEntity, "invalid", strings.TrimPrefix(err.Error(), storage.ErrInvalid.Error()+": "))
			return
		}
		status, err = a.store.SaveTypeSettings(ctx, a.siteID, id, expected, settings)
		if errors.Is(err, storage.ErrConflict) {
			if current, readErr := a.store.TypeSettings(ctx, a.siteID, id); readErr == nil {
				w.Header().Set("ETag", versionTag(current.Version))
			}
			problem(w, http.StatusPreconditionFailed, "stale", "These type settings have changed. Reload them before saving again.")
			return
		}
		if errors.Is(err, storage.ErrInvalid) {
			// A moved archive can collide with an article's address or another type's slug.
			problem(w, http.StatusUnprocessableEntity, "invalid", strings.TrimPrefix(err.Error(), storage.ErrInvalid.Error()+": "))
			return
		}
	} else {
		status, err = a.store.TypeSettings(ctx, a.siteID, id)
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(status.Version))
	writeJSON(w, http.StatusOK, status)
}
