package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"time"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

func (a *API) mediaRights(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !operatorMedia(w, p) {
		return
	}
	version, ok := pathID(w, r)
	if !ok {
		return
	}
	query, ok := mediaRightsQuery(w, r, "territory")
	if !ok {
		return
	}
	territory := rightsTerritory(query)
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		rights, err := a.store.MediaVersionRights(r.Context(), a.siteID, version, territory)
		if err != nil {
			mediaRightsFailure(w, err)
			return
		}
		sendMediaRights(w, rights)
		return
	}
	expected, ok := mediaRightsCondition(w, r)
	if !ok {
		return
	}
	var terms storage.MediaRightsTerms
	if !decode(w, r, &terms, 20<<10) {
		return
	}
	rights, err := a.store.SaveMediaVersionRights(r.Context(), storage.SaveMediaRightsInput{
		SiteID: a.siteID, VersionID: version, ActorID: p.UserID, Territory: territory,
		ExpectedRevision: expected, MediaRightsTerms: terms,
	})
	if errors.Is(err, storage.ErrConflict) && rights.Revision != expected {
		w.Header().Set("ETag", versionTag(rights.Revision))
		problem(w, http.StatusPreconditionFailed, "stale", "These rights terms changed. Reload the current terms before saving.")
		return
	}
	if err != nil {
		mediaRightsFailure(w, err)
		return
	}
	sendMediaRights(w, rights)
}

func sendMediaRights(w http.ResponseWriter, rights storage.MediaRights) {
	w.Header().Set("ETag", versionTag(rights.Revision))
	writeJSON(w, http.StatusOK, rights)
}

func mediaRightsCondition(w http.ResponseWriter, r *http.Request) (int64, bool) {
	return requiredVersion(w, r, 0, "media rights")
}

func (a *API) mediaRightsHistory(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !operatorMedia(w, p) {
		return
	}
	version, ok := pathID(w, r)
	if !ok {
		return
	}
	query, ok := mediaRightsQuery(w, r, "territory", "before", "limit")
	if !ok {
		return
	}
	limit, ok := mediaRightsLimit(w, query)
	if !ok {
		return
	}
	var before int64
	if query.Has("before") {
		before, ok = revisionNumber(query.Get("before"))
		if !ok {
			mediaRightsFailure(w, storage.ErrInvalid)
			return
		}
	}
	items, err := a.store.MediaRightsHistory(r.Context(), a.siteID, version, rightsTerritory(query), before, limit+1)
	if err != nil {
		mediaRightsFailure(w, err)
		return
	}
	page := struct {
		Items []storage.MediaRights `json:"items"`
		Next  int64                 `json:"next,omitempty"`
	}{Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		page.Next = items[limit-1].Revision
	}
	writeJSON(w, http.StatusOK, page)
}

func (a *API) expiringMediaRights(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !operatorMedia(w, p) {
		return
	}
	query, ok := mediaRightsQuery(w, r, "territory", "after", "from", "to", "limit")
	if !ok {
		return
	}
	window, ok := a.expiryRange(w, query)
	if !ok {
		return
	}
	items, err := a.store.ExpiringMediaRights(r.Context(), window)
	if err != nil {
		mediaRightsFailure(w, err)
		return
	}
	writeExpiryPage(w, items, window.Limit-1, func(last storage.MediaRights) storage.MediaRightsCursor {
		return storage.MediaRightsCursor{ExpiresAt: *last.ExpiresAt, VersionID: last.VersionID, Territory: last.Territory}
	})
}

// Operators can inspect every license record. The editorial report exposes
// only shared media actually used by editions the account can read.
func (a *API) editorialMediaExpiry(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.ReadDraft, p.Locale, p.ContentID) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot review editorial media rights.")
		return
	}
	query, ok := mediaRightsQuery(w, r, "territory", "after", "from", "to", "limit", "scope")
	if !ok {
		return
	}
	stage := query.Get("scope")
	switch stage {
	case "":
		stage = "draft"
	case "draft", "scheduled", "public":
	default:
		problem(w, http.StatusBadRequest, "reference-usage-query", "Choose draft, scheduled, or public usage.")
		return
	}
	window, ok := a.expiryRange(w, query)
	if !ok {
		return
	}
	items, err := a.store.ExpiringEditorialMediaRights(r.Context(), window, scope(p), stage)
	if err != nil {
		mediaRightsFailure(w, err)
		return
	}
	writeExpiryPage(w, items, window.Limit-1, func(last storage.EditorialMediaExpiry) storage.MediaRightsCursor {
		return storage.MediaRightsCursor{ExpiresAt: last.ExpiresAt, VersionID: last.VersionID, Territory: last.Territory}
	})
}

