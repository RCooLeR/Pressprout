package httpapi

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"
	"pressprout/internal/mediaservice"
	"pressprout/internal/storage"
)

func (a *API) authorityMedia(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, operation string) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	ctx := r.Context()
	release, err := a.store.PrepareSiteOperation(ctx, authority, operation)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	var file uuid.UUID
	if operation == "listMediaVersions" {
		var ok bool
		file, ok = pathID(w, r)
		if !ok {
			return
		}
		if err := a.store.MediaFileExists(ctx, authority.SiteID, file); err != nil {
			if fence := a.store.FenceOperationRelease(ctx, release); fence != nil {
				editorialAuthorityFailure(w, fence)
				return
			}
			failure(w, err)
			return
		}
	}
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		failure(w, storage.ErrInvalid)
		return
	}
	query, err := mediaservice.ParseQuery(values)
	if err != nil || query.Files && file != uuid.Nil {
		failure(w, storage.ErrInvalid)
		return
	}
	query.FileID = file
	result, err := mediaservice.List(ctx, a.store, authority, operation, query)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := mediaservice.EncodeAndFence(ctx, a.store, result)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	audit, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(audit, result.Release)
}
