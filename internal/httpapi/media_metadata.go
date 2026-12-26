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

func (a *API) nativeMediaMetadata(w http.ResponseWriter, r *http.Request, p access.Principal, operation string) {
	if operation == "listMediaMonths" {
		if !operatorMediaAny(w, p) {
			return
		}
	} else if !operatorMedia(w, p) {
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if ok {
		a.authorityMediaMetadata(w, r, storage.OperationAuthority(authority), operation)
	}
}

func (a *API) authorityMediaMetadata(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, operation string) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(r.URL.RawQuery) > 512 {
		failure(w, storage.ErrInvalid)
		return
	}
	var gardenID uuid.UUID
	if operation == "listMediaMonths" {
		var ok bool
		gardenID, ok = a.resolveGardenFilter(w, r)
		if !ok {
			return
		}
		values.Del("garden")
		values.Del("garden_id")
	}
	query, err := mediaservice.ParseMetadataQuery(operation, values)
	if err != nil {
		if territory := values.Get("territory"); (operation == "getMediaRights" || operation == "listMediaRightsHistory") && len(values["territory"]) == 1 && territory != "" && !storage.ValidMediaRightsTerritory(territory) {
			problem(w, http.StatusUnprocessableEntity, "media-rights-territory", "Use GLOBAL or a two-letter uppercase territory code.")
			return
		}
		mediaRightsFailure(w, err)
		return
	}
	query.GardenID = gardenID
	if operation != "listMediaMonths" {
		var ok bool
		query.VersionID, ok = pathID(w, r)
		if !ok {
			return
		}
	}
	result, err := mediaservice.ReadMetadata(r.Context(), a.store, authority, operation, query)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := mediaservice.EncodeMetadataAndFence(r.Context(), a.store, result)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	if result.Revision != nil {
		w.Header().Set("ETag", versionTag(*result.Revision))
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
