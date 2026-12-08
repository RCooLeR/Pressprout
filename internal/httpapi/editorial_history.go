package httpapi

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) sessionHistory(w http.ResponseWriter, r *http.Request, p access.Principal, revision string) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	a.authorityHistory(w, r, authority, id, revision)
}

// Both adapters prepare immutable historical data through the same native
// authority. No entry-principal target read or current-version ETag is released.
func (a *API) authorityHistory(w http.ResponseWriter, r *http.Request, authority storage.EditorialAuthority, id uuid.UUID, revision string) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Del("ETag")
	service := editorialservice.Service{Store: a.store}
	var body []byte
	var token storage.EditorialRelease
	var err error
	if revision != "" {
		n, ok := revisionNumber(revision)
		if !ok {
			editorialAuthorityFailure(w, storage.ErrNotFound)
			return
		}
		result, readErr := service.ReadRevision(r.Context(), authority, id, n)
		if readErr != nil {
			editorialAuthorityFailure(w, readErr)
			return
		}
		body, err = service.EncodeRevisionAndFence(r.Context(), result)
		token = result.Release
	} else {
		before := int64(0)
		limit := 20
		query := r.URL.Query()
		if query.Has("before") {
			value, ok := revisionNumber(query.Get("before"))
			if !ok || len(query["before"]) != 1 {
				editorialAuthorityFailure(w, storage.ErrInvalid)
				return
			}
			before = value
		}
		if query.Has("limit") {
			value, ok := revisionNumber(query.Get("limit"))
			if !ok || value > 100 || len(query["limit"]) != 1 {
				editorialAuthorityFailure(w, storage.ErrInvalid)
				return
			}
			limit = int(value)
		}
		result, readErr := service.ReadRevisions(r.Context(), authority, id, before, limit)
		if readErr != nil {
			editorialAuthorityFailure(w, readErr)
			return
		}
		body, err = service.EncodeRevisionsAndFence(r.Context(), result)
		token = result.Release
	}
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	a.notePersonalKeyUse(r, token)
}
