package httpapi

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"
	"pressprout/internal/access"
	"pressprout/internal/storage"
)

// The desk's numbered article list: GET /api/v1/content with page selects
// this mode, and GET /api/v1/content/filters returns the counts of its status
// views and the choices of its filters. Both apply the same grant scope as
// the keyset list.

const defaultLibraryPageSize = 20

// librarySingle returns a query parameter given at most once.
func librarySingle(query url.Values, name string) (string, bool) {
	values := query[name]
	if len(values) > 1 {
		return "", false
	}
	if len(values) == 0 {
		return "", true
	}
	return values[0], true
}

// libraryScope narrows the caller's grant by the type and locale filters.
// The second result is false when the locale filter lies outside a locale
// grant, so the list is empty rather than an error.
func libraryScope(w http.ResponseWriter, query url.Values, p access.Principal) (storage.EditorialScope, bool, bool) {
	grant := scope(p)
	typeKey, ok := librarySingle(query, "type_key")
	if !ok || (typeKey != "" && storage.ValidateEditorialTypeKey(typeKey) != nil) {
		failure(w, storage.ErrInvalid)
		return grant, false, false
	}
	grant.TypeKey = typeKey
	value, ok := librarySingle(query, "locale")
	if !ok {
		failure(w, storage.ErrInvalid)
		return grant, false, false
	}
	if value == "" {
		return grant, true, true
	}
	locale, err := storage.CanonicalLocale(value)
	if err != nil {
		failure(w, err)
		return grant, false, false
	}
	if grant.Locale != "" && grant.Locale != locale {
		return grant, false, true
	}
	grant.Locale = locale
	return grant, true, true
}

func libraryUUID(query url.Values, name string) (uuid.UUID, bool) {
	value, ok := librarySingle(query, name)
	if !ok {
		return uuid.Nil, false
	}
	if value == "" {
		return uuid.Nil, true
	}
	id, err := uuid.Parse(value)
	return id, err == nil && id != uuid.Nil
}

func libraryNumber(query url.Values, name string, fallback, low, high int) (int, bool) {
	value, ok := librarySingle(query, name)
	if !ok {
		return 0, false
	}
	if value == "" {
		return fallback, true
	}
	number, err := strconv.Atoi(value)
	return number, err == nil && number >= low && number <= high
}

// contentLibrary serves one numbered page. The caller has already passed the
// draft-reading check of the list endpoint.
func (a *API) contentLibrary(w http.ResponseWriter, r *http.Request, p access.Principal, query url.Values) {
	for _, keyset := range []string{"after", "limit", "state"} {
		if _, present := query[keyset]; present {
			problem(w, http.StatusBadRequest, "query", "Numbered pages use page and per_page instead of after, limit and state.")
			return
		}
	}
	page, ok := libraryNumber(query, "page", 1, 1, storage.MaxLibraryOffset)
	if !ok {
		problem(w, http.StatusBadRequest, "page", "Invalid page number.")
		return
	}
	perPage, ok := libraryNumber(query, "per_page", defaultLibraryPageSize, 1, storage.MaxLibraryPageSize)
	if !ok {
		problem(w, http.StatusBadRequest, "limit", "Invalid page size.")
		return
	}
	offset := (page - 1) * perPage
	if offset > storage.MaxLibraryOffset {
		problem(w, http.StatusBadRequest, "page", "Invalid page number.")
		return
	}
	status, ok := librarySingle(query, "status")
	if !ok || !storage.ValidLibraryStatus(status) {
		failure(w, storage.ErrInvalid)
		return
	}
	if status == storage.LibraryTrash && !p.Allows(access.Publish, p.Locale, p.ContentID) {
		problem(w, 403, "forbidden", "Viewing Trash requires publication access.")
		return
	}
	search, ok := librarySingle(query, "q")
	if !ok {
		failure(w, storage.ErrInvalid)
		return
	}
	if search != "" {
		if status == storage.LibraryTrash {
			problem(w, 422, "invalid", "Draft search is available for active articles.")
			return
		}
		if err := storage.ValidateSearchQuery(search); err != nil {
			problem(w, 422, "search-query", "Enter up to eight complete words within 256 UTF-8 bytes.")
			return
		}
	}
	owner, ok := libraryUUID(query, "author")
	if !ok {
		failure(w, storage.ErrInvalid)
		return
	}
	term, ok := libraryUUID(query, "category")
	if !ok {
		failure(w, storage.ErrInvalid)
		return
	}
	month, ok := librarySingle(query, "month")
	if !ok {
		failure(w, storage.ErrInvalid)
		return
	}
	if month != "" {
		if _, _, err := storage.LibraryMonthRange(month); err != nil {
			failure(w, err)
			return
		}
	}
	orderBy, ok := librarySingle(query, "orderby")
	if !ok || (orderBy != "" && orderBy != storage.LibraryByDate && orderBy != storage.LibraryByTitle && orderBy != storage.LibraryByAuthor) {
		failure(w, storage.ErrInvalid)
		return
	}
	order, ok := librarySingle(query, "order")
	if !ok || (order != "" && order != "asc" && order != "desc") {
		failure(w, storage.ErrInvalid)
		return
	}
	// Dates read newest first; names read from A.
	descending := order == "desc" || (order == "" && (orderBy == "" || orderBy == storage.LibraryByDate))
	grant, visible, ok := libraryScope(w, query, p)
	if !ok {
		return
	}
	result := storage.ContentLibraryPage{Items: []storage.ContentLibraryItem{}}
	if visible {
		var err error
		result, err = a.store.ContentLibrary(r.Context(), storage.ContentLibraryQuery{Scope: grant, Status: status, ActorID: p.UserID,
			OwnerID: owner, TermID: term, Month: month, Search: search, OrderBy: orderBy, Descending: descending,
			Offset: offset, Limit: perPage})
		if err != nil {
			failure(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": result.Items, "total": result.Total, "page": page, "per_page": perPage})
}

// contentLibraryFilters returns the view counts and filter choices for the
// list with the given type and locale filters.
func (a *API) contentLibraryFilters(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.ReadDraft, p.Locale, p.ContentID) {
		problem(w, 403, "forbidden", "This account cannot read drafts.")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		problem(w, 400, "query", "Invalid query encoding.")
		return
	}
	grant, visible, ok := libraryScope(w, query, p)
	if !ok {
		return
	}
	countTrash := p.Allows(access.Publish, p.Locale, p.ContentID)
	if !visible {
		empty := storage.ContentLibraryFilters{Authors: []storage.LibraryAuthor{}, Months: []string{}, Locales: []string{},
			Categories: []storage.LibraryCategory{}}
		if countTrash {
			empty.Counts.Trash = new(int64)
		}
		writeJSON(w, http.StatusOK, empty)
		return
	}
	filters, err := a.store.ContentLibraryFilters(r.Context(), grant, p.UserID, countTrash)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, filters)
}
