package httpapi

import (
	"errors"
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) articleSEOFocus(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if r.Method == http.MethodPut {
		a.sessionSEOWrite(w, r, p, "setArticleSEOFocus")
	} else {
		a.sessionSEORead(w, r, p, "getArticleSEOFocus")
	}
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
