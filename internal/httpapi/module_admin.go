package httpapi

import (
	"net/http"
	"github.com/RCooLeR/Pressprout/internal/access"
)

func (a *API) moduleAdmin(w http.ResponseWriter, r *http.Request, p access.Principal) {
	authority, ok := a.managementAuthority(w, r, p)
	if !ok {
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, http.StatusBadRequest, "input", "This catalog does not accept query parameters.")
		return
	}
	result, err := a.modules.AdminCatalog(r.Context(), authority)
	if err != nil {
		moduleManagementFailure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func (a *API) checkAdminPackage(w http.ResponseWriter, r *http.Request, operation string, command bool) bool {
	values := r.Header.Values("X-Pressprout-Module-Package")
	if len(values) > 1 || len(values) == 1 && (values[0] == "" || !a.modules.CheckAdminPackage(operation, command, values[0])) {
		problem(w, http.StatusPreconditionFailed, "module-package", "The desk was built for a different module package.")
		return false
	}
	return true
}
