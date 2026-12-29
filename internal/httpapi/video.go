package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/mp4"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// setPublicVideo allows or withdraws public playback of one original MP4. It
// is a separate decision from sharing the version with editors.
func (a *API) setPublicVideo(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !operatorMediaManageAny(w, p) {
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
		if err := a.store.AuthorizeMediaPublicRendition(r.Context(), a.siteID, id, p.Access, "video", *body.Enabled); err != nil {
			if errors.Is(err, storage.ErrForbidden) {
				if !*body.Enabled {
					problem(w, http.StatusForbidden, "forbidden", "Withdrawing public video playback requires an unrestricted media grant for its garden, and publishing rights when a live page shows it.")
				} else {
					problem(w, http.StatusForbidden, "forbidden", "Approving public video playback requires an unrestricted media grant covering all languages and content types of its garden.")
				}
				return
			}
			failure(w, err)
			return
		}
	}
	if !*body.Enabled {
		if err := a.store.SetPublicVideo(r.Context(), a.siteID, id, nil); err != nil {
			videoFailure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"public_video": false})
		return
	}
	if a.privateFilesDir == "" {
		problem(w, http.StatusServiceUnavailable, "media-store", "Private file storage is not configured.")
		return
	}
	video, err := downloads.PreparePublicVideo(r.Context(), a.privateFilesDir, a.store, a.siteID, id)
	if err != nil {
		videoFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"public_video": true,
		"width": video.Width, "height": video.Height, "duration_ms": video.DurationMS})
}

// videoCompanions reads or replaces the poster and subtitles shown with a video.
func (a *API) videoCompanions(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !operatorMediaAny(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if r.Method == http.MethodPut {
		if !a.operatorMediaVersionChange(w, r, p, id) {
			return
		}
	} else if !a.operatorMediaVersion(w, r, p, id, true) {
		return
	}
	var companions storage.VideoCompanions
	var err error
	if r.Method == http.MethodPut {
		var body struct {
			Revision        string                    `json:"revision"`
			PosterVersionID *uuid.UUID                `json:"poster_version_id"`
			Subtitles       *[]storage.VideoSubtitles `json:"subtitles"`
		}
		if !decode(w, r, &body, 32<<10) {
			return
		}
		// The request replaces everything, so a forgotten list is an error.
		if body.Subtitles == nil {
			failure(w, storage.ErrInvalid)
			return
		}
		if a.privateFilesDir == "" {
			problem(w, http.StatusServiceUnavailable, "media-store", "Private file storage is not configured.")
			return
		}
		proposed := storage.VideoCompanions{Revision: body.Revision, PosterVersionID: body.PosterVersionID, Subtitles: *body.Subtitles}
		if err = a.store.AuthorizeVideoCompanionsChange(r.Context(), a.siteID, id, p.UserID, proposed, p.Access); errors.Is(err, storage.ErrForbidden) {
			problem(w, http.StatusForbidden, "forbidden", "Changing video companions requires access to the companion files in this garden, and publishing rights on every live page showing this video.")
			return
		} else if err != nil {
			videoFailure(w, err)
			return
		}
		companions, err = downloads.SaveVideoCompanions(r.Context(), a.privateFilesDir, a.store, a.siteID, id, proposed)
	} else {
		companions, err = a.store.VideoCompanions(r.Context(), a.siteID, id)
	}
	if err != nil {
		videoFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, companions)
}

func videoFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, mp4.ErrUnsupported):
		// The reason names what browsers cannot play.
		problem(w, http.StatusUnprocessableEntity, "video-format", err.Error()+".")
	case errors.Is(err, storage.ErrVideoPoster):
		problem(w, http.StatusUnprocessableEntity, "video-poster", "Choose an image whose inline rendition is approved as the poster.")
	case errors.Is(err, storage.ErrVideoSubtitles):
		problem(w, http.StatusUnprocessableEntity, "video-subtitles", "Subtitles must be UTF-8 WebVTT (.vtt) files of at most 2 MiB with at least one timed cue.")
	default:
		failure(w, err)
	}
}
