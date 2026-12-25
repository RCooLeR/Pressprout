package httpapi

import (
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// mailLog exposes delivery outcomes to site operators. The underlying reads
// exclude the envelope, body, idempotency key, credentials and lease token.
func (a *API) mailLog(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Mail management requires a site operator.")
		return
	}
	if r.PathValue("id") == "" {
		query := r.URL.Query()
		after, limit, ok := pageParams(w, query)
		if !ok {
			return
		}
		page, err := a.store.ListMailLog(r.Context(), p.SiteID, storage.MailLogFilter{State: query.Get("state"),
			Action: query.Get("action"), Query: query.Get("q"), After: after, Limit: limit})
		if err != nil {
			failure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, page)
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if r.Method == http.MethodPost {
		var decision struct {
			Outcome         string `json:"outcome"`
			ExpectedAttempt *int   `json:"expected_attempt"`
			AcceptDuplicate bool   `json:"accept_duplicate"`
		}
		if !decode(w, r, &decision, 2048) {
			return
		}
		if decision.ExpectedAttempt == nil {
			problem(w, http.StatusUnprocessableEntity, "expected-attempt", "Provide the number of the reviewed attempt.")
			return
		}
		status, err := a.store.ReconcileMailAs(r.Context(), p.SiteID, id, p.UserID, *decision.ExpectedAttempt, decision.Outcome, decision.AcceptDuplicate)
		if err != nil {
			failure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, status)
		return
	}
	detail, err := a.store.MailDetail(r.Context(), p.SiteID, id)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}
