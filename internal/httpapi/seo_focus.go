package httpapi

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/http"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

func (a *API) articleSEOFocus(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if r.Method != http.MethodPut {
		a.sessionSEORead(w, r, p, "getArticleSEOFocus")
		return
	}
	item, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if item.TypeID == storage.SectionTypeID(a.siteID) {
		failure(w, storage.ErrNotFound)
		return
	}
	ctx := r.Context()
	if r.Method != http.MethodPut {
		focus, err := a.store.ArticleSEOFocus(ctx, a.siteID, item.ContentID, p.UserID)
		writeSEOFocus(w, focus, err)
		return
	}
	if !p.Allows(access.Edit, item.Locale, item.ContentID) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot edit draft SEO focus.")
		return
	}
	expected, ok := requiredVersion(w, r, 0, "SEO focus")
	if !ok {
		return
	}
	var input struct {
		Phrases []*string       `json:"phrases"`
		Related json.RawMessage `json:"related"`
	}
	// The largest valid selection fits even when a client emits ASCII
	// letters as six-byte JSON Unicode escapes.
	if !decode(w, r, &input, 320<<10) {
		return
	}
	primary, ok := focusPhraseStrings(input.Phrases)
	if !ok {
		problem(w, http.StatusBadRequest, "json", "Supply phrases as an array of strings.")
		return
	}
	// Older clients edit the primary phrase and its variants only. An
	// explicitly empty related array clears related targets in the same write.
	if input.Related == nil {
		focus, err := a.store.SetArticleSEOFocus(ctx, a.siteID, item.ContentID, p.UserID, expected, primary)
		writeSEOFocus(w, focus, err)
		return
	}
	var related [][]*string
	if err := jsonv2.Unmarshal(input.Related, &related); err != nil || related == nil {
		problem(w, http.StatusBadRequest, "json", "Supply related phrases as an array of phrase groups.")
		return
	}
	groups := storage.SEOFocusGroups{Phrases: primary}
	for _, raw := range related {
		phrases, ok := focusPhraseStrings(raw)
		if !ok {
			problem(w, http.StatusBadRequest, "json", "Supply each related phrase group as an array of strings.")
			return
		}
		groups.Related = append(groups.Related, phrases)
	}
	focus, err := a.store.SetArticleSEOFocusGroups(ctx, a.siteID, item.ContentID, p.UserID, expected, groups)
	writeSEOFocus(w, focus, err)
}

func focusPhraseStrings(raw []*string) ([]string, bool) {
	if raw == nil {
		return nil, false
	}
	phrases := make([]string, len(raw))
	for i, p := range raw {
		if p == nil {
			return nil, false
		}
		phrases[i] = *p
	}
	return phrases, true
}

func writeSEOFocus(w http.ResponseWriter, focus storage.SEOFocus, err error) {
	status := http.StatusOK
	switch {
	case errors.Is(err, storage.ErrForbidden):
		failure(w, storage.ErrNotFound)
		return
	case errors.Is(err, storage.ErrConflict):
		status = http.StatusPreconditionFailed
	case err != nil:
		failure(w, err)
		return
	}
	if focus.Phrases == nil {
		focus.Phrases = []string{}
	}
	w.Header().Set("ETag", versionTag(focus.Version))
	writeJSON(w, status, focus)
}
