package httpapi

import (
	"context"
	"github.com/google/uuid"
	"net/http"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/roleservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"time"
)

func (a *API) nativeAccountAudit(w http.ResponseWriter, r *http.Request, p access.Principal, op string) {
	if !canManageUsers(w, p) {
		return
	}
	id := uuid.Nil
	if op == "listManagedUserGrantHistory" {
		var ok bool
		id, ok = pathID(w, r)
		if !ok {
			return
		}
	}
	if _, err := roleservice.ParseAuditQuery(op, r.URL.RawQuery); err != nil {
		managedAccountsFailure(w, err)
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if ok {
		a.authorityAccountAudit(w, r, storage.OperationAuthority(authority), op, id)
	}
}
func (a *API) authorityAccountAudit(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, op string, id uuid.UUID) {
	w.Header().Set("Cache-Control", "private, no-store")
	result, err := roleservice.ReadAudit(r.Context(), a.store, authority, op, r.URL.RawQuery, id)
	if err != nil {
		managedAccountsFailure(w, err)
		return
	}
	body, err := roleservice.EncodeAuditAndFence(r.Context(), a.store, result)
	if err != nil {
		managedAccountsFailure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(ctx, result.Release)
}
