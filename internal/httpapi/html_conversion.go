package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// convertHTMLFragment turns an HTML fragment into a native block document
// without saving anything. The caller saves the body through the usual
// draft create or save operation, which applies its own checks.
func (a *API) convertHTMLFragment(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Content, p.Locale) {
		problem(w, 403, "forbidden", "Converting HTML requires draft editing access.")
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if ok {
		a.authorityConvertHTML(w, r, storage.OperationAuthority(authority))
	}
}

// authorityConvertHTML serves a desk session and a personal integration key.
func (a *API) authorityConvertHTML(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority) {
	w.Header().Set("Cache-Control", "private, no-store")
	if err := a.store.CheckHTMLConversion(r.Context(), authority); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	var in importer.HTMLFragmentRequest
	if !decodeJSON(w, r, &in, importer.MaxHTMLFragmentRequestBytes, false) {
		return
	}
	service := editorialservice.Service{Store: a.store}
	result, err := service.ConvertHTML(r.Context(), authority, in)
	if input, ok := errors.AsType[*importer.HTMLFragmentInputError](err); ok {
		problem(w, 400, "html-conversion", input.Rule)
		return
	}
	if errors.Is(err, importer.ErrHTMLFragmentLimits) {
		problem(w, 422, "native-limits", "The converted document exceeds the native size limit. Split the fragment.")
		return
	}
	if errors.Is(err, storage.ErrMediaReferenceUnavailable) {
		problem(w, 422, "media-reference-unavailable", "A mapped media version is not an image this account can place. Choose an available image version.")
		return
	}
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := service.EncodeConversionAndFence(r.Context(), result)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(ctx, result.Release)
}
