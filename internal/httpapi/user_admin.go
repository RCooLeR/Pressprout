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
	// Whether the account has an authenticator or a provider link; omitted after grant writes.
	Authenticator *bool `json:"authenticator,omitempty"`
	LinkedSignIn  *bool `json:"linked_sign_in,omitempty"`
}

type grantRoleResponse struct {
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	Capabilities []string `json:"capabilities"`
	Version      int64    `json:"version"`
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

// managedAccountView adds the presence of the account's extra sign-in factors.
func managedAccountView(user storage.ManagedSiteUser) managedUserResponse {
	view := managedUserView(user)
	view.Authenticator, view.LinkedSignIn = &user.Authenticator, &user.LinkedSignIn
	return view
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
	query, limit, ok := userAdminQuery(w, r, "after", "prefix", "role")
	if !ok {
		return
	}
	after, prefix, role := query.Get("after"), query.Get("prefix"), query.Get("role")
	if query.Has("after") && (!access.ValidUsername(after) || after != strings.ToLower(after)) {
		problem(w, http.StatusBadRequest, "cursor", "Invalid username cursor.")
		return
	}
	if !validUsernamePrefix(prefix) {
		problem(w, http.StatusBadRequest, "prefix", "Use at most 64 printable ASCII characters in a username prefix.")
		return
	}
	if query.Has("role") && !validGrantRole(role) {
		problem(w, http.StatusBadRequest, "role", "Use a built-in role or a custom:<name> role.")
		return
	}
	users, err := a.store.QueryManagedSiteUsers(r.Context(), a.siteID, p.UserID, storage.ManagedUserQuery{After: after, Prefix: prefix, Role: role}, limit+1)
	if err != nil {
		managedUserFailure(w, err)
		return
	}
	page := userAdminPage[managedUserResponse]{Items: make([]managedUserResponse, 0, min(limit, len(users)))}
	if len(users) > limit {
		users, page.Next = users[:limit], users[limit-1].Username
	}
	for _, user := range users {
		page.Items = append(page.Items, managedAccountView(user))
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
		page.Items = append(page.Items, grantRoleResponse{ID: role.ID, Label: role.Label, Capabilities: role.Capabilities, Version: role.Version})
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

func validGrantRole(role string) bool {
	switch access.Role(role) {
	case access.Admin, access.Editor, access.Publisher, access.Translator:
		return true
	}
	return storage.IsCustomRole(role)
}

type roleCountResponse struct {
	Role  string `json:"role"`
	Count int64  `json:"count"`
}

func (a *API) siteUserCounts(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageUsers(w, p) {
		return
	}
	if _, _, ok := userAdminQuery(w, r); !ok {
		return
	}
	counts, err := a.store.ManagedSiteUserCounts(r.Context(), a.siteID, p.UserID)
	if err != nil {
		managedUserFailure(w, err)
		return
	}
	result := struct {
		Total int64               `json:"total"`
		Roles []roleCountResponse `json:"roles"`
	}{Roles: make([]roleCountResponse, 0, len(counts))}
	for _, count := range counts {
		result.Total += count.Count
		result.Roles = append(result.Roles, roleCountResponse{Role: count.Role, Count: count.Count})
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *API) siteUser(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageUsers(w, p) {
		return
	}
	userID, ok := pathID(w, r)
	if !ok {
		return
	}
	user, err := a.store.ReadManagedSiteUser(r.Context(), a.siteID, p.UserID, userID)
	if err != nil {
		managedUserFailure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(user.Version))
	writeJSON(w, http.StatusOK, managedAccountView(user))
}

func (a *API) createSiteUser(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageUsers(w, p) {
		return
	}
	var in struct {
		Username  string      `json:"username"`
		Password  string      `json:"password"`
		Role      access.Role `json:"role"`
		Locale    string      `json:"locale,omitempty"`
		ContentID *uuid.UUID  `json:"content_id,omitempty"`
	}
	if !decode(w, r, &in, 8<<10) {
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
	if !access.ValidUsername(in.Username) {
		problem(w, http.StatusUnprocessableEntity, "username", "Use 1 to 64 letters, digits, dots, hyphens or underscores, starting with a letter or digit.")
		return
	}
	user, err := a.identity.CreateManagedUser(r.Context(), p, in.Username, in.Password, in.Role, in.Locale, objectID)
	switch {
	case errors.Is(err, access.ErrPassword):
		problem(w, http.StatusUnprocessableEntity, "password", access.ErrPassword.Error())
		return
	case errors.Is(err, storage.ErrConflict):
		problem(w, http.StatusConflict, "username-taken", "Another account uses this username. Choose another one.")
		return
	case err != nil:
		managedUserFailure(w, err)
		return
	}
	w.Header().Set("Location", "/api/v1/users/"+user.UserID.String())
	w.Header().Set("ETag", versionTag(user.Version))
	writeJSON(w, http.StatusCreated, managedUserView(user))
}

// The capabilities a grant can carry, in the order the desk lists them.
var grantCapabilities = []access.Capability{access.ReadDraft, access.Preview, access.Edit, access.Publish,
	access.ModerateDiscussion, access.ReviewForms, access.DesignThemes, access.ManageThemes, access.Operate}

type builtInRoleResponse struct {
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	Capabilities []string `json:"capabilities"`
	// "site-wide": no language or article scope; "locale": a language is required; "any": both optional.
	Scope string `json:"scope"`
}

// grantCapabilityMatrix reads the built-in policy from the same check that
// authorizes requests, so the desk never keeps its own copy of it.
func (a *API) grantCapabilityMatrix(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageUsers(w, p) {
		return
	}
	if _, _, ok := userAdminQuery(w, r); !ok {
		return
	}
	names := make([]string, len(grantCapabilities))
	for i, capability := range grantCapabilities {
		names[i] = string(capability)
	}
	roles := []builtInRoleResponse{{ID: "admin", Label: "Administrator", Scope: "site-wide"}, {ID: "editor", Label: "Editor", Scope: "any"},
		{ID: "publisher", Label: "Publisher", Scope: "any"}, {ID: "translator", Label: "Translator", Scope: "locale"}}
	for i := range roles {
		roles[i].Capabilities = []string{}
		grant := storage.UserGrant{Role: roles[i].ID}
		for _, capability := range grantCapabilities {
			if grant.Allows(string(capability), "", uuid.Nil) {
				roles[i].Capabilities = append(roles[i].Capabilities, string(capability))
			}
		}
	}
	writeJSON(w, http.StatusOK, struct {
		Capabilities []string              `json:"capabilities"`
		Roles        []builtInRoleResponse `json:"roles"`
	}{names, roles})
}
