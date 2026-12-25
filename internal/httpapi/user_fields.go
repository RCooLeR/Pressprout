package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) listUserFieldGroups(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Users) && !canManageFieldGroups(w, p) {
		return
	}
	after, limit, ok := fieldGroupWindow(w, r)
	if !ok {
		return
	}
	items, err := a.store.ListUserFieldGroups(r.Context(), a.siteID, after, limit+1)
	if err != nil {
		failure(w, err)
		return
	}
	sendUserFieldGroups(w, items, limit)
}

func sendUserFieldGroups(w http.ResponseWriter, items []storage.UserFieldGroupSummary, limit int) {
	var next string
	if len(items) > limit {
		items, next = items[:limit], items[limit-1].Key
	}
	writeJSON(w, http.StatusOK, struct {
		Items []storage.UserFieldGroupSummary `json:"items"`
		Next  string                          `json:"next,omitempty"`
	}{items, next})
}

func (a *API) userFieldEdition(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageUsers(w, p) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || id == uuid.Nil || r.URL.RawQuery != "" || r.URL.ForceQuery {
		problem(w, http.StatusBadRequest, "user", "Select an account UUID and a field group in the path.")
		return
	}
	key := r.PathValue("key")
	var edition storage.UserFieldEdition
	if r.Method == http.MethodPut {
		edit, ok := a.readFieldEditionEdit(w, r)
		if !ok {
			return
		}
		edition, err = a.store.SaveUserFieldEdition(r.Context(), a.siteID, p.UserID, edit.session, id, key, edit.version, edit.schema, edit.values)
		if errors.Is(err, storage.ErrConflict) {
			problem(w, http.StatusConflict, "user-field-version", "The field definition or this account's values changed. Reload before saving.")
			return
		}
	} else {
		edition, err = a.store.UserFieldEdition(r.Context(), a.siteID, id, key)
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", optionTag(edition.Group.Version, edition.Version))
	writeJSON(w, http.StatusOK, edition)
}

// A member's own export uses only the presented session to select its subject.
// The catalog is paged and each attachment contains one saved group, keeping
// large editions out of both the catalog and the general account export.
func (a *API) accountFieldExport(w http.ResponseWriter, r *http.Request, _ access.Principal) {
	if r.ContentLength != 0 {
		problem(w, http.StatusBadRequest, "account-export", "Export requests accept no body.")
		return
	}
	digest, ok := a.requestSessionDigest(w, r)
	if !ok {
		return
	}
	key := r.PathValue("key")
	if key == "" {
		after, limit, ok := fieldGroupWindow(w, r)
		if !ok {
			return
		}
		items, err := a.store.ListAccountFieldGroups(r.Context(), a.siteID, digest, after, limit+1)
		if err != nil {
			failure(w, err)
			return
		}
		sendUserFieldGroups(w, items, limit)
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		problem(w, http.StatusBadRequest, "account-export", "A field group export accepts no query parameters.")
		return
	}
	edition, err := a.store.AccountFieldEdition(r.Context(), a.siteID, digest, key)
	if err != nil {
		failure(w, err)
		return
	}
	// The key is validated by storage before it is used as part of a filename.
	w.Header().Set("Content-Disposition", `attachment; filename="pressprout-profile-`+key+`.json"`)
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		return
	}
	writeJSON(w, http.StatusOK, edition)
}
