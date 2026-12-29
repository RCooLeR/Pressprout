package httpapi

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// This small buffer holds only bounded validation problems, never draft output.
// It lets live authority override parser/precondition errors before release.
type editorialValidation struct {
	header http.Header
	code   int
	bytes.Buffer
}

func (v *editorialValidation) Header() http.Header           { return v.header }
func (v *editorialValidation) WriteHeader(code int)          { v.code = code }
func (v *editorialValidation) Write(raw []byte) (int, error) { return v.Buffer.Write(raw) }

func (a *API) authorityCreateTranslation(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, source uuid.UUID) {
	w.Header().Set("Cache-Control", "private, no-store")
	prepared, err := a.store.PrepareTranslationCreation(r.Context(), authority, source)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	validation := &editorialValidation{header: make(http.Header)}
	releaseValidation := func() {
		if fence := a.store.FenceTranslationCreation(r.Context(), prepared); fence != nil {
			editorialAuthorityFailure(w, fence)
			return
		}
		for key, values := range validation.header {
			w.Header()[key] = values
		}
		w.WriteHeader(validation.code)
		_, _ = w.Write(validation.Bytes())
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		problem(validation, 400, "query", "Translation creation takes no query.")
		releaseValidation()
		return
	}
	expected, ok := requiredVersion(validation, r, 1, "source")
	if !ok {
		releaseValidation()
		return
	}
	var in editorialservice.TranslationCreation
	limit := max(int64(editorialservice.CreateBodyLimit), int64(storage.MaxFieldsDocumentBytes+a.store.Limits().MaxArticleBodyBytes()+(1<<20)))
	if !decode(validation, r, &in, limit) {
		releaseValidation()
		return
	}
	service := a.editorialService()
	result, err := service.CreateTranslation(r.Context(), authority, prepared, source, expected, in)
	if err != nil {
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
			translationCreationUnknown(w)
			return
		}
		if errors.Is(err, storage.ErrConflict) {
			current, e := a.store.PrepareTranslationCreation(r.Context(), authority, source)
			if e != nil {
				editorialAuthorityFailure(w, e)
				return
			}
			if e = a.store.FenceTranslationCreation(r.Context(), current); e != nil {
				editorialAuthorityFailure(w, e)
				return
			}
			if current.SourceVersion() != expected {
				w.Header().Set("ETag", versionTag(current.SourceVersion()))
				problem(w, 412, "stale", "The source version has changed. Reload it before creating a translation.")
				return
			}
		}
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := service.EncodeTranslationAndFence(r.Context(), result)
	if err != nil {
		if errors.Is(err, storage.ErrInvalid) {
			translationCreationUnknown(w)
			return
		}
		editorialAuthorityFailure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", versionTag(result.Status.Version))
	w.Header().Set("Location", "/api/v1/content/"+result.Status.ContentID.String())
	w.WriteHeader(http.StatusCreated)
	_, _ = w.Write(body)
	audit, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteTranslationCreationRelease(audit, result.Release)
}
func translationCreationUnknown(w http.ResponseWriter) {
	w.Header().Del("ETag")
	w.Header().Del("Location")
	problem(w, http.StatusServiceUnavailable, "outcome-unknown", "The translation may have been created. Check readable translations before creating again.")
}
