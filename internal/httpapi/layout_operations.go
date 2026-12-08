package httpapi

import (
	"context"
	"net/http"
	"github.com/RCooLeR/Pressprout/internal/layoutservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"time"
)

func (a *API) authorityLayouts(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority) {
	w.Header().Set("Cache-Control", "private, no-store")
	if authority.Kind != storage.EditorialSession && (r.URL.RawQuery != "" || r.URL.ForceQuery) {
		problem(w, 400, "query", "Layout discovery accepts no query parameters.")
		return
	}
	result, err := layoutservice.Read(r.Context(), a.store, authority, a.currentTheme)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := layoutservice.EncodeAndFence(r.Context(), a.store, result)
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
	_ = a.store.NoteOperationRelease(ctx, result.Proof.Release)
}
