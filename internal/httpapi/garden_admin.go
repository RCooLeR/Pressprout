package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) listGardenUsers(w http.ResponseWriter, r *http.Request, p access.Principal) {
	gardenID, ok := pathID(w, r)
	if !ok {
		return
	}
	if !p.Access.Anywhere(access.Users) {
		problem(w, http.StatusForbidden, "forbidden", "Managing garden users requires user access in this garden.")
		return
	}
	query, limit, ok := userAdminQuery(w, r, "after", "prefix", "search", "has_access")
	if !ok {
		return
	}
	hasAccess := false
	if query.Has("has_access") {
		switch query.Get("has_access") {
		case "true", "1":
			hasAccess = true
		case "false", "0":
			hasAccess = false
		default:
			problem(w, http.StatusBadRequest, "query", "has_access must be true or false.")
			return
		}
	}
	users, err := a.store.ListGardenUsers(r.Context(), a.siteID, p.UserID, gardenID, storage.GardenUserQuery{
		After:         query.Get("after"),
		Prefix:        query.Get("prefix"),
		Search:        query.Get("search"),
		HasAccessOnly: hasAccess,
	}, limit+1)
	if err != nil {
		gardenUserFailure(w, err)
		return
	}
	page := userAdminPage[storage.GardenManagedUser]{Items: users}
	if len(users) > limit {
		page.Items = users[:limit]
		page.Next = page.Items[limit-1].Username
	}
	if page.Items == nil {
		page.Items = []storage.GardenManagedUser{}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, page)
}

func (a *API) getGardenUser(w http.ResponseWriter, r *http.Request, p access.Principal) {
	gardenID, ok := pathID(w, r)
	if !ok {
		return
	}
	userID, err := uuid.Parse(r.PathValue("user_id"))
	if err != nil || userID == uuid.Nil {
		failure(w, storage.ErrNotFound)
		return
	}
	if !p.Access.Anywhere(access.Users) {
		problem(w, http.StatusForbidden, "forbidden", "Managing garden users requires user access in this garden.")
		return
	}
	user, err := a.store.GetGardenUser(r.Context(), a.siteID, p.UserID, gardenID, userID)
	if err != nil {
		gardenUserFailure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("ETag", versionTag(user.Version))
	writeJSON(w, http.StatusOK, user)
}

func (a *API) listGardenAssignableRoles(w http.ResponseWriter, r *http.Request, p access.Principal) {
	gardenID, ok := pathID(w, r)
	if !ok {
		return
	}
	if !p.Access.Anywhere(access.Users) {
		problem(w, http.StatusForbidden, "forbidden", "Managing garden users requires user access in this garden.")
		return
	}
	roles, err := a.store.ListGardenAssignableRoles(r.Context(), a.siteID, p.UserID, gardenID)
	if err != nil {
		gardenUserFailure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, roles)
}

func (a *API) setGardenUserGrants(w http.ResponseWriter, r *http.Request, p access.Principal) {
	gardenID, ok := pathID(w, r)
	if !ok {
		return
	}
	userID, err := uuid.Parse(r.PathValue("user_id"))
	if err != nil || userID == uuid.Nil {
		failure(w, storage.ErrNotFound)
		return
	}
	if !p.Access.Anywhere(access.Users) {
		problem(w, http.StatusForbidden, "forbidden", "Managing garden users requires user access in this garden.")
		return
	}
	expected, ok := requiredVersion(w, r, 1, "account grant")
	if !ok {
		return
	}
	var in struct {
		Grants            *[]storage.Grant `json:"grants"`
		RevokeCredentials bool             `json:"revoke_credentials,omitempty"`
	}
	if !decode(w, r, &in, 64<<10) {
		return
	}
	if in.Grants == nil {
		problem(w, http.StatusUnprocessableEntity, "invalid", "Provide a grants list for this garden.")
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	user, err := a.store.SetDeskGardenUserGrantsWithOptions(r.Context(), authority, gardenID, userID, expected, *in.Grants, in.RevokeCredentials)
	if err != nil {
		gardenUserFailure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("ETag", versionTag(user.Version))
	writeJSON(w, http.StatusOK, user)
}

func (a *API) checkUserArticleAccess(w http.ResponseWriter, r *http.Request, p access.Principal) {
	userID, ok := pathID(w, r)
	if !ok {
		return
	}
	if !p.Access.Anywhere(access.Users) {
		problem(w, http.StatusForbidden, "forbidden", "Checking user access requires user management rights.")
		return
	}
	rawContent := r.URL.Query().Get("content_id")
	contentID, err := uuid.Parse(rawContent)
	if err != nil || contentID == uuid.Nil {
		problem(w, http.StatusBadRequest, "query", "Provide a valid content_id UUID.")
		return
	}
	result, err := a.store.CheckUserArticleAccess(r.Context(), a.siteID, p.UserID, userID, contentID)
	if err != nil {
		gardenUserFailure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, result)
}

func gardenUserFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, storage.ErrEditorialCredentials):
		editorialAuthorityFailure(w, err)
	case errors.Is(err, storage.ErrForbidden):
		problem(w, http.StatusForbidden, "forbidden", "This account may not manage those grants in this garden.")
	case errors.Is(err, storage.ErrLastAdministrator):
		problem(w, http.StatusConflict, "last-administrator", "Keep at least one site-wide operator.")
	case errors.Is(err, storage.ErrConflict):
		problem(w, http.StatusPreconditionFailed, "stale", "This account grant has changed. Reload it before saving again.")
	case errors.Is(err, storage.ErrInvalid):
		problem(w, http.StatusUnprocessableEntity, "invalid", "Use a supported role and valid garden, language, type or expiry limits.")
	default:
		failure(w, err)
	}
}
