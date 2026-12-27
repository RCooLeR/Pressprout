package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Custom role editing and the account audit for holders of the users
// capability. Built-in roles are fixed: only custom:<name> roles are written
// here, and only within the capabilities the actor holds unless the actor is
// an administrator.

type roleWriteInput struct {
	Label        string   `json:"label"`
	Capabilities []string `json:"capabilities"`
}

type roleChangeResponse struct {
	grantRoleResponse
	// How many accounts holding the role were signed out by this change.
	SignedOut int64 `json:"signed_out"`
}

func roleView(role storage.RoleDefinition) grantRoleResponse {
	return grantRoleResponse{ID: role.ID, Label: role.Label, Capabilities: role.Capabilities, Version: role.Version}
}

func roleWriteFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, storage.ErrRoleRestricted):
		title := "You can only manage roles with capabilities you have."
		if restricted, ok := errors.AsType[*storage.RoleRestrictedError](err); ok && len(restricted.Missing) > 0 {
			title += " Missing here: " + strings.Join(restricted.Missing, ", ") + "."
		}
		problem(w, http.StatusForbidden, "role-restricted", title)
	case errors.Is(err, storage.ErrRoleInUse):
		problem(w, http.StatusConflict, "role-in-use", "Accounts still hold this role. Give them another role first.")
	case errors.Is(err, storage.ErrNotFound):
		problem(w, http.StatusNotFound, "not-found", "This custom role does not exist. Reload the roles.")
	case errors.Is(err, storage.ErrConflict):
		problem(w, http.StatusPreconditionFailed, "stale", "This role has changed. Reload it before saving again.")
	case errors.Is(err, storage.ErrInvalid):
		problem(w, http.StatusUnprocessableEntity, "invalid", "Use a label of up to 128 characters and the custom role capabilities, with Read drafts for any other capability.")
	default:
		managedUserFailure(w, err)
	}
}

// customRolePath reads a custom:<name> role from the path. Built-in roles are
// named in the refusal so a client can explain why they cannot be edited.
func customRolePath(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("role")
	if validGrantRole(id) && !storage.IsCustomRole(id) {
		problem(w, http.StatusUnprocessableEntity, "built-in-role", "Built-in roles cannot be changed. The Administrator role always manages users.")
		return "", false
	}
	if !storage.IsCustomRole(id) {
		problem(w, http.StatusNotFound, "not-found", "This custom role does not exist. Reload the roles.")
		return "", false
	}
	return id, true
}

func (a *API) createGrantRole(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.nativeRoleWrite(w, r, p, "createManagedUserRole")
}

func (a *API) updateGrantRole(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.nativeRoleWrite(w, r, p, "updateManagedUserRole")
}

func (a *API) deleteGrantRole(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.nativeRoleWrite(w, r, p, "deleteManagedUserRole")
}

type accountActivityResponse struct {
	ID            uuid.UUID       `json:"id"`
	Action        string          `json:"action"`
	ActorID       *uuid.UUID      `json:"actor_id,omitempty"`
	ActorUsername string          `json:"actor_username,omitempty"`
	UserID        *uuid.UUID      `json:"user_id,omitempty"`
	Username      string          `json:"username,omitempty"`
	RoleID        string          `json:"role_id,omitempty"`
	Details       json.RawMessage `json:"details"`
	CreatedAt     time.Time       `json:"created_at"`
}

// accountActivity pages the account audit, newest first, optionally for one
// account (user), one custom role (role) or one kind of entry (kind=role|account).
func (a *API) accountActivity(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.nativeAccountAudit(w, r, p, "listAccountActivity")
}
