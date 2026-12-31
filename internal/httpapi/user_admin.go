package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/roleservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type userGrantFields struct {
	Role   access.Role `json:"role"`
	Locale string      `json:"locale,omitempty"`
}

func userGrantResponse(role string, locale string) userGrantFields {
	return userGrantFields{Role: access.Role(role), Locale: locale}
}

type managedUserResponse struct {
	UserID   uuid.UUID `json:"user_id"`
	Username string    `json:"username"`
	userGrantFields
	Grants  []storage.Grant `json:"grants"`
	Version int64           `json:"version"`
	// Whether the account has an authenticator or a provider link; omitted after grant writes.
	Authenticator      *bool `json:"authenticator,omitempty"`
	LinkedSignIn       *bool `json:"linked_sign_in,omitempty"`
	CredentialsRevoked *bool `json:"credentials_revoked,omitempty"`
}

type grantRoleResponse struct {
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	Capabilities []string `json:"capabilities"`
	Version      int64    `json:"version"`
}

type grantChangeResponse struct {
	Version     int64           `json:"version"`
	ActorID     *uuid.UUID      `json:"actor_id"`
	ActorSource string          `json:"actor_source"`
	ChangedAt   time.Time       `json:"changed_at"`
	Before      userGrantFields `json:"before"`
	After       userGrantFields `json:"after"`
}

type userAdminPage[T any] struct {
	Items []T    `json:"items"`
	Next  string `json:"next,omitempty"`
}

func managedUserView(user storage.ManagedSiteUser) managedUserResponse {
	grants := user.Grants
	if grants == nil {
		grants = []storage.Grant{}
	}
	return managedUserResponse{UserID: user.UserID, Username: user.Username,
		userGrantFields: userGrantResponse(user.Role, user.Locale), Grants: grants, Version: user.Version,
		CredentialsRevoked: user.CredentialsRevoked}
}

// managedAccountView adds the presence of the account's extra sign-in factors.
func managedAccountView(user storage.ManagedSiteUser) managedUserResponse {
	view := managedUserView(user)
	view.Authenticator, view.LinkedSignIn = &user.Authenticator, &user.LinkedSignIn
	return view
}

func canManageUsers(w http.ResponseWriter, p access.Principal) bool {
	if !p.Access.Site(access.Users) {
		problem(w, http.StatusForbidden, "forbidden", "Managing user grants requires a site-wide operator grant.")
		return false
	}
	return true
}

func managedUserFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, storage.ErrEditorialCredentials):
		editorialAuthorityFailure(w, err)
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
	a.nativeManagedAccounts(w, r, p, "listManagedUsers")
}

func (a *API) listGrantRoles(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageUsers(w, p) {
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	a.authorityRoleDiscovery(w, r, storage.OperationAuthority(authority), "listManagedUserRoles")
}

func (a *API) siteUserGrantHistory(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.nativeAccountAudit(w, r, p, "listManagedUserGrantHistory")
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
	var in struct {
		Role              access.Role      `json:"role"`
		Locale            string           `json:"locale,omitempty"`
		Grants            *[]storage.Grant `json:"grants"`
		RevokeCredentials bool             `json:"revoke_credentials,omitempty"`
	}
	if !decode(w, r, &in, 64<<10) {
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	var user storage.ManagedSiteUser
	var err error
	if in.Grants != nil {
		user, err = a.store.SetDeskSiteUserGrantsWithOptions(r.Context(), authority, userID, expected, *in.Grants, in.RevokeCredentials)
	} else {
		var grant storage.UserGrant
		grant, err = access.ParseUserGrant(in.Role, in.Locale)
		if err == nil {
			if in.RevokeCredentials {
				user, err = a.store.SetDeskSiteUserGrantsWithOptions(r.Context(), authority, userID, expected,
					[]storage.Grant{storage.LegacyGrant(grant.Role, grant.Locale, grant.Capabilities)}, true)
			} else {
				user, err = a.store.SetDeskSiteUserGrant(r.Context(), authority, userID, expected, grant)
			}
		}
	}
	if err != nil {
		managedUserFailure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(user.Version))
	writeJSON(w, http.StatusOK, managedUserView(user))
}

func validGrantRole(role string) bool {
	switch access.Role(role) {
	case access.Admin, access.Editor, access.Publisher, access.Translator,
		access.Viewer, access.Author, access.Reviewer, access.GardenAdmin:
		return true
	}
	return storage.IsCustomRole(role)
}

type roleCountResponse struct {
	Role  string `json:"role"`
	Count int64  `json:"count"`
}

func (a *API) siteUserCounts(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.nativeManagedAccounts(w, r, p, "countManagedUsers")
}

func (a *API) siteUser(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.nativeManagedAccounts(w, r, p, "getManagedUser")
}

func (a *API) createSiteUser(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageUsers(w, p) {
		return
	}
	var in struct {
		Username string `json:"username"`
		Password string `json:"password,omitempty"`
		// InviteEmail replaces Password: the holder chooses one from a mailed link.
		InviteEmail string           `json:"invite_email,omitempty"`
		Role        access.Role      `json:"role"`
		Locale      string           `json:"locale,omitempty"`
		Grants      *[]storage.Grant `json:"grants"`
	}
	if !decode(w, r, &in, 64<<10) {
		return
	}
	if in.InviteEmail != "" && in.Password != "" {
		problem(w, http.StatusUnprocessableEntity, "invitation", "Send either a password or an invitation address, not both.")
		return
	}
	if in.InviteEmail != "" && a.recoveryKey == nil {
		problem(w, http.StatusConflict, "recovery-disabled", "Invitations need account recovery mail, which this server does not send. Set a password instead.")
		return
	}
	if !access.ValidUsername(in.Username) {
		problem(w, http.StatusUnprocessableEntity, "username", "Use 1 to 64 letters, digits, dots, hyphens or underscores, starting with a letter or digit.")
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	var user storage.ManagedSiteUser
	var err error
	if in.Grants != nil {
		if in.InviteEmail != "" {
			user, err = a.inviteSiteUserWithGrants(r, authority, in.Username, in.InviteEmail, *in.Grants)
		} else {
			user, err = a.identity.CreateManagedUserWithGrants(r.Context(), authority, in.Username, in.Password, *in.Grants)
		}
	} else if in.InviteEmail != "" {
		user, err = a.inviteSiteUser(r, authority, in.Username, in.InviteEmail, in.Role, in.Locale)
	} else {
		user, err = a.identity.CreateManagedUser(r.Context(), authority, in.Username, in.Password, in.Role, in.Locale)
	}
	switch {
	case errors.Is(err, access.ErrRecoveryAddress):
		problem(w, http.StatusUnprocessableEntity, "email", "Enter one email address such as name@example.org.")
		return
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
type builtInRoleResponse = roleservice.BuiltInRole

func (a *API) grantCapabilityMatrix(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageUsers(w, p) {
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	a.authorityRoleDiscovery(w, r, storage.OperationAuthority(authority), "listGrantCapabilities")
}
