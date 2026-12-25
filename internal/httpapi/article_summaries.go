package httpapi

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func parseSummaryIDs(query string) ([]uuid.UUID, bool) {
	values, err := url.ParseQuery(query)
	raw := values["ids"]
	if err != nil || len(raw) != 1 || len(raw[0]) == 0 || len(raw[0]) > storage.MaxEditorialSummaryIDs*37-1 {
		return nil, false
	}
	tokens := strings.Split(raw[0], ",")
	if len(tokens) > storage.MaxEditorialSummaryIDs {
		return nil, false
	}
	ids := make([]uuid.UUID, 0, len(tokens))
	for _, token := range tokens {
		id, err := uuid.Parse(token)
		if err != nil || id == uuid.Nil || !strings.EqualFold(token, id.String()) {
			return nil, false
		}
		ids = append(ids, id)
	}
	return ids, true
}

func (a *API) articleSummaries(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.ReadDraft, p.Locale) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot read drafts.")
		return
	}
	ids, valid := parseSummaryIDs(r.URL.RawQuery)
	if !valid {
		problem(w, http.StatusBadRequest, "article-summary-ids", "Provide between 1 and 100 comma-separated article IDs.")
		return
	}
	items, err := a.store.EditorialArticleSummaries(r.Context(), scope(p, access.ReadDraft), ids)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
