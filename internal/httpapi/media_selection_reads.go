package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/mediaservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) nativeMediaSelections(w http.ResponseWriter, r *http.Request, p access.Principal, op string) {
	if !p.Access.Anywhere(access.ReadDraft) {
		problem(w, 403, "forbidden", "This account cannot read drafts.")
		return
	}
	if !validMediaSelectionQuery(w, r, op, false) {
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if ok {
		a.authorityMediaSelections(w, r, storage.OperationAuthority(authority), op, false)
	}
}
func (a *API) authorityMediaSelections(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, op string, strict bool) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !validMediaSelectionQuery(w, r, op, strict) {
		return
	}
	gardenID, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	result, err := mediaservice.ReadSelectionsInGarden(r.Context(), a.store, authority, op, gardenID, r.URL.RawQuery, strict)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := mediaservice.EncodeSelectionsAndFence(r.Context(), a.store, result)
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
	_ = a.store.NoteOperationRelease(ctx, result.Release.OperationRelease)
}

func validMediaSelectionQuery(w http.ResponseWriter, r *http.Request, op string, strict bool) bool {
	if _, err := mediaservice.ParseSelectionQuery(op, r.URL.RawQuery, strict); err != nil {
		if op == "mediaSelectionSummaries" {
			problem(w, 400, "media-summary-ids", "Provide between 1 and 100 comma-separated version IDs.")
		} else {
			failure(w, err)
		}
		return false
	}
	return true
}
