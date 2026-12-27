package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/contentservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) contentLibraryFilters(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.ReadDraft) {
		problem(w, 403, "forbidden", "This account cannot read drafts.")
		return
	}
	a.sessionContentCollection(w, r, p, "listArticleFilters")
}
func (a *API) sessionContentCollection(w http.ResponseWriter, r *http.Request, p access.Principal, op string) {
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	a.authorityContentCollection(w, r, storage.OperationAuthority(authority), op)
}
func (a *API) authorityContentCollection(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, op string) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	gardenID, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	hostID := a.hostID
	if gardenID != uuid.Nil {
		hostID = gardenID
	}
	service := contentservice.Service{Store: a.store, SiteID: a.siteID, HostID: hostID, OriginHostID: a.hostID, GardenID: gardenID, PublicOrigin: a.publicOrigin}
	var body []byte
	var err error
	var release storage.OperationRelease
	switch op {
	case "listArticles":
		result, e := service.List(r.Context(), authority, r.URL.RawQuery)
		err = e
		if err == nil {
			release = result.Release
			body, err = service.EncodeList(r.Context(), result)
		}
	case "listTaxonomyTerms":
		raw := r.URL.RawQuery
		if gardenID != uuid.Nil {
			if q, parseErr := url.ParseQuery(raw); parseErr == nil && q.Has("garden") {
				q.Del("garden")
				raw = q.Encode()
			}
		}
		result, e := service.Taxonomy(r.Context(), authority, raw)
		err = e
		if err == nil {
			release = result.Release
			body, err = service.EncodeTaxonomy(r.Context(), result)
		}
	case "listArticleFilters":
		result, e := service.Filters(r.Context(), authority, r.URL.RawQuery)
		err = e
		if err == nil {
			release = result.Release
			body, err = service.EncodeFilters(r.Context(), result)
		}
	default:
		err = storage.ErrEditorialCredentials
	}
	if err != nil {
		if op == "listTaxonomyTerms" && errors.Is(err, storage.ErrInvalid) {
			problem(w, 400, "query", "Invalid taxonomy query.")
		} else if errors.Is(err, contentservice.ErrResponseTooLarge) {
			problem(w, 503, "collection-too-large", "Narrow the article filters or page size.")
		} else if query, ok := errors.AsType[*contentservice.QueryError](err); ok {
			problem(w, query.Status, query.Category, query.Detail)
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	audit, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(audit, release)
}
