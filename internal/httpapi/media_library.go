package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

// mediaLibraryQuery reads the library filters of GET /media/files:
// view=files (one row per logical file), type, month (YYYY-MM, UTC),
// unattached=1 and a literal filename prefix, besides limit and before.
func mediaLibraryQuery(query url.Values) (storage.MediaLibraryQuery, error) {
	limit, before, err := mediaPage(query)
	if err != nil {
		return storage.MediaLibraryQuery{}, err
	}
	for _, name := range []string{"view", "type", "month", "unattached", "prefix"} {
		if len(query[name]) > 1 {
			return storage.MediaLibraryQuery{}, storage.ErrInvalid
		}
	}
	q := storage.MediaLibraryQuery{Limit: limit + 1, Before: before, Prefix: query.Get("prefix")}
	switch query.Get("view") {
	case "":
	case "files":
		q.Files = true
	default:
		return storage.MediaLibraryQuery{}, storage.ErrInvalid
	}
	if kind := query.Get("type"); kind != "" {
		if !slices.Contains(storage.MediaTypes, kind) {
			return storage.MediaLibraryQuery{}, storage.ErrInvalid
		}
		q.Type = kind
	}
	if month := query.Get("month"); month != "" {
		start, err := time.Parse("2006-01", month)
		if err != nil || start.Format("2006-01") != month {
			return storage.MediaLibraryQuery{}, storage.ErrInvalid
		}
		q.From, q.Until = start, start.AddDate(0, 1, 0)
	}
	switch query.Get("unattached") {
	case "":
	case "1", "true":
		q.Unattached = true
	default:
		return storage.MediaLibraryQuery{}, storage.ErrInvalid
	}
	return q, nil
}

// mediaFileMonths lists the months for the library's date filter.
func (a *API) mediaFileMonths(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !operatorMedia(w, p) {
		return
	}
	months, err := a.store.MediaLibraryMonths(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": months})
}

// deleteMediaFile permanently removes a logical file that nothing references.
func (a *API) deleteMediaFile(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !operatorMedia(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	err := a.store.DeleteMediaFile(r.Context(), a.siteID, id)
	if errors.Is(err, storage.ErrMediaInUse) {
		problem(w, http.StatusConflict, "media-in-use",
			"An article revision or a download package uses a version of this file. Remove those references before deleting it.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// mediaTexts reads or replaces a version's library alt text and caption for
// one content language. Editors start from them when they insert the image;
// every placement keeps its own copy. Operators read and write any version;
// editors who may read drafts read the texts of versions shared with them.
func (a *API) mediaTexts(w http.ResponseWriter, r *http.Request, p access.Principal) {
	operator := p.Allows(access.Operate, "", uuid.Nil)
	if r.Method == http.MethodPut && !operatorMedia(w, p) {
		return
	}
	if !operator && !p.Allows(access.ReadDraft, p.Locale, p.ContentID) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot read drafts.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["locale"]) != 1 {
		problem(w, http.StatusUnprocessableEntity, "locale-required", "Supply one content language in the locale parameter.")
		return
	}
	locale := query.Get("locale")
	w.Header().Set("Cache-Control", "private, no-store")
	if !operator {
		visible, err := a.store.EditorialMediaSummaries(r.Context(), a.siteID, []uuid.UUID{id}, false)
		if err != nil {
			failure(w, err)
			return
		}
		if len(visible) == 0 {
			failure(w, storage.ErrNotFound)
			return
		}
	}
	var result storage.MediaTexts
	if r.Method == http.MethodPut {
		expected, ok := requiredVersion(w, r, 0, "media texts")
		if !ok {
			return
		}
		var input struct {
			Alt     *string `json:"alt"`
			Caption *string `json:"caption"`
		}
		if !decode(w, r, &input, 16<<10) {
			return
		}
		if input.Alt == nil || input.Caption == nil {
			problem(w, http.StatusUnprocessableEntity, "media-texts-required", "Supply alt and caption, using empty strings to clear them.")
			return
		}
		result, err = a.store.SetMediaTexts(r.Context(), a.siteID, id, locale, expected, *input.Alt, *input.Caption)
		if errors.Is(err, storage.ErrConflict) {
			w.Header().Set("ETag", versionTag(result.Revision))
			problem(w, http.StatusPreconditionFailed, "stale", "The alt text or caption changed. Reload them before saving.")
			return
		}
	} else {
		result, err = a.store.GetMediaTexts(r.Context(), a.siteID, id, locale)
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(result.Revision))
	writeJSON(w, http.StatusOK, map[string]any{"version_id": id, "locale": result.Locale, "alt": result.Alt,
		"caption": result.Caption, "revision": result.Revision})
}
