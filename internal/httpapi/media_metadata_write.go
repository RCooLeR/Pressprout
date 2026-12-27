package httpapi

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"net/http"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/mediaservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"time"
)

func (a *API) nativeMediaMetadataWrite(w http.ResponseWriter, r *http.Request, p access.Principal, operation string) {
	if operation == "saveMediaRights" {
		if !operatorMediaManageAny(w, p) {
			return
		}
	} else if !operatorMediaAny(w, p) {
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	a.authorityMediaMetadataWrite(w, r, storage.OperationAuthority(authority), operation)
}
func mediaMetadataWriteUnknown(w http.ResponseWriter) {
	w.Header().Del("ETag")
	w.Header().Del("Content-Length")
	problem(w, http.StatusServiceUnavailable, "outcome-unknown", "The media metadata may have been saved. Read the current metadata before retrying.")
}
func (a *API) authorityMediaMetadataWrite(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, operation string) {
	w.Header().Set("Cache-Control", "private, no-store")
	if err := a.store.CheckSiteOperation(r.Context(), authority, operation); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	version, err := uuid.Parse(r.PathValue("id"))
	if err != nil || version == uuid.Nil || authority.Kind != storage.EditorialSession && version.String() != r.PathValue("id") {
		failure(w, storage.ErrNotFound)
		return
	}
	territory := "GLOBAL"
	if operation == "saveMediaRights" {
		query, ok := mediaRightsQuery(w, r, "territory")
		if !ok {
			return
		}
		territory = rightsTerritory(query)
	} else if operation != "setImageDescription" {
		editorialAuthorityFailure(w, storage.ErrEditorialCredentials)
		return
	} else if authority.Kind != storage.EditorialSession && (r.URL.RawQuery != "" || r.URL.ForceQuery) {
		problem(w, 400, "query", "Image description writes do not accept query parameters.")
		return
	}
	label := "image description"
	if operation == "saveMediaRights" {
		label = "media rights"
	}
	expected, ok := requiredVersion(w, r, 0, label)
	if !ok {
		return
	}
	var result mediaservice.MetadataWriteResult
	if operation == "setImageDescription" {
		var input mediaservice.DescriptionInput
		if !decode(w, r, &input, mediaservice.DescriptionWriteLimit) {
			return
		}
		if input.Description == nil {
			problem(w, 422, "description_required", "Supply a description, or an empty string to clear it.")
			return
		}
		result, err = mediaservice.WriteDescription(r.Context(), a.store, authority, version, expected, input)
	} else {
		var input mediaservice.RightsInput
		if !decode(w, r, &input, mediaservice.RightsWriteLimit) {
			return
		}
		result, err = mediaservice.WriteRights(r.Context(), a.store, authority, version, expected, territory, storage.MediaRightsTerms(input))
	}
	if err != nil {
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
			mediaMetadataWriteUnknown(w)
			return
		}
		if operation == "saveMediaRights" && (errors.Is(err, storage.ErrInvalid) || errors.Is(err, storage.ErrMediaRightsInterval) || errors.Is(err, storage.ErrMediaRightsForbidden)) {
			mediaRightsFailure(w, err)
			return
		}
		editorialAuthorityFailure(w, err)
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
		message := "The image description changed. Reload it before saving."
		if operation == "saveMediaRights" {
			message = "These rights terms changed. Reload the current terms before saving."
		}
		problem(w, http.StatusPreconditionFailed, "stale", message)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(ctx, result.Release)
}
