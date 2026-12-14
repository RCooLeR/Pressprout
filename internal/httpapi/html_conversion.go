package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/importer"
)

// convertHTMLFragment turns an HTML fragment into a native block document
// without saving anything. The caller saves the body through the usual
// draft create or save operation, which applies its own checks.
func (a *API) convertHTMLFragment(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Content, p.Locale) {
		problem(w, 403, "forbidden", "Converting HTML requires draft editing access.")
		return
	}
	var in importer.HTMLFragmentRequest
	if !decodeJSON(w, r, &in, importer.MaxHTMLFragmentRequestBytes, false) {
		return
	}
	conversion, err := importer.ConvertHTMLFragment(in.HTML, in.Images)
	if input, ok := errors.AsType[*importer.HTMLFragmentInputError](err); ok {
		problem(w, 400, "html-conversion", input.Rule)
		return
	}
	if errors.Is(err, importer.ErrHTMLFragmentLimits) {
		problem(w, 422, "native-limits", "The converted document exceeds the native size limit. Split the fragment.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	if len(in.Images) > 0 {
		versions := make([]uuid.UUID, 0, len(in.Images))
		for _, image := range in.Images {
			versions = append(versions, image.VersionID)
		}
		available, err := a.editorialImagesAvailable(r, p, versions)
		if err != nil {
			failure(w, err)
			return
		}
		if !available {
			problem(w, 422, "media-reference-unavailable", "A mapped media version is not an image this account can place. Choose an available image version.")
			return
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, conversion)
}