// Both reports use the same half-open UTC interval and stable keyset cursor.
func (a *API) expiryRange(w http.ResponseWriter, query url.Values) (storage.MediaRightsRange, bool) {
	from, fromErr := time.Parse(time.RFC3339Nano, query.Get("from"))
	to, toErr := time.Parse(time.RFC3339Nano, query.Get("to"))
	if fromErr != nil || toErr != nil {
		mediaRightsFailure(w, storage.ErrMediaRightsInterval)
		return storage.MediaRightsRange{}, false
	}
	limit, ok := mediaRightsLimit(w, query)
	if !ok {
		return storage.MediaRightsRange{}, false
	}
	var after *storage.MediaRightsCursor
	if query.Has("after") {
		raw := query.Get("after")
		if len(raw) > 256 {
			mediaRightsFailure(w, storage.ErrInvalid)
			return storage.MediaRightsRange{}, false
		}
		decoded, err := base64.RawURLEncoding.DecodeString(raw)
		if err != nil || json.Unmarshal(decoded, &after) != nil || after == nil {
			mediaRightsFailure(w, storage.ErrInvalid)
			return storage.MediaRightsRange{}, false
		}
	}
	return storage.MediaRightsRange{
		SiteID: a.siteID, From: from, To: to, Territory: query.Get("territory"), After: after, Limit: limit + 1,
	}, true
}

func writeExpiryPage[T any](w http.ResponseWriter, items []T, limit int, cursorOf func(T) storage.MediaRightsCursor) {
	page := struct {
		Items []T    `json:"items"`
		Next  string `json:"next,omitempty"`
	}{Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		cursor, err := json.Marshal(cursorOf(items[limit-1]))
		if err != nil {
			failure(w, err)
			return
		}
		page.Next = base64.RawURLEncoding.EncodeToString(cursor)
	}
	writeJSON(w, http.StatusOK, page)
}

func mediaRightsQuery(w http.ResponseWriter, r *http.Request, keys ...string) (url.Values, bool) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		mediaRightsFailure(w, storage.ErrInvalid)
		return nil, false
	}
	for key, values := range query {
		if len(values) != 1 || values[0] == "" || !slices.Contains(keys, key) {
			mediaRightsFailure(w, storage.ErrInvalid)
			return nil, false
		}
	}
	if territory := query.Get("territory"); territory != "" && !storage.ValidMediaRightsTerritory(territory) {
		problem(w, http.StatusUnprocessableEntity, "media-rights-territory", "Use GLOBAL or a two-letter uppercase territory code.")
		return nil, false
	}
	return query, true
}

func rightsTerritory(query url.Values) string {
	if territory := query.Get("territory"); territory != "" {
		return territory
	}
	return "GLOBAL"
}

func mediaRightsLimit(w http.ResponseWriter, query url.Values) (int, bool) {
	if !query.Has("limit") {
		return 50, true
	}
	limit, valid := revisionNumber(query.Get("limit"))
	if !valid || limit > 100 {
		mediaRightsFailure(w, storage.ErrInvalid)
		return 0, false
	}
	return int(limit), true
}

func mediaRightsFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, storage.ErrMediaRightsInterval):
		problem(w, http.StatusUnprocessableEntity, "media-rights-interval", "Use valid times with at most six fractional digits. The end must follow the start. Expiration reports cover up to 366 days.")
	case errors.Is(err, storage.ErrMediaRightsForbidden):
		problem(w, http.StatusForbidden, "forbidden", "Managing media rights requires an administrator.")
	case errors.Is(err, storage.ErrInvalid):
		problem(w, http.StatusUnprocessableEntity, "media-rights-invalid", "Check the rights text, territory, and pagination fields.")
	default:
		failure(w, err)
	}
}
