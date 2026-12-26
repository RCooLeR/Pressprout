package httpapi

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/mediaservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) authorityMedia(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, operation string) {
	if operation == "getMediaTexts" {
		a.authorityMediaTextsRead(w, r, authority)
		return
	}
	if operation != "listMedia" && operation != "listMediaVersions" {
		a.authorityMediaMetadata(w, r, authority, operation)
		return
	}
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	ctx := r.Context()
	var file uuid.UUID
	if operation == "listMediaVersions" {
		var ok bool
		file, ok = pathID(w, r)
		if !ok {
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
	gardenID, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	query.GardenID = gardenID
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
