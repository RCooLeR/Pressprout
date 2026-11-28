package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

// Custom role editing and the account audit for site-wide operators. Built-in
// roles are fixed: only custom:<name> roles are written here, and no custom role
// can carry site.operate, so the Administrator role always manages users.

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
	if !canManageUsers(w, p) {
		return
	}
	var in struct {
		ID string `json:"id"`
		roleWriteInput
	}
	if !decode(w, r, &in, 8<<10) {
		return
	}
	if validGrantRole(in.ID) && !storage.IsCustomRole(in.ID) {
		problem(w, http.StatusUnprocessableEntity, "built-in-role", "Built-in roles cannot be changed. The Administrator role always manages users.")
		return
	}
	if !storage.IsCustomRole(in.ID) {
		problem(w, http.StatusUnprocessableEntity, "role-id", "Use custom: followed by a lowercase letter and up to 39 lowercase letters, digits or hyphens.")
		return
	}
	role, err := a.store.CreateManagedSiteRole(r.Context(), a.siteID, p.UserID, in.ID, in.Label, in.Capabilities)
	if errors.Is(err, storage.ErrConflict) {
		problem(w, http.StatusConflict, "role-exists", "Another role uses this ID. Choose another one.")
		return
	}
	if err != nil {
		roleWriteFailure(w, err)
		return
	}
	w.Header().Set("Location", "/api/v1/roles/"+role.ID)
	w.Header().Set("ETag", versionTag(role.Version))
	writeJSON(w, http.StatusCreated, roleView(role))
}

func (a *API) updateGrantRole(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageUsers(w, p) {
		return
	}
	id, ok := customRolePath(w, r)
	if !ok {
		return
	}
	expected, ok := requiredVersion(w, r, 1, "role")
	if !ok {
		return
	}
	var in roleWriteInput
	if !decode(w, r, &in, 8<<10) {
		return
	}
	role, signedOut, err := a.store.UpdateManagedSiteRole(r.Context(), a.siteID, p.UserID, id, in.Label, in.Capabilities, expected)
	if err != nil {
		roleWriteFailure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(role.Version))
	writeJSON(w, http.StatusOK, roleChangeResponse{grantRoleResponse: roleView(role), SignedOut: signedOut})
}

func (a *API) deleteGrantRole(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageUsers(w, p) {
		return
	}
	id, ok := customRolePath(w, r)
	if !ok {
		return
	}
	expected, ok := requiredVersion(w, r, 1, "role")
	if !ok {
		return
	}
	if err := a.store.DeleteManagedSiteRole(r.Context(), a.siteID, p.UserID, id, expected); err != nil {
		roleWriteFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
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
	if !canManageUsers(w, p) {
		return
	}
	query, limit, ok := userAdminQuery(w, r, "user", "role", "kind", "before")
	if !ok {
		return
	}
	var filter storage.AccountAuditQuery
	for key, target := range map[string]*uuid.UUID{"user": &filter.UserID, "before": &filter.Before} {
		if !query.Has(key) {
			continue
		}
		id, err := uuid.Parse(query.Get(key))
		if err != nil || id == uuid.Nil {
			problem(w, http.StatusBadRequest, "query", "Invalid account activity query parameters.")
			return
		}
		*target = id
	}
	if query.Has("role") {
		if !storage.IsCustomRole(query.Get("role")) || query.Has("user") {
			problem(w, http.StatusBadRequest, "query", "Invalid account activity query parameters.")
			return
		}
		filter.RoleID = query.Get("role")
	}
	if kind := query.Get("kind"); query.Has("kind") {
		if kind != "role" && kind != "account" {
			problem(w, http.StatusBadRequest, "query", "Invalid account activity query parameters.")
			return
		}
		filter.Kind = kind
	}
	entries, err := a.store.AccountAudit(r.Context(), a.siteID, p.UserID, filter, limit+1)
	if err != nil {
		managedUserFailure(w, err)
		return
	}
	page := userAdminPage[accountActivityResponse]{Items: make([]accountActivityResponse, 0, min(limit, len(entries)))}
	if len(entries) > limit {
		entries, page.Next = entries[:limit], entries[limit-1].ID.String()
	}
	for _, entry := range entries {
		item := accountActivityResponse{ID: entry.ID, Action: entry.Action, ActorUsername: entry.ActorUsername,
			Username: entry.Username, RoleID: entry.RoleID, Details: entry.Details, CreatedAt: entry.CreatedAt}
		if entry.ActorID != uuid.Nil {
			item.ActorID = &entry.ActorID
		}
		if entry.UserID != uuid.Nil {
			item.UserID = &entry.UserID
		}
		page.Items = append(page.Items, item)
	}
	writeJSON(w, http.StatusOK, page)
}
