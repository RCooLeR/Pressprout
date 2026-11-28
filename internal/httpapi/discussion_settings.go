package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

// discussionSettings reads and edits the site's visitor comment limits, the
// same ten-minute policy as `pressprout discussion limits`. Version 0 is the
// built-in default before the first save.
func (a *API) discussionSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "Discussion settings require a site-wide operator grant.")
		return
	}
	ctx := r.Context()
	if r.Method != http.MethodPut {
		policy, err := a.store.GetDiscussionRatePolicy(ctx, a.siteID)
		if err != nil {
			failure(w, err)
			return
		}
		w.Header().Set("ETag", versionTag(policy.Version))
		writeJSON(w, http.StatusOK, policy)
		return
	}
	expected, ok := requiredVersion(w, r, 0, "discussion settings")
	if !ok {
		return
	}
	var input struct {
		ClientLimit int `json:"client_limit"`
		SiteLimit   int `json:"site_limit"`
	}
	if !decode(w, r, &input, 1<<10) {
		return
	}
	if input.ClientLimit < 1 || input.ClientLimit > 255 {
		problem(w, http.StatusUnprocessableEntity, "client-limit", "Choose 1 to 255 comments per visitor group.")
		return
	}
	if input.SiteLimit < input.ClientLimit || input.SiteLimit > 100000 {
		problem(w, http.StatusUnprocessableEntity, "site-limit", "Choose a site limit from the visitor limit up to 100000.")
		return
	}
	policy, err := a.store.SetDiscussionRatePolicy(ctx, a.siteID, expected, input.ClientLimit, input.SiteLimit)
	if errors.Is(err, storage.ErrConflict) {
		if current, readErr := a.store.GetDiscussionRatePolicy(ctx, a.siteID); readErr == nil {
			w.Header().Set("ETag", versionTag(current.Version))
		}
		problem(w, http.StatusConflict, "stale", "Discussion settings have changed. Reload them before saving again.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(policy.Version))
	writeJSON(w, http.StatusOK, policy)
}
