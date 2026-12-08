package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/roleservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) nativeManagedAccounts(w http.ResponseWriter, r *http.Request, p access.Principal, op string) {
	if !canManageUsers(w, p) {
		return
	}
	id := uuid.Nil
	if op == "getManagedUser" {
		var ok bool
		id, ok = pathID(w, r)
		if !ok {
			return
		}
	}
	if _, err := roleservice.ParseAccountQuery(op, r.URL.RawQuery, false); err != nil {
		managedAccountsFailure(w, err)
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if ok {
		a.authorityManagedAccounts(w, r, storage.OperationAuthority(authority), op, id, false)
	}
}
func managedAccountsFailure(w http.ResponseWriter, err error) {
	var q *roleservice.QueryError
	if errors.As(err, &q) {
		problem(w, 400, q.Category, q.Detail)
	} else if errors.Is(err, roleservice.ErrAuditResponseTooLarge) {
		problem(w, 503, "account-audit-too-large", "The account audit page is too large to return safely.")
	} else if errors.Is(err, roleservice.ErrAccountCountTooLarge) {
		problem(w, 503, "account-count-too-large", "The account role breakdown is too large to return safely.")
	} else {
		editorialAuthorityFailure(w, err)
	}
}
func (a *API) authorityManagedAccounts(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, op string, id uuid.UUID, strict bool) {
	w.Header().Set("Cache-Control", "private, no-store")
	result, err := roleservice.ReadAccounts(r.Context(), a.store, authority, op, r.URL.RawQuery, id, strict)
	if err != nil {
		managedAccountsFailure(w, err)
		return
	}
	body, err := roleservice.EncodeAccountsAndFence(r.Context(), a.store, result)
	if err != nil {
		managedAccountsFailure(w, err)
		return
	}
	if op == "getManagedUser" {
		w.Header().Set("ETag", versionTag(result.Version))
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
