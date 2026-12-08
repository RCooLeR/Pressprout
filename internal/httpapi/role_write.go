package httpapi

import (
	"context"
	"errors"
	"net/http"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/roleservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"time"
)

func (a *API) nativeRoleWrite(w http.ResponseWriter, r *http.Request, p access.Principal, operation string) {
	if !canManageUsers(w, p) {
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	a.authorityRoleWrite(w, r, storage.OperationAuthority(authority), operation)
}
func roleWriteUnknown(w http.ResponseWriter) {
	w.Header().Del("ETag")
	problem(w, 503, "outcome-unknown", "The role change may have completed. Read the current role before retrying.")
}
func (a *API) authorityRoleWrite(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, operation string) {
	w.Header().Set("Cache-Control", "private, no-store")
	if err := a.store.CheckSiteOperation(r.Context(), authority, operation); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	if authority.Kind != storage.EditorialSession && (r.URL.RawQuery != "" || r.URL.ForceQuery) {
		problem(w, 400, "query", "Role writes do not accept query parameters.")
		return
	}
	var id string
	var expected int64
	if operation != "createManagedUserRole" {
		var ok bool
		id, ok = customRolePath(w, r)
		if !ok {
			return
		}
		expected, ok = requiredVersion(w, r, 1, "role")
		if !ok {
			return
		}
	}
	var input roleservice.WriteInput
	if operation != "deleteManagedUserRole" {
		if operation == "createManagedUserRole" {
			if !decode(w, r, &input, 8<<10) {
				return
			}
			id = input.ID
			if validGrantRole(id) && !storage.IsCustomRole(id) {
				problem(w, 422, "built-in-role", "Built-in roles cannot be changed. The Administrator role always manages users.")
				return
			}
			if !storage.IsCustomRole(id) {
				problem(w, 422, "role-id", "Use custom: followed by a lowercase letter and up to 39 lowercase letters, digits or hyphens.")
				return
			}
		} else {
			var in roleWriteInput
			if !decode(w, r, &in, 8<<10) {
				return
			}
			input.Label, input.Capabilities = in.Label, in.Capabilities
		}
	}
	result, err := roleservice.Write(r.Context(), a.store, authority, operation, id, input, expected)
	if err != nil {
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
			roleWriteUnknown(w)
			return
		}
		if operation == "createManagedUserRole" && errors.Is(err, storage.ErrConflict) {
			problem(w, 409, "role-exists", "Another role uses this ID. Choose another one.")
			return
		}
		if errors.Is(err, storage.ErrEditorialCredentials) || errors.Is(err, storage.ErrRestoreMaintenance) {
			editorialAuthorityFailure(w, err)
		} else {
			roleWriteFailure(w, err)
		}
		return
	}
	body, err := roleservice.EncodeRoleWriteAndFence(r.Context(), a.store, result, operation, false)
	if err != nil {
		if result.Release.Committed() {
			roleWriteUnknown(w)
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	if operation == "deleteManagedUserRole" {
		w.WriteHeader(http.StatusNoContent)
	} else {
		w.Header().Set("ETag", versionTag(result.Role.Version))
		w.Header().Set("Content-Type", "application/json")
		status := http.StatusOK
		if operation == "createManagedUserRole" {
			status = http.StatusCreated
			w.Header().Set("Location", "/api/v1/roles/"+id)
		}
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(ctx, result.Release)
}
