package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

type writingGuideResponse struct {
	Locale          string `json:"locale"`
	RequestedLocale string `json:"requested_locale,omitempty"`
	Instructions    string `json:"instructions"`
	Version         int64  `json:"version"`
}

func writingGuideStale(w http.ResponseWriter) {
	problem(w, http.StatusPreconditionFailed, "writing_guide_stale", "The writing guide changed. Review the current guide before continuing.")
}

func (a *API) writingGuide(w http.ResponseWriter, r *http.Request, p access.Principal) {
	operator := p.Allows(access.Settings, "", uuid.Nil)
	if !operator && (r.Method == http.MethodPut || !a.canUseAssistant(p)) {
		problem(w, http.StatusForbidden, "forbidden", "Your account cannot access this writing guide.")
		return
	}
	rawLocale := r.PathValue("locale")
	locale, err := storage.CanonicalLocale(rawLocale)
	if err != nil || locale == "und" {
		problem(w, http.StatusUnprocessableEntity, "writing_guide_locale", "Use a valid BCP 47 language tag.")
		return
	}
	var guide storage.EditorialWritingGuide
	if r.Method == http.MethodPut {
		version, ok := requiredVersion(w, r, 0, "writing guide")
		if !ok {
			return
		}
		var in struct {
			Instructions *string `json:"instructions"`
		}
		// JSON may escape every byte of a 4096-byte guide into six bytes.
		if !decode(w, r, &in, 32<<10) {
			return
		}
		if in.Instructions == nil {
			failure(w, storage.ErrInvalid)
			return
		}
		guide, err = a.store.SetEditorialWritingGuide(r.Context(), a.siteID, p.UserID, locale, *in.Instructions, version)
	} else {
		if !operator && !a.canReadWritingGuide(w, r, p, locale) {
			return
		}
		guide, err = a.store.EditorialWritingGuide(r.Context(), a.siteID, locale)
	}
	switch {
	case errors.Is(err, storage.ErrConflict):
		writingGuideStale(w)
	case errors.Is(err, storage.ErrForbidden):
		problem(w, http.StatusForbidden, "forbidden", "Managing writing guides requires a current site-wide operator grant.")
	case err != nil:
		failure(w, err)
	default:
		response := writingGuideResponse{Locale: guide.Locale, Instructions: guide.Instructions, Version: guide.Version}
		if rawLocale != guide.Locale {
			response.RequestedLocale = rawLocale
		}
		w.Header().Set("ETag", versionTag(guide.Version))
		writeJSON(w, http.StatusOK, response)
	}
}

func (a *API) canReadWritingGuide(w http.ResponseWriter, r *http.Request, p access.Principal, locale string) bool {
	if p.Allows(access.Content, locale, p.ContentID) && p.Allows(access.ReadDraft, locale, p.ContentID) {
		if p.ContentID == uuid.Nil {
			return true
		}
		// Resolve the restricted article even when the grant has no explicit
		// locale. The requested locale alone cannot prove the scope.
		status, err := a.store.ContentStatus(r.Context(), a.siteID, p.ContentID)
		if err != nil && !errors.Is(err, storage.ErrNotFound) {
			failure(w, err)
			return false
		}
		if err == nil && !status.Trashed && status.Locale == locale {
			return true
		}
	}
	problem(w, http.StatusForbidden, "forbidden", "Your account cannot access this writing guide.")
	return false
}

type writingGuideSelection struct {
	WritingGuideVersion json.RawMessage `json:"writing_guide_version"`
}

// Omission preserves the caller's existing disclosure. A selected version must
// still be current immediately before inference and before returning proposals.
func (a *API) selectedWritingGuide(w http.ResponseWriter, r *http.Request, locale string, selected writingGuideSelection) (string, bool) {
	if selected.WritingGuideVersion == nil {
		return "", true
	}
	raw := string(selected.WritingGuideVersion)
	version, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || version < 0 || strconv.FormatInt(version, 10) != raw {
		problem(w, http.StatusUnprocessableEntity, "writing_guide_version", "Supply a nonnegative integer writing guide version.")
		return "", false
	}
	guide, err := a.store.EditorialWritingGuide(r.Context(), a.siteID, locale)
	if err != nil {
		failure(w, err)
		return "", false
	}
	if guide.Version != version {
		writingGuideStale(w)
		return "", false
	}
	return guide.Instructions, true
}
