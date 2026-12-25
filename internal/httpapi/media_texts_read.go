package httpapi

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/mediaservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func mediaTextsReadTarget(w http.ResponseWriter, r *http.Request, strict bool) (uuid.UUID, string, bool) {
	version, ok := pathID(w, r)
	if !ok {
		return uuid.Nil, "", false
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["locale"]) != 1 || strict && (len(query) != 1 || version.String() != r.PathValue("id") || len(r.URL.RawQuery) > 512) {
		problem(w, http.StatusUnprocessableEntity, "locale-required", "Supply one content language in the locale parameter.")
		return uuid.Nil, "", false
	}
	return version, query.Get("locale"), true
}

func (a *API) nativeMediaTextsRead(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Place(access.Media, storage.Place{}) && !p.Access.Anywhere(access.ReadDraft) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot read drafts.")
		return
	}
	version, locale, ok := mediaTextsReadTarget(w, r, false)
	if !ok {
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if ok {
		a.serveMediaTextsRead(w, r, storage.OperationAuthority(authority), version, locale)
	}
}

func (a *API) authorityMediaTextsRead(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	version, locale, ok := mediaTextsReadTarget(w, r, true)
	if ok {
		a.serveMediaTextsRead(w, r, authority, version, locale)
	}
}

func (a *API) serveMediaTextsRead(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, version uuid.UUID, locale string) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	result, err := mediaservice.ReadTexts(r.Context(), a.store, authority, version, locale)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := mediaservice.EncodeTextsReadAndFence(r.Context(), a.store, result, false)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(result.Data.Revision))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(ctx, result.Release.OperationRelease)
}
