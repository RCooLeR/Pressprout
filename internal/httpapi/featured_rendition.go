package httpapi

import (
	"errors"
	"fmt"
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

// setPublicImage toggles both featured and inline public renditions in one
// request so editors do not need to manage two separate approval switches.
func (a *API) setPublicImage(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !operatorMediaAny(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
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
	if a.store != nil {
		for _, kind := range []string{"featured", "inline"} {
			if err := a.store.AuthorizeMediaPublicRenditionAs(r.Context(), a.siteID, id, p.UserID, p.Access, kind, *body.Enabled); err != nil {
				renditionAuthFailure(w, err, *body.Enabled)
				return
			}
		}
	}
	if *body.Enabled {
		if a.privateFilesDir == "" {
			problem(w, http.StatusServiceUnavailable, "media-store", "Private file storage is not configured.")
			return
		}
		if err := downloads.PrepareFeaturedImage(r.Context(), a.privateFilesDir, a.store, a.siteID, id); err != nil {
			a.renditionWriteFailure(w, err, false)
			return
		}
		if err := downloads.PrepareInlineImage(r.Context(), a.privateFilesDir, a.store, a.siteID, id); err != nil {
			a.renditionWriteFailure(w, err, true)
			return
		}
	} else {
		if err := a.store.SetFeaturedRendition(r.Context(), a.siteID, id, nil); err != nil {
			failure(w, err)
			return
		}
		if err := a.store.SetInlineRendition(r.Context(), a.siteID, id, nil); err != nil {
			failure(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{
		"featured_rendition": *body.Enabled,
		"inline_rendition":   *body.Enabled,
	})
}

func renditionAuthFailure(w http.ResponseWriter, err error, enabled bool) {
	if errors.Is(err, storage.ErrForbidden) {
		if !enabled {
			problem(w, http.StatusForbidden, "forbidden", "Withdrawing a public image rendition requires an unrestricted media grant for its garden, and publishing rights when a live page shows it.")
		} else {
			problem(w, http.StatusForbidden, "forbidden", "Approving a public image rendition requires an unrestricted media grant for its garden, or it must be your own upload unused outside your access limits.")
		}
		return
	}
	failure(w, err)
}

func (a *API) renditionWriteFailure(w http.ResponseWriter, err error, inline bool) {
	if errors.Is(err, svgsanitize.ErrRejected) {
		problem(w, http.StatusUnprocessableEntity, "svg-rejected", err.Error()+".")
		return
	}
	if errors.Is(err, downloads.ErrFeaturedImageFormat) {
		if inline {
			problem(w, http.StatusUnprocessableEntity, "inline-image-format", fmt.Sprintf("Inline images require a decodable JPEG, PNG, GIF or WebP of at most %d megapixels, or an SVG.", a.store.Limits().MaxImageMegapixels))
			return
		}
		problem(w, http.StatusUnprocessableEntity, "featured-image-format", downloads.ErrFeaturedImageFormat.Error())
		return
	}
	failure(w, err)
}

func (a *API) setImageRendition(w http.ResponseWriter, r *http.Request, p access.Principal, inline bool) {
	if !operatorMediaAny(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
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
	kind := "featured"
	if inline {
		kind = "inline"
	}
	if a.store != nil {
		if err := a.store.AuthorizeMediaPublicRenditionAs(r.Context(), a.siteID, id, p.UserID, p.Access, kind, *body.Enabled); err != nil {
			renditionAuthFailure(w, err, *body.Enabled)
			return
		}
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
	if err != nil {
		a.renditionWriteFailure(w, err, inline)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{field: *body.Enabled})
}
