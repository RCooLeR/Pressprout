package httpapi

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) moduleOperator(w http.ResponseWriter, r *http.Request, principal access.Principal) (string, bool) {
	if !principal.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot run operator module actions.")
		return "", false
	}
	if a.modules == nil {
		problem(w, http.StatusNotFound, "not-found", "The module action was not found.")
		return "", false
	}
	cookie, err := r.Cookie(a.cookie)
	if err != nil {
		failure(w, access.ErrCredentials)
		return "", false
	}
	return cookie.Value, true
}

// Editors may have a newer draft open. Discover actions against the same
// published revision that the execution endpoint will verify.
func (a *API) articleModuleActions(w http.ResponseWriter, r *http.Request, principal access.Principal) {
	token, ok := a.moduleOperator(w, r, principal)
	if !ok {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	revision, valid := revisionNumber(query.Get("revision"))
	if err != nil || len(query) != 1 || len(query["revision"]) != 1 || !valid {
		problem(w, http.StatusBadRequest, "query", "Supply one positive published revision number.")
		return
	}
	actions, err := a.modules.AvailableActions(r.Context(), a.siteID, token, id, revision)
	if err != nil {
		moduleActionFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Revision int64                     `json:"revision"`
		Actions  []modules.AvailableAction `json:"actions"`
	}{revision, actions})
}

func (a *API) moduleAction(w http.ResponseWriter, r *http.Request, principal access.Principal) {
	token, ok := a.moduleOperator(w, r, principal)
	if !ok {
		return
	}
	var request modules.ActionRequest
	if !decode(w, r, &request, 4096) {
		return
	}
	ctx := r.Context()
	every := a.activeTraceEvery()
	if a.traces != nil && every > 0 && (every == 1 || a.moduleActionRequests.Add(1)%every == 0) {
		ctx = a.traces.BeginModuleAction(ctx, a.siteID)
	}
	receipt, err := a.modules.Run(ctx, a.siteID, token, r.PathValue("id"), request)
	if a.traces != nil && every > 0 {
		a.traces.FinishModuleAction(ctx, err)
	}
	if err != nil {
		moduleActionFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, receipt)
}

func moduleActionFailure(w http.ResponseWriter, err error) {
	if errors.Is(err, modules.ErrForbidden) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot run operator module actions.")
		return
	}
	if errors.Is(err, storage.ErrModuleDisabled) {
		problem(w, http.StatusNotFound, "not-found", "The module action was not found.")
		return
	}
	failure(w, err)
}
