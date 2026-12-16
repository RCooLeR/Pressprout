package httpapi

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/preview"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) issuePreview(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if a.preview == nil {
		problem(w, 503, "preview-unconfigured", "The operator has not configured the preview origin.")
		return
	}
	state, ok := a.target(w, r, p)
	if !ok {
		return
	}
	var in preview.Request
	if !decode(w, r, &in, 8<<10) {
		return
	}
	in.ContentID = state.ContentID
	// The grant is bound to this session and exact revision. A logout or a
	// revoked role must invalidate the link even on another server instance.
	cred, _ := r.Cookie(a.cookie)
	link, err := a.preview.Issue(r.Context(), cred.Value, in)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, 201, link)
}

func (a *API) listPreviews(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if a.preview == nil {
		failure(w, storage.ErrNotFound)
		return
	}
	state, ok := a.target(w, r, p)
	if !ok {
		return
	}
	cred, _ := r.Cookie(a.cookie)
	items, err := a.preview.List(r.Context(), cred.Value, state.ContentID)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (a *API) revokePreview(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if a.preview == nil {
		failure(w, storage.ErrNotFound)
		return
	}
	state, ok := a.target(w, r, p)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("preview"))
	if err != nil {
		failure(w, storage.ErrNotFound)
		return
	}
	cred, _ := r.Cookie(a.cookie)
	if err := a.preview.Revoke(r.Context(), cred.Value, state.ContentID, id); err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *API) schedule(w http.ResponseWriter, r *http.Request, p access.Principal) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	op := "getSchedule"
	if r.Method == http.MethodPut {
		op = "schedule"
	} else if r.Method == http.MethodDelete {
		op = "cancelSchedule"
	}
	a.authoritySchedule(w, r, storage.OperationAuthority(authority), id, op)
}
