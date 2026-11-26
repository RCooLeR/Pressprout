package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

type userGrantFields struct {
	Role      access.Role `json:"role"`
	Locale    string      `json:"locale,omitempty"`
	ContentID *uuid.UUID  `json:"content_id,omitempty"`
}

func userGrantResponse(role string, locale string, objectID uuid.UUID) userGrantFields {
	grant := userGrantFields{Role: access.Role(role), Locale: locale}
	if objectID != uuid.Nil {
		grant.ContentID = &objectID
	}
	return grant
}

type managedUserResponse struct {
	UserID   uuid.UUID `json:"user_id"`
	Username string    `json:"username"`
	userGrantFields
	Version int64 `json:"version"`
}

type grantRoleResponse struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type grantChangeResponse struct {
	Version   int64           `json:"version"`
	ActorID   uuid.UUID       `json:"actor_id"`
	ChangedAt time.Time       `json:"changed_at"`
	Before    userGrantFields `json:"before"`
	After     userGrantFields `json:"after"`
}

type userAdminPage[T any] struct {
	Items []T    `json:"items"`
	Next  string `json:"next,omitempty"`
}

func managedUserView(user storage.ManagedSiteUser) managedUserResponse {
	return managedUserResponse{UserID: user.UserID, Username: user.Username,
		userGrantFields: userGrantResponse(user.Role, user.Locale, user.ObjectID), Version: user.Version}
}

func canManageUsers(w http.ResponseWriter, p access.Principal) bool {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "Managing user grants requires a site-wide operator grant.")
		return false
	}
	return true
}

func managedUserFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, storage.ErrForbidden):
		problem(w, http.StatusForbidden, "forbidden", "Managing user grants requires a current site-wide operator grant.")
	case errors.Is(err, storage.ErrLastAdministrator):
		problem(w, http.StatusConflict, "last-administrator", "Keep at least one site-wide operator.")
	case errors.Is(err, storage.ErrConflict):
		problem(w, http.StatusPreconditionFailed, "stale", "This account grant has changed. Reload it before saving again.")
	case errors.Is(err, storage.ErrInvalid):
		problem(w, http.StatusUnprocessableEntity, "invalid", "Use a supported role and a valid locale or article scope.")
	default:
		failure(w, err)
	}
}

func userAdminQuery(w http.ResponseWriter, r *http.Request, keys ...string) (url.Values, int, bool) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		problem(w, http.StatusBadRequest, "query", "Invalid user management query encoding.")
		return nil, 0, false
	}
	for key, values := range query {
		if len(values) != 1 || values[0] == "" || (key != "limit" && !slices.Contains(keys, key)) {
			problem(w, http.StatusBadRequest, "query", "Invalid user management query parameters.")
			return nil, 0, false
		}
	}
	limit := 50
	if query.Has("limit") {
		count, ok := revisionNumber(query.Get("limit"))
		if !ok || count > 100 {
			problem(w, http.StatusBadRequest, "limit", "Invalid user management page size.")
			return nil, 0, false
		}
		limit = int(count)
	}
	return query, limit, true
}

func validUsernamePrefix(prefix string) bool {
	if len(prefix) > 64 {
		return false
	}
	for _, char := range prefix {
		if char < ' ' || char > '~' {
			return false
		}
	}
	return true
}

func (a *API) listSiteUsers(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageUsers(w, p) {
		return
	}
	query, limit, ok := userAdminQuery(w, r, "after", "prefix")
	if !ok {
		return
	}
	after, prefix := query.Get("after"), query.Get("prefix")
	if query.Has("after") && (!access.ValidUsername(after) || after != strings.ToLower(after)) {
		problem(w, http.StatusBadRequest, "cursor", "Invalid username cursor.")
		return
	}
	if !validUsernamePrefix(prefix) {
		problem(w, http.StatusBadRequest, "prefix", "Use at most 64 printable ASCII characters in a username prefix.")
		return
	}
	users, err := a.store.ListManagedSiteUsers(r.Context(), a.siteID, p.UserID, after, prefix, limit+1)
	if err != nil {
		managedUserFailure(w, err)
		return
	}
	page := userAdminPage[managedUserResponse]{Items: make([]managedUserResponse, 0, min(limit, len(users)))}
	if len(users) > limit {
		users, page.Next = users[:limit], users[limit-1].Username
	}
	for _, user := range users {
		page.Items = append(page.Items, managedUserView(user))
	}
	writeJSON(w, http.StatusOK, page)
}

