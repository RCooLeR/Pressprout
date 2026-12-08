package httpapi

import (
	"context"
	"errors"
	"net/http"
	"github.com/RCooLeR/Pressprout/internal/roleservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"time"
)

func (a *API) authorityRoleDiscovery(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, op string) {
	w.Header().Set("Cache-Control", "private, no-store")
	result, err := roleservice.Read(r.Context(), a.store, authority, op, r.URL.RawQuery)
	if err != nil {
		var q *roleservice.QueryError
		if errors.As(err, &q) {
			problem(w, 400, q.Category, q.Detail)
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	body, err := roleservice.EncodeAndFence(r.Context(), a.store, result)
	if err != nil {
		editorialAuthorityFailure(w, err)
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
