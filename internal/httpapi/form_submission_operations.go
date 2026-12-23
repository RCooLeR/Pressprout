package httpapi

import (
	"context"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/formservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"net/http"
	"net/url"
	"time"
)

func (a *API) sessionFormSubmission(w http.ResponseWriter, r *http.Request, p access.Principal, op string) {
	authority, ok := a.draftAuthority(w, r, p)
	if ok {
		a.authorityFormSubmission(w, r, storage.OperationAuthority(authority), op)
	}
}

func (a *API) authorityFormSubmission(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, op string) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	var result formservice.Result
	var err error
	if op == "listFormSubmissions" {
		query, parseErr := url.ParseQuery(r.URL.RawQuery)
		if parseErr != nil || len(r.URL.RawQuery) > 512 {
			problem(w, http.StatusBadRequest, "query", "Invalid filter or pagination query.")
			return
		}
		page, parseErr := formservice.ParsePage(query)
		if parseErr != nil {
			problem(w, http.StatusBadRequest, "query", "Invalid filter or pagination query.")
			return
		}
		result, err = formservice.List(r.Context(), a.store, authority, page)
	} else if op == "getFormSubmission" {
		if r.URL.RawQuery != "" || r.URL.ForceQuery {
			problem(w, http.StatusBadRequest, "query", "Form submission detail does not accept query parameters.")
			return
		}
		id, ok := formservice.ParseTarget(r.PathValue("key"), r.PathValue("id"))
		if !ok {
			failure(w, storage.ErrNotFound)
			return
		}
		result, err = formservice.Read(r.Context(), a.store, authority, r.PathValue("key"), id)
	} else {
		failure(w, storage.ErrNotFound)
		return
	}
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := formservice.EncodeAndFence(r.Context(), a.store, result)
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