func (a *API) listGrantRoles(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageUsers(w, p) {
		return
	}
	query, limit, ok := userAdminQuery(w, r, "after")
	if !ok {
		return
	}
	after := query.Get("after")
	if query.Has("after") && !storage.IsCustomRole(after) {
		problem(w, http.StatusBadRequest, "cursor", "Invalid custom role cursor.")
		return
	}
	roles, err := a.store.SiteRoles(r.Context(), a.siteID, after, limit+1)
	if err != nil {
		managedUserFailure(w, err)
		return
	}
	page := userAdminPage[grantRoleResponse]{Items: make([]grantRoleResponse, 0, min(limit, len(roles)))}
	if len(roles) > limit {
		roles, page.Next = roles[:limit], roles[limit-1].ID
	}
	for _, role := range roles {
		page.Items = append(page.Items, grantRoleResponse{ID: role.ID, Label: role.Label})
	}
	writeJSON(w, http.StatusOK, page)
}

func (a *API) siteUserGrantHistory(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageUsers(w, p) {
		return
	}
	userID, ok := pathID(w, r)
	if !ok {
		return
	}
	query, limit, ok := userAdminQuery(w, r, "before")
	if !ok {
		return
	}
	var before int64
	if query.Has("before") {
		before, ok = revisionNumber(query.Get("before"))
		if !ok {
			problem(w, http.StatusBadRequest, "cursor", "Invalid grant version cursor.")
			return
		}
	}
	changes, err := a.store.ManagedUserGrantHistory(r.Context(), a.siteID, p.UserID, userID, before, limit+1)
	if err != nil {
		managedUserFailure(w, err)
		return
	}
	page := userAdminPage[grantChangeResponse]{Items: make([]grantChangeResponse, 0, min(limit, len(changes)))}
	if len(changes) > limit {
		changes, page.Next = changes[:limit], strconv.FormatInt(changes[limit-1].Version, 10)
	}
	for _, change := range changes {
		page.Items = append(page.Items, grantChangeResponse{Version: change.Version, ActorID: change.ActorID, ChangedAt: change.ChangedAt,
			Before: userGrantResponse(change.Before.Role, change.Before.Locale, change.Before.ObjectID),
			After:  userGrantResponse(change.After.Role, change.After.Locale, change.After.ObjectID)})
	}
	writeJSON(w, http.StatusOK, page)
}

func (a *API) setSiteUserGrant(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageUsers(w, p) {
		return
	}
	userID, ok := pathID(w, r)
	if !ok {
		return
	}
	expected, ok := requiredVersion(w, r, 1, "account grant")
	if !ok {
		return
	}
	var in userGrantFields
	if !decode(w, r, &in, 4096) {
		return
	}
	var objectID uuid.UUID
	if in.ContentID != nil {
		if *in.ContentID == uuid.Nil {
			managedUserFailure(w, storage.ErrInvalid)
			return
		}
		objectID = *in.ContentID
	}
	grant, err := access.ParseUserGrant(in.Role, in.Locale, objectID)
	if err != nil {
		managedUserFailure(w, err)
		return
	}
	user, err := a.store.SetManagedSiteUserGrant(r.Context(), a.siteID, p.UserID, userID, expected, grant)
	if err != nil {
		managedUserFailure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(user.Version))
	writeJSON(w, http.StatusOK, managedUserView(user))
}
