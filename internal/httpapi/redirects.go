package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) articleRedirects(w http.ResponseWriter, r *http.Request, p access.Principal) {
	state, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if !p.Access.Item(access.SEO, storage.TargetOf(state)) {
		problem(w, http.StatusForbidden, "forbidden", "Managing redirects requires the SEO capability.")
		return
	}
	hostID := state.GardenID
	if hostID == uuid.Nil {
		hostID = a.hostID
	}
	hostRoot, err := a.store.HostIsRoot(r.Context(), a.siteID, hostID)
	if err != nil {
		failure(w, err)
		return
	}
	locale := a.articleRedirectLocale(p, state)
	// A translator limited to a language manages only the paths the garden's layout gives it.
	var layout storage.LanguageLayout
	if locale != "" {
		if layout, err = a.store.LanguageLayout(r.Context(), a.siteID, hostID); err != nil {
			failure(w, err)
			return
		}
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		after, limit, ok := articleRedirectPageParams(w, r.URL.RawQuery, layout, locale, hostRoot)
		if !ok {
			return
		}
		page, err := a.store.ArticleRedirects(r.Context(), a.siteID, hostID, state.ContentID, locale, after, limit)
		if err != nil {
			failure(w, err)
			return
		}
		w.Header().Set("ETag", versionTag(page.Version))
		writeJSON(w, http.StatusOK, page)
		return
	}
	change, ok := readArticleRedirectMutation(w, r, layout, locale, state.Version, hostRoot)
	if !ok {
		return
	}
	writeRedirect := a.store.SetArticleRedirect
	if change.CreateOnly {
		writeRedirect = a.store.AddArticleRedirect
	}
	version, err := writeRedirect(r.Context(), storage.PublicationChange{
		SiteID: a.siteID, ContentID: state.ContentID, ActorID: p.UserID, ExpectedVersion: change.ExpectedVersion,
	}, hostID, change.Path, change.Status)
	if errors.Is(err, storage.ErrArticleRedirectExists) {
		problem(w, 409, "redirect-exists", "Use Change status to edit this redirect.")
		return
	}
	if errors.Is(err, storage.ErrConflict) {
		current, readErr := a.store.ContentStatus(r.Context(), a.siteID, state.ContentID)
		if readErr != nil {
			failure(w, readErr)
			return
		}
		if current.Version != change.ExpectedVersion {
			staleArticleRedirect(w, current.Version)
			return
		}
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(version))
	writeJSON(w, http.StatusOK, struct {
		Version int64 `json:"version"`
	}{Version: version})
}

func (a *API) articleRedirectLocale(p access.Principal, state storage.ContentStatus) string {
	if p.Access.Place(access.SEO, a.gardenPlace(state.GardenID)) {
		return ""
	}
	return state.Locale
}

func articleRedirectPageParams(w http.ResponseWriter, rawQuery string, layout storage.LanguageLayout, locale string, hostRoot bool) (after string, limit int, ok bool) {
	query, err := url.ParseQuery(rawQuery)
	if err != nil || len(query["limit"]) > 1 || len(query["after"]) > 1 {
		problem(w, http.StatusBadRequest, "query", "Invalid redirect pagination query.")
		return "", 0, false
	}
	limit = 50
	if query.Has("limit") {
		limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil || limit < 1 || limit > 100 {
			problem(w, http.StatusBadRequest, "limit", "Invalid page size.")
			return "", 0, false
		}
	}
	if query.Has("after") {
		after, err = storage.NormalizeArticleRedirectPathForHost(query.Get("after"), hostRoot)
		if err != nil {
			problem(w, http.StatusBadRequest, "cursor", "Invalid redirect page cursor.")
			return "", 0, false
		}
		if !articleRedirectPathInLocale(layout, after, locale) {
			problem(w, http.StatusForbidden, "forbidden", "This account can manage redirect paths in the article's locale only.")
			return "", 0, false
		}
	}
	return after, limit, true
}

type articleRedirectMutation struct {
	CreateOnly      bool
	Path            string
	Status          int
	ExpectedVersion int64
}

func readArticleRedirectMutation(w http.ResponseWriter, r *http.Request, layout storage.LanguageLayout, locale string, version int64, hostRoot bool) (articleRedirectMutation, bool) {
	var input struct {
		Path            string `json:"path"`
		ExpectedVersion int64  `json:"expected_version"`
	}
	var status int
	var createOnly bool
	if r.Method == http.MethodDelete {
		if !decode(w, r, &input, 8<<10) {
			return articleRedirectMutation{}, false
		}
	} else {
		var update struct {
			CreateOnly      bool   `json:"create_only"`
			Path            string `json:"path"`
			ExpectedVersion int64  `json:"expected_version"`
			Status          int    `json:"status"`
		}
		if !decode(w, r, &update, 8<<10) {
			return articleRedirectMutation{}, false
		}
		if !storage.ValidArticleRedirectStatus(update.Status) {
			problem(w, http.StatusUnprocessableEntity, "redirect-status", "Choose status 301, 302, 307, or 308.")
			return articleRedirectMutation{}, false
		}
		status = update.Status
		createOnly = update.CreateOnly
		input.Path, input.ExpectedVersion = update.Path, update.ExpectedVersion
	}
	var path string
	var err error
	if r.Method == http.MethodDelete {
		path, err = storage.NormalizeWordPressRedirectTarget(input.Path)
	} else {
		path, err = storage.NormalizeArticleRedirectPathForHost(input.Path, hostRoot)
	}
	if err != nil {
		if errors.Is(err, storage.ErrReservedPath) {
			problem(w, http.StatusUnprocessableEntity, "reserved-path", storage.ReservedPathMessage)
			return articleRedirectMutation{}, false
		}
		problem(w, http.StatusUnprocessableEntity, "redirect-path", "Enter a usable local route path.")
		return articleRedirectMutation{}, false
	}
	if !articleRedirectPathInLocale(layout, path, locale) {
		problem(w, http.StatusForbidden, "forbidden", "This account can manage redirect paths in the article's locale only.")
		return articleRedirectMutation{}, false
	}
	if input.ExpectedVersion < 1 {
		problem(w, http.StatusUnprocessableEntity, "redirect-version", "Supply a positive expected_version.")
		return articleRedirectMutation{}, false
	}
	if input.ExpectedVersion != version {
		staleArticleRedirect(w, version)
		return articleRedirectMutation{}, false
	}
	return articleRedirectMutation{Path: path, Status: status, CreateOnly: createOnly, ExpectedVersion: input.ExpectedVersion}, true
}

func articleRedirectPathInLocale(layout storage.LanguageLayout, path, locale string) bool {
	if locale == "" {
		return true
	}
	return layout.Fits(path, locale)
}

func staleArticleRedirect(w http.ResponseWriter, version int64) {
	w.Header().Set("ETag", versionTag(version))
	problem(w, http.StatusPreconditionFailed, "stale", "This version has changed. Reload it before saving again.")
}
