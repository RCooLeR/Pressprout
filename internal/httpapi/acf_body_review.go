package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/importer"
)

// Source metadata may include fields that were never published by WordPress.
// A site operator chooses the exact occurrences that the source theme used.
func (a *API) previewACFBody(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Content, "", uuid.Nil) {
		problem(w, 403, "forbidden", "Reviewing retained WordPress fields requires the content capability on a grant without a language restriction.")
		return
	}
	status, ok := a.target(w, r, p)
	if !ok || !condition(w, r, status.Version) {
		return
	}
	var in importer.ACFBodyReviewInput
	if !decode(w, r, &in, importer.MaxACFBodyRequestBytes) {
		return
	}
	var groups []importer.ACFGroup
	if len(in.ACF) > 0 {
		var err error
		groups, err = importer.ReadACFBodySchema(bytes.NewReader(in.ACF))
		if err != nil {
			problem(w, 400, "acf-schema", err.Error())
			return
		}
	}
	var review importer.ACFBodyReview
	_, err := a.store.ReviewOperatorDraftBody(r.Context(), a.siteID, p.UserID, status.ContentID, status.Version, false,
		func(body json.RawMessage) json.RawMessage {
			review = importer.PreviewACFBodyWithSchema(body, in.Fields, groups)
			return nil
		})
	if err != nil {
		a.transitionError(w, r, status, err)
		return
	}
	p, err = a.requestPrincipal(r)
	if err != nil {
		failure(w, err)
		return
	}
	if !p.Allows(access.Content, status.Locale, status.ContentID) {
		problem(w, 403, "forbidden", "The current grant cannot review WordPress fields.")
		return
	}
	current, ok := a.target(w, r, p)
	if !ok || !condition(w, r, current.Version) {
		return
	}
	w.Header().Set("ETag", versionTag(current.Version))
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, review)
}
