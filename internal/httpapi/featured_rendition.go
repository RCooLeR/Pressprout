package httpapi

import (
	"errors"
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/svgsanitize"
)

func (a *API) setFeaturedRendition(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.setImageRendition(w, r, p, false)
}

func (a *API) setInlineRendition(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.setImageRendition(w, r, p, true)
}

func (a *API) setImageRendition(w http.ResponseWriter, r *http.Request, p access.Principal, inline bool) {
	if !operatorMediaAny(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if !a.operatorMediaVersion(w, r, p, id, false) {
		return
	}
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if !decode(w, r, &body, 1024) {
		return
	}
	if body.Enabled == nil {
		failure(w, storage.ErrInvalid)
		return
	}
	var err error
	prepare, set := downloads.PrepareFeaturedImage, a.store.SetFeaturedRendition
	field := "featured_rendition"
	if inline {
		prepare, set, field = downloads.PrepareInlineImage, a.store.SetInlineRendition, "inline_rendition"
	}
	if *body.Enabled {
		if a.privateFilesDir == "" {
			problem(w, http.StatusServiceUnavailable, "media-store", "Private file storage is not configured.")
			return
		}
		err = prepare(r.Context(), a.privateFilesDir, a.store, a.siteID, id)
	} else {
		err = set(r.Context(), a.siteID, id, nil)
	}
	if errors.Is(err, svgsanitize.ErrRejected) {
		// The reason names what made the document unsafe or unreadable.
		problem(w, http.StatusUnprocessableEntity, "svg-rejected", err.Error()+".")
		return
	}
	if errors.Is(err, downloads.ErrFeaturedImageFormat) {
		if inline {
			problem(w, http.StatusUnprocessableEntity, "inline-image-format", "Inline images require a decodable JPEG, PNG, GIF or WebP of at most 24 megapixels, or an SVG.")
			return
		}
		problem(w, http.StatusUnprocessableEntity, "featured-image-format", downloads.ErrFeaturedImageFormat.Error())
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{field: *body.Enabled})
}
