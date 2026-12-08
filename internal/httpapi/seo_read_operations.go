package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/seoreadservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) sessionSEORead(w http.ResponseWriter, r *http.Request, p access.Principal, op string) {
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	target := uuid.Nil
	if op == "getArticleSEOFocus" {
		var ok bool
		target, ok = pathID(w, r)
		if !ok {
			return
		}
	}
	a.authoritySEORead(w, r, storage.OperationAuthority(authority), op, target)
}
func (a *API) authoritySEORead(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, op string, target uuid.UUID) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if authority.Kind != storage.EditorialSession && op != "listEditorialSEODrafts" && (r.URL.RawQuery != "" || r.URL.ForceQuery) {
		problem(w, 400, "query", "This SEO operation takes no query.")
		return
	}
	result, err := seoreadservice.Read(r.Context(), a.store, authority, op, target, r.URL.RawQuery, r.URL.ForceQuery)
	if err != nil {
		var query *seoreadservice.QueryError
		if errors.As(err, &query) {
			problem(w, 400, query.Category, query.Detail)
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	body, err := seoreadservice.EncodeAndFence(r.Context(), a.store, result)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	if result.Version != nil {
		w.Header().Set("ETag", versionTag(*result.Version))
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	audit, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(audit, result.Release)
}
