package httpapi

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/modules"
)

func (a *API) moduleBlockTargets(w http.ResponseWriter, r *http.Request, p access.Principal) {
	w.Header().Set("Cache-Control", "no-store")
	authority, ok := a.managementAuthority(w, r, p)
	if !ok {
		return
	}
	status, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if !p.Access.Item(access.Content, storage.Target{Locale: status.Locale}) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot edit this source draft.")
		return
	}
	block := r.PathValue("block")
	aggregate, ok := a.modules.BlockTargetAggregate(block)
	if !ok {
		problem(w, 404, "not-found", "The block target was not found.")
		return
	}
	if authority.ExpectedGeneration < 1 || len(r.Header.Values("X-Pressprout-Module-Package")) != 1 {
		problem(w, 400, "input", "Supply the complete module package and desk context preconditions.")
		return
	}
	if !a.checkAdminPackage(w, r, aggregate, false) {
		return
	}
	if r.URL.ForceQuery || len(r.URL.RawQuery) > 4096 {
		problem(w, 400, "input", "Supply one cursor or selected record UUID.")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		problem(w, 400, "input", "Invalid block target query.")
		return
	}
	for key, values := range query {
		if (key != "after" && key != "selected") || len(values) != 1 || values[0] == "" {
			problem(w, 400, "input", "Supply one cursor or selected record UUID.")
			return
		}
	}
	if len(query) > 1 || len(query.Get("after")) > 1024 {
		problem(w, 400, "input", "Supply one cursor or selected record UUID.")
		return
	}
	selected := uuid.Nil
	if value := query.Get("selected"); value != "" {
		selected, err = uuid.Parse(value)
		if err != nil || selected == uuid.Nil || selected.String() != value {
			problem(w, 400, "input", "Supply one canonical record UUID.")
			return
		}
	}
	result, err := a.modules.BlockTargets(r.Context(), authority, block, status.Locale, query.Get("after"), selected)
	if errors.Is(err, modules.ErrAggregateCursor) {
		problem(w, 400, "cursor", "Invalid page cursor.")
		return
	}
	if err != nil {
		moduleManagementFailure(w, err)
		return
	}
	// Session/grant and source status can change while trusted presentation runs.
	current, err := a.requestPrincipal(r)
	if err != nil {
		failure(w, err)
		return
	}
	if current.UserID != p.UserID || current.SiteID != p.SiteID {
		problem(w, 412, "module-context", "The authenticated desk context changed.")
		return
	}
	fresh, ok := a.target(w, r, current)
	if !ok {
		return
	}
	if fresh.Locale != status.Locale || !current.Access.Item(access.Content, storage.Target{Locale: fresh.Locale}) || !current.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot edit and browse this source draft.")
		return
	}
	writeJSON(w, http.StatusOK, result)
}
