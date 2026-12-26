package httpapi

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"net/http"
	"net/url"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/mediaservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"time"
)

func (a *API) nativeMediaTextsWrite(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !operatorMediaAny(w, p) {
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	a.authorityMediaTextsWrite(w, r, storage.OperationAuthority(authority))
}
func (a *API) authorityMediaTextsWrite(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority) {
	w.Header().Set("Cache-Control", "private, no-store")
	if err := a.store.CheckSiteOperation(r.Context(), authority, "setMediaTexts"); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	version, err := uuid.Parse(r.PathValue("id"))
	if err != nil || version == uuid.Nil || authority.Kind != storage.EditorialSession && version.String() != r.PathValue("id") {
		failure(w, storage.ErrNotFound)
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["locale"]) != 1 || (authority.Kind != storage.EditorialSession && len(query) != 1) {
		problem(w, 422, "locale-required", "Supply one content language in the locale parameter.")
		return
	}
	expected, ok := requiredVersion(w, r, 0, "media texts")
	if !ok {
		return
	}
	var input mediaservice.TextInput
	if !decode(w, r, &input, mediaservice.TextWriteLimit) {
		return
	}
	if input.Alt == nil || input.Caption == nil {
		problem(w, 422, "media-texts-required", "Supply alt and caption, using empty strings to clear them.")
		return
	}
	result, err := mediaservice.WriteTexts(r.Context(), a.store, authority, version, query.Get("locale"), expected, input)
	if err != nil {
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
			mediaMetadataWriteUnknown(w)
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	body, err := mediaservice.EncodeWriteAndFence(r.Context(), a.store, result, false)
	if err != nil {
		if result.Release.Committed() {
			mediaMetadataWriteUnknown(w)
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	w.Header().Set("ETag", versionTag(result.Revision))
	if result.Conflict {
		problem(w, http.StatusPreconditionFailed, "stale", "The alt text or caption changed. Reload them before saving.")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(ctx, result.Release)
}
