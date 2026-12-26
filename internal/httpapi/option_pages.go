package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func canManageFieldGroups(w http.ResponseWriter, p access.Principal) bool {
	if p.Access.Site(access.Settings) {
		return true
	}
	problem(w, http.StatusForbidden, "forbidden", "Managing these fields requires a site-wide operator grant.")
	return false
}

func (a *API) listOptionPages(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Managing option pages requires settings access.")
		return
	}
	after, limit, ok := fieldGroupWindow(w, r)
	if !ok {
		return
	}
	items, err := a.store.ListOptionPages(r.Context(), a.siteID, after, limit+1)
	if err != nil {
		failure(w, err)
		return
	}
	var next string
	if len(items) > limit {
		items, next = items[:limit], items[limit-1].Key
	}
	writeJSON(w, http.StatusOK, struct {
		Items []storage.OptionPageSummary `json:"items"`
		Next  string                      `json:"next,omitempty"`
	}{items, next})
}

func fieldGroupWindow(w http.ResponseWriter, r *http.Request) (string, int, bool) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["after"]) > 1 || len(query["limit"]) > 1 {
		problem(w, http.StatusBadRequest, "pagination", "Invalid field group pagination.")
		return "", 0, false
	}
	for key := range query {
		if key != "after" && key != "limit" {
			problem(w, http.StatusBadRequest, "pagination", "Use after and limit to select a page.")
			return "", 0, false
		}
	}
	after := query.Get("after")
	if query.Has("after") && !storage.ValidOptionPageKey(after) {
		problem(w, http.StatusBadRequest, "cursor", "Invalid field group key cursor.")
		return "", 0, false
	}
	limit := 25
	if query.Has("limit") {
		limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil || limit < 1 || limit > 100 {
			problem(w, http.StatusBadRequest, "limit", "Choose a page size between 1 and 100.")
			return "", 0, false
		}
	}
	return after, limit, true
}

func (a *API) optionEdition(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Managing these fields requires settings access.")
		return
	}
	key, locale := r.PathValue("key"), r.PathValue("locale")
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		if r.URL.ForceQuery && r.URL.RawQuery == "" {
			problem(w, http.StatusBadRequest, "query", "Select the option page and locale in its path.")
			return
		}
		query, qErr := url.ParseQuery(r.URL.RawQuery)
		if qErr != nil {
			problem(w, http.StatusBadRequest, "query", "Select the option page and locale in its path.")
			return
		}
		for qKey := range query {
			if qKey != "garden" && qKey != "garden_id" {
				problem(w, http.StatusBadRequest, "query", "Select the option page and locale in its path.")
				return
			}
		}
	}
	gardenID, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	var allowed bool
	if gardenID == uuid.Nil {
		allowed = p.Access.Site(access.Settings)
	} else {
		allowed = p.Access.Place(access.Settings, storage.PlaceIn(gardenID))
	}
	if !allowed {
		problem(w, http.StatusForbidden, "forbidden", "Managing option values in this garden requires settings access.")
		return
	}
	var edition storage.OptionPageEdition
	var err error
	switch r.Method {
	case http.MethodPut:
		edit, ok := a.readFieldEditionEdit(w, r)
		if !ok {
			return
		}
		edition, err = a.store.SaveOptionEditionInGarden(r.Context(), a.siteID, gardenID, p.UserID, edit.session, key, locale, edit.version, edit.schema, edit.values)
		if errors.Is(err, storage.ErrConflict) {
			problem(w, http.StatusConflict, "option-version", "The page definition or this language edition changed. Reload before saving.")
			return
		}
	case http.MethodDelete:
		schema, version, ok := optionPrecondition(w, r)
		if !ok {
			return
		}
		if schema < 1 || version < 1 {
			problem(w, http.StatusPreconditionFailed, "stale", "This garden has no saved option override to reset.")
			return
		}
		digest, ok := a.requestSessionDigest(w, r)
		if !ok {
			return
		}
		edition, err = a.store.DeleteOptionEditionInGarden(r.Context(), a.siteID, gardenID, p.UserID, digest, key, locale, version)
		if errors.Is(err, storage.ErrConflict) {
			problem(w, http.StatusConflict, "option-version", "The page definition or this language edition changed. Reload before resetting.")
			return
		}
	default:
		edition, err = a.store.OptionEditionInGarden(r.Context(), a.siteID, gardenID, key, locale)
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", optionTag(edition.Page.Version, edition.Version))
	writeJSON(w, http.StatusOK, edition)
}

// Both an updated definition and a competing save invalidate the editor's
// form. The store rechecks this session while holding its write locks.
type fieldEditionEdit struct {
	schema, version int64
	session         [32]byte
	values          []storage.FieldValue
}

func (a *API) readFieldEditionEdit(w http.ResponseWriter, r *http.Request) (fieldEditionEdit, bool) {
	schema, version, ok := optionPrecondition(w, r)
	if !ok {
		return fieldEditionEdit{}, false
	}
	var input struct {
		Values []storage.FieldValue `json:"values"`
	}
	if !decode(w, r, &input, storage.MaxFieldsDocumentBytes+1024) {
		return fieldEditionEdit{}, false
	}
	if input.Values == nil {
		problem(w, http.StatusBadRequest, "json", "Supply a values array.")
		return fieldEditionEdit{}, false
	}
	digest, ok := a.requestSessionDigest(w, r)
	if !ok {
		return fieldEditionEdit{}, false
	}
	return fieldEditionEdit{schema, version, digest, input.Values}, true
}

func (a *API) requestSessionDigest(w http.ResponseWriter, r *http.Request) ([32]byte, bool) {
	cookie, err := r.Cookie(a.cookie)
	if err != nil {
		failure(w, access.ErrCredentials)
		return [32]byte{}, false
	}
	digest, err := sessionDigest(cookie.Value)
	if err != nil {
		failure(w, err)
		return [32]byte{}, false
	}
	return digest, true
}

// The representation contains the field definition and the locale's values.
// A schema edit must invalidate a form even if nobody has touched its values.
func optionTag(schema, edition int64) string {
	return `"` + strconv.FormatInt(schema, 10) + "." + strconv.FormatInt(edition, 10) + `"`
}

func optionPrecondition(w http.ResponseWriter, r *http.Request) (schema, edition int64, ok bool) {
	headers := r.Header.Values("If-Match")
	if len(headers) == 0 {
		problem(w, http.StatusPreconditionRequired, "precondition-required", "Supply the edition ETag in If-Match.")
		return
	}
	if len(headers) == 1 && len(headers[0]) >= 5 && len(headers[0]) <= 41 {
		raw := headers[0]
		if a, b, split := strings.Cut(raw[1:len(raw)-1], "."); split {
			schema, e1 := strconv.ParseInt(a, 10, 64)
			edition, e2 := strconv.ParseInt(b, 10, 64)
			if e1 == nil && e2 == nil && schema > 0 && edition >= 0 && raw == optionTag(schema, edition) {
				return schema, edition, true
			}
		}
	}
	problem(w, http.StatusPreconditionFailed, "stale", "Supply one strong edition ETag.")
	return 0, 0, false
}
