package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/readingservice"
	"pressprout/internal/storage"
)

const readingSettingsBodyLimit = readingservice.BodyLimit

func (a *API) reading(w http.ResponseWriter, r *http.Request, p access.Principal) {
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	op := "getReadingSettings"
	if r.Method == http.MethodPut {
		op = "setReadingSettings"
	}
	a.authorityReadingSettings(w, r, storage.OperationAuthority(authority), op)
}
func (a *API) authorityReadingSettings(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, op string) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	ctx := r.Context()
	service := readingservice.Service{Store: a.store, HostID: a.hostID}
	if op == "getReadingSettings" {
		result, err := service.Read(ctx, authority, op)
		releaseReadingSettings(a, w, r, result, err, false, false)
		return
	}
	if op != "setReadingSettings" {
		editorialAuthorityFailure(w, storage.ErrEditorialCredentials)
		return
	}
	if _, err := a.store.PrepareSiteOperation(ctx, authority, op); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	expected, ok := requiredVersion(w, r, 0, "reading settings")
	if !ok {
		return
	}
	current, err := service.Read(ctx, authority, op)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	if err = a.store.FenceOperationRelease(ctx, current.Release); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	if current.Data.Version != expected {
		readingConflict(w, &current.Data)
		return
	}
	var input readingservice.Input
	if !decode(w, r, &input, readingSettingsBodyLimit) {
		return
	}
	change, err := input.Change()
	if errors.Is(err, readingservice.ErrInput) {
		problem(w, 400, "json", "Supply valid reading settings fields.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	result, err := service.Write(ctx, authority, expected, change)
	releaseReadingSettings(a, w, r, readingservice.Result[storage.ReadingSettings]{Data: result.Settings, Release: result.Release}, err, result.Conflict, result.Release.Committed())
}
func releaseReadingSettings(a *API, w http.ResponseWriter, r *http.Request, result readingservice.Result[storage.ReadingSettings], err error, conflict, committed bool) {
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := readingservice.EncodeAndFence(r.Context(), readingservice.Service{Store: a.store, HostID: a.hostID}, result)
	if err != nil {
		if committed {
			problem(w, 503, "outcome-unknown", "Reading settings may have been saved. Reload before retrying.")
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	if conflict {
		readingConflict(w, &result.Data)
		return
	}
	w.Header().Set("ETag", versionTag(result.Data.Version))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(ctx, result.Release)
}
func readingConflict(w http.ResponseWriter, current *storage.ReadingSettings) {
	if current != nil {
		w.Header().Set("ETag", versionTag(current.Version))
	}
	problem(w, http.StatusConflict, "stale", "Reading settings have changed. Reload them before saving again.")
}

type readingTarget struct {
	ContentID uuid.UUID `json:"content_id"`
	Title     string    `json:"title"`
	Path      string    `json:"path"`
}

// Reuse the canonical public destination lookup. Return only published
// identity and labels, including for a current selection outside the page.
func (a *API) readingTargets(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "Reading settings require a site-wide operator grant.")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		problem(w, http.StatusBadRequest, "query", "Invalid query encoding.")
		return
	}
	for key, values := range query {
		if len(values) != 1 || (values[0] == "" && key != "q") ||
			(key != "locale" && key != "q" && key != "after" && key != "limit" && key != "content_id" && key != "kind") {
			problem(w, http.StatusBadRequest, "query", "Invalid reading target query.")
			return
		}
	}
	locale, err := storage.CanonicalLocale(query.Get("locale"))
	if err != nil || locale != query.Get("locale") {
		problem(w, http.StatusBadRequest, "locale", "Supply a canonical locale.")
		return
	}
	filter := storage.EditorialScope{SiteID: a.siteID, Locale: locale}
	if query.Has("kind") {
		if query.Get("kind") != "posts-page" {
			problem(w, http.StatusBadRequest, "query", "The reading target kind must be posts-page.")
			return
		}
		filter.TypeNamespace, filter.TypeKey = "core", "page"
	}
	if query.Has("content_id") {
		id, err := uuid.Parse(query.Get("content_id"))
		if err != nil || id == uuid.Nil || query.Has("q") || query.Has("after") {
			problem(w, http.StatusBadRequest, "query", "Use content_id without a search query or page cursor.")
			return
		}
		filter.ContentID = id
	}
	after, limit, ok := pageParams(w, query)
	if !ok {
		return
	}
	items, err := a.store.ArticleRedirectDestinations(r.Context(), filter, a.hostID, after, limit+1, query.Get("q"))
	if err != nil {
		failure(w, err)
		return
	}
	targets := make([]readingTarget, 0, len(items))
	for _, item := range items {
		if item.Path != nil {
			targets = append(targets, readingTarget{item.ContentID, item.Title, *item.Path})
		}
	}
	writeUUIDPage(w, targets, limit, func(item readingTarget) uuid.UUID { return item.ContentID })
}
