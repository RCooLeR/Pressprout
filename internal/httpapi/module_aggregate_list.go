package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/modules"
)

func (a *API) moduleAggregateList(w http.ResponseWriter, r *http.Request, p access.Principal) {
	aggregate := r.PathValue("aggregate")
	authority, ok := a.managementAuthorityFor(w, r, p, aggregate, false)
	if !ok {
		return
	}
	if !a.checkAdminPackage(w, r, aggregate, false) {
		return
	}
	if r.URL.ForceQuery || len(r.URL.RawQuery) > 4096 {
		problem(w, 400, "input", "Supply one valid limit and cursor.")
		return
	}
	q, queryErr := url.ParseQuery(r.URL.RawQuery)
	if queryErr != nil {
		problem(w, 400, "input", "Supply one valid limit and cursor.")
		return
	}
	for key, values := range q {
		if (key != "limit" && key != "after") || len(values) != 1 {
			problem(w, 400, "input", "Supply one valid limit and cursor.")
			return
		}
	}
	limit := 10
	if values, exists := q["limit"]; exists {
		n, err := strconv.Atoi(values[0])
		if err != nil || n < 1 || n > 10 || strconv.Itoa(n) != values[0] {
			problem(w, 400, "input", "Limit must be an integer from 1 to 10.")
			return
		}
		limit = n
	}
	cursor := ""
	if values, exists := q["after"]; exists {
		cursor = values[0]
		if cursor == "" || len(cursor) > 1024 {
			problem(w, 400, "cursor", "Invalid page cursor.")
			return
		}
	}
	page, err := a.modules.ListAggregates(r.Context(), authority, aggregate, cursor, limit)
	if errors.Is(err, modules.ErrAggregateCursor) {
		problem(w, 400, "cursor", "Invalid page cursor.")
		return
	}
	if err != nil {
		moduleManagementFailure(w, err)
		return
	}
	data, err := json.Marshal(page)
	if err != nil || len(data)+1 > 1<<20 {
		problem(w, 500, "invalid", "Unable to produce a bounded page.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(append(data, '\n'))
}
