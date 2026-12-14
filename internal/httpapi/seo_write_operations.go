package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/seowriteservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) sessionSEOWrite(w http.ResponseWriter, r *http.Request, p access.Principal, op string) {
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	target := uuid.Nil
	if op != "setSiteSEOSettings" {
		var ok bool
		target, ok = pathID(w, r)
		if !ok {
			return
		}
	}
	a.authoritySEOWrite(w, r, storage.OperationAuthority(authority), op, target)
}
func (a *API) authoritySEOWrite(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, op string, target uuid.UUID) {
	w.Header().Set("Cache-Control", "private, no-store")
	release, err := a.store.PrepareSEOWrite(r.Context(), authority, op, target)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}

	if authority.Kind != storage.EditorialSession && (r.URL.RawQuery != "" || r.URL.ForceQuery) {
		if err = a.store.FenceOperationRelease(r.Context(), release); err != nil {
			editorialAuthorityFailure(w, err)
		} else {
			problem(w, 400, "query", "This SEO operation takes no query.")
		}
		return
	}
	minimum := int64(0)
	resource := "SEO settings"
	if op == "saveEditorialSEO" {
		minimum = 1
		resource = "draft"
	} else if op == "setArticleSEOFocus" {
		resource = "SEO focus"
	}
	expected, ok := requiredVersion(w, r, minimum, resource)
	if !ok {
		return
	}
	var raw json.RawMessage
	if !decode(w, r, &raw, seowriteservice.BodyLimit(op)) {
		return
	}
	input, err := seowriteservice.Parse(op, raw)
	if err != nil {
		if fence := a.store.FenceOperationRelease(r.Context(), release); fence != nil {
			editorialAuthorityFailure(w, fence)
		} else {
			problem(w, 400, "json", err.Error())
		}
		return
	}
	if op == "setSiteSEOSettings" {
		if err = input.Settings.Validate(); err != nil {
			if fence := a.store.FenceOperationRelease(r.Context(), release); fence != nil {
				editorialAuthorityFailure(w, fence)
			} else {
				problem(w, 422, "invalid-seo-settings", "The SEO settings are invalid: "+err.Error()+".")
			}
			return
		}
	}
	result, err := a.store.WriteSEOOperation(r.Context(), authority, op, target, expected, input)
	if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
		seoWriteUnknown(w)
		return
	}
	if err != nil {
		if fence := a.store.FenceOperationRelease(r.Context(), release); fence != nil {
			editorialAuthorityFailure(w, fence)
			return
		}
		if errors.Is(err, storage.ErrSiteSEOImageUnavailable) {
			problem(w, 422, "seo-image-unavailable", "Choose a raster image (JPEG, PNG, GIF or WebP) with a public rendition. Turn it on for the image version in the media library.")
			return
		}
		editorialAuthorityFailure(w, err)
		return
	}
	if result.Conflict && op == "setSiteSEOSettings" {
		if err = a.store.FenceOperationRelease(r.Context(), result.Release); err != nil {
			editorialAuthorityFailure(w, err)
			return
		}
		w.Header().Set("ETag", versionTag(result.Version))
		problem(w, 409, "stale", "SEO settings have changed. Reload them before saving again.")
		return
	}
	body, err := seowriteservice.EncodeAndFence(r.Context(), a.store, result, op, result.Data)
	if err != nil {
		if result.Changed {
			seoWriteUnknown(w)
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	status := http.StatusOK
	if result.Conflict {
		status = http.StatusPreconditionFailed
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", versionTag(result.Version))
	w.WriteHeader(status)
	_, _ = w.Write(body)
	if status == http.StatusOK {
		audit, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		_ = a.store.NoteOperationRelease(audit, result.Release)
	}
}
func seoWriteUnknown(w http.ResponseWriter) {
	w.Header().Del("ETag")
	problem(w, 503, "outcome-unknown", "SEO settings may have changed. Reload them before trying again.")
}
