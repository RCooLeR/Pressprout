package contentservice

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type QueryError struct {
	Status           int
	Category, Detail string
}

func (e *QueryError) Error() string                     { return e.Detail }
func problem(status int, category, detail string) error { return &QueryError{status, category, detail} }

type FiltersQuery struct {
	TypeID                       uuid.UUID
	TypeKey, Locale, FilterAfter string
	TypeKeys                     []string
}
type ListQuery struct {
	FiltersQuery
	Numbered      bool
	Page, PerPage int
	After         uuid.UUID
	Limit         int
	State, Search string
	Searching     bool
	Library       storage.ContentLibraryQuery
}

func single(values url.Values, name string) (string, bool) {
	v := values[name]
	if len(v) > 1 {
		return "", false
	}
	if len(v) == 0 {
		return "", true
	}
	return v[0], true
}
func number(values url.Values, name string, fallback, low, high int) (int, bool) {
	v, ok := single(values, name)
	if !ok {
		return 0, false
	}
	if v == "" {
		return fallback, true
	}
	n, err := strconv.Atoi(v)
	return n, err == nil && n >= low && n <= high
}
func optionalID(values url.Values, name string) (uuid.UUID, bool) {
	v, ok := single(values, name)
	if !ok {
		return uuid.Nil, false
	}
	if v == "" {
		return uuid.Nil, true
	}
	id, err := uuid.Parse(v)
	return id, err == nil && id != uuid.Nil
}
func filters(values url.Values) (FiltersQuery, error) {
	var q FiltersQuery
	var ok bool
	q.TypeID, ok = optionalID(values, "type_id")
	if !ok {
		return q, storage.ErrInvalid
	}
	q.TypeKey, ok = single(values, "type_key")
	if !ok || (q.TypeKey != "" && storage.ValidateEditorialTypeKey(q.TypeKey) != nil) {
		return q, storage.ErrInvalid
	}
	if rawKeys, ok := single(values, "type_keys"); !ok {
		return q, storage.ErrInvalid
	} else if rawKeys != "" {
		q.TypeKeys = strings.Split(rawKeys, ",")
		if storage.ValidateEditorialTypeKeys(q.TypeKeys) != nil {
			return q, storage.ErrInvalid
		}
	}
	locale, ok := single(values, "locale")
	if !ok {
		return q, storage.ErrInvalid
	}
	if locale != "" {
		var err error
		q.Locale, err = storage.CanonicalLocale(locale)
		if err != nil {
			return q, err
		}
	}
	return q, nil
}
func ParseFilters(raw string) (FiltersQuery, error) {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return FiltersQuery{}, problem(400, "query", "Invalid query encoding.")
	}
	q, err := filters(values)
	if err != nil {
		return q, err
	}
	var ok bool
	q.FilterAfter, ok = single(values, "after")
	if !ok {
		return q, storage.ErrInvalid
	}
	return q, nil
}
func ParseList(raw string, canPublish bool) (ListQuery, error) {
	return ParseListWithTrash(raw, canPublish, canPublish)
}
func ParseListWithTrash(raw string, canPublish, canTrash bool) (ListQuery, error) {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return ListQuery{}, problem(400, "query", "Invalid query encoding.")
	}
	if values.Has("page") {
		return parseNumbered(values, canTrash)
	}
	for _, key := range []string{"status", "author", "category", "without_field", "month", "orderby", "order", "per_page"} {
		if values.Has(key) {
			return ListQuery{}, problem(400, "query", key+" needs page. Send page=1.")
		}
	}
	result := ListQuery{Limit: 50}
	if v := values.Get("after"); v != "" {
		result.After, err = uuid.Parse(v)
		if err != nil || result.After == uuid.Nil {
			return result, problem(400, "cursor", "Invalid page cursor.")
		}
	}
	if v := values.Get("limit"); v != "" {
		result.Limit, err = strconv.Atoi(v)
		if err != nil || result.Limit < 1 {
			return result, problem(400, "limit", "Invalid page size.")
		}
		result.Limit = min(result.Limit, 100)
	}
	search, searching := values["q"]
	result.Searching = searching
	if searching && len(search) != 1 {
		return result, storage.ErrInvalid
	}
	if states, present := values["state"]; present {
		if len(states) != 1 {
			return result, storage.ErrInvalid
		}
		result.State = states[0]
		switch result.State {
		case "active":
		case "trash":
			if !canTrash {
				return result, problem(403, "forbidden", "Viewing Trash requires trash or publication access.")
			}
			if searching {
				return result, problem(422, "invalid", "Draft search is available for active articles.")
			}
		case "redirect-destinations":
			if !canPublish {
				return result, problem(403, "forbidden", "Selecting redirect destinations requires publication access.")
			}
		default:
			return result, problem(422, "invalid", "Invalid state. Allowed values: active, trash, redirect-destinations.")
		}
	}
	if searching {
		result.Search = search[0]
		if storage.ValidateSearchQuery(result.Search) != nil {
			return result, problem(422, "search-query", "Enter up to eight complete words within 256 UTF-8 bytes.")
		}
	}
	if ids, present := values["type_id"]; present {
		if len(ids) != 1 {
			return result, storage.ErrInvalid
		}
		id, err := uuid.Parse(ids[0])
		if err != nil || id == uuid.Nil {
			return result, storage.ErrInvalid
		}
		result.TypeID = id
	}
	if keys, present := values["type_key"]; present {
		if len(keys) != 1 || storage.ValidateEditorialTypeKey(keys[0]) != nil {
			return result, storage.ErrInvalid
		}
		result.TypeKey = keys[0]
	}
	if rawKeys, present := values["type_keys"]; present {
		if len(rawKeys) != 1 || rawKeys[0] == "" {
			return result, storage.ErrInvalid
		}
		parsed := strings.Split(rawKeys[0], ",")
		if storage.ValidateEditorialTypeKeys(parsed) != nil {
			return result, storage.ErrInvalid
		}
		result.TypeKeys = parsed
	}
	if locales, present := values["locale"]; present {
		if len(locales) != 1 {
			return result, storage.ErrInvalid
		}
		result.Locale, err = storage.CanonicalLocale(locales[0])
		if err != nil {
			return result, err
		}
	}
	return result, nil
}
func parseNumbered(values url.Values, canTrash bool) (ListQuery, error) {
	result := ListQuery{Numbered: true}
	for _, key := range []string{"after", "limit", "state"} {
		if values.Has(key) {
			return result, problem(400, "query", "Numbered pages use page and per_page instead of after, limit and state.")
		}
	}
	var ok bool
	result.Page, ok = number(values, "page", 1, 1, storage.MaxLibraryOffset+1)
	if !ok {
		return result, problem(400, "page", "Invalid page number.")
	}
	result.PerPage, ok = number(values, "per_page", 20, 1, storage.MaxLibraryPageSize)
	if !ok {
		return result, problem(400, "limit", "Invalid page size.")
	}
	q := &result.Library
	q.Offset = (result.Page - 1) * result.PerPage
	q.Limit = result.PerPage
	if q.Offset > storage.MaxLibraryOffset {
		return result, problem(400, "page", "Invalid page number.")
	}
	q.Status, ok = single(values, "status")
	if !ok {
		return result, storage.ErrInvalid
	}
	if !storage.ValidLibraryStatus(q.Status) {
		return result, problem(422, "invalid", "Invalid status. Allowed values: mine, published, drafts, scheduled, private, trash.")
	}
	if q.Status == storage.LibraryTrash && !canTrash {
		return result, problem(403, "forbidden", "Viewing Trash requires trash or publication access.")
	}
	q.Search, ok = single(values, "q")
	if !ok {
		return result, storage.ErrInvalid
	}
	if q.Search != "" {
		if q.Status == storage.LibraryTrash {
			return result, problem(422, "invalid", "Draft search is available for active articles.")
		}
		if storage.ValidateSearchQuery(q.Search) != nil {
			return result, problem(422, "search-query", "Enter up to eight complete words within 256 UTF-8 bytes.")
		}
	}
	q.OwnerID, ok = optionalID(values, "author")
	if !ok {
		return result, storage.ErrInvalid
	}
	q.TermID, ok = optionalID(values, "category")
	if !ok {
		return result, storage.ErrInvalid
	}
	q.WithoutFieldID, ok = optionalID(values, "without_field")
	if !ok {
		return result, storage.ErrInvalid
	}
	q.Month, ok = single(values, "month")
	if !ok {
		return result, storage.ErrInvalid
	}
	if q.Month != "" {
		if _, _, err := storage.LibraryMonthRange(q.Month); err != nil {
			return result, err
		}
	}
	q.OrderBy, ok = single(values, "orderby")
	if !ok {
		return result, storage.ErrInvalid
	}
	if q.OrderBy != "" && q.OrderBy != storage.LibraryByDate && q.OrderBy != storage.LibraryByTitle && q.OrderBy != storage.LibraryByAuthor {
		return result, problem(422, "invalid", "Invalid orderby. Allowed values: date, title, author.")
	}
	order, ok := single(values, "order")
	if !ok {
		return result, storage.ErrInvalid
	}
	if order != "" && order != "asc" && order != "desc" {
		return result, problem(422, "invalid", "Invalid order. Allowed values: asc, desc.")
	}
	q.Descending = order == "desc" || (order == "" && (q.OrderBy == "" || q.OrderBy == storage.LibraryByDate))
	var err error
	result.FiltersQuery, err = filters(values)
	return result, err
}
