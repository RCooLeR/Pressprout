package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/contentservice"
	"pressprout/internal/storage"
)

func (a *API) taxonomyTranslations(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "Managing term translations requires a site-wide operator grant.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodPost {
		if r.URL.RawQuery != "" || r.URL.ForceQuery {
			problem(w, http.StatusBadRequest, "query", "Supply the translation in the request body.")
			return
		}
		var in struct {
			Locale      string `json:"locale"`
			Label       string `json:"label"`
			Slug        string `json:"slug"`
			Description string `json:"description"`
		}
		if !decode(w, r, &in, 32<<10) {
			return
		}
		term, err := a.store.CreateTaxonomyTranslation(ctx, a.siteID, id, in.Locale, in.Label, in.Slug, in.Description)
		if err != nil {
			if errors.Is(err, storage.ErrTaxonomyTranslationExists) {
				problem(w, http.StatusConflict, "taxonomy-translation-exists", "This term already has a translation for that locale.")
				return
			}
			failure(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, term)
		return
	}
	if len(r.URL.RawQuery) > 8<<10 {
		problem(w, http.StatusBadRequest, "query", "Invalid term translation pagination parameters.")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	valid := err == nil
	for key, values := range query {
		valid = valid && (key == "after" || key == "limit") && len(values) == 1
	}
	if !valid {
		problem(w, http.StatusBadRequest, "query", "Invalid term translation pagination parameters.")
		return
	}
	after := query.Get("after")
	if query.Has("after") {
		if locale, err := storage.CanonicalLocale(after); err != nil || locale != after {
			problem(w, http.StatusBadRequest, "cursor", "Supply a canonical locale as the cursor.")
			return
		}
	}
	limit := 50
	if query.Has("limit") {
		limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil || limit < 1 || limit > 100 {
			problem(w, http.StatusBadRequest, "limit", "Invalid term translation page size.")
			return
		}
	}
	items, err := a.store.ListTaxonomyTranslations(ctx, a.siteID, id, after, limit+1)
	if err != nil {
		failure(w, err)
		return
	}
	var next string
	if len(items) > limit {
		items = items[:limit]
		next = items[limit-1].Locale
	}
	if items == nil {
		items = []storage.TaxonomyTerm{}
	}
	writeJSON(w, http.StatusOK, struct {
		Items []storage.TaxonomyTerm `json:"items"`
		Next  string                 `json:"next,omitempty"`
	}{items, next})
}

func (a *API) taxonomyAliases(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "Managing term aliases requires a site-wide operator grant.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if len(r.URL.RawQuery) > 8<<10 {
		problem(w, http.StatusBadRequest, "query", "Invalid term alias parameters.")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	validQuery := err == nil && query.Get("locale") != ""
	for key, values := range query {
		allowed := key == "locale" || (r.Method == http.MethodDelete && key == "slug") ||
			(r.Method != http.MethodDelete && (key == "after" || key == "limit"))
		validQuery = validQuery && allowed && len(values) == 1
	}
	locale, err := storage.CanonicalLocale(query.Get("locale"))
	if !validQuery || err != nil {
		problem(w, http.StatusBadRequest, "query", "Invalid term alias parameters.")
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodDelete {
		slug := query.Get("slug")
		if _, err := storage.NormalizeTaxonomySlug(slug); err != nil {
			problem(w, http.StatusBadRequest, "slug", "Supply a valid historical term slug.")
			return
		}
		if err := a.store.ReleaseTaxonomyAlias(ctx, a.siteID, id, locale, slug); err != nil {
			failure(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	after := query.Get("after")
	if query.Has("after") {
		if _, err := storage.NormalizeTaxonomySlug(after); err != nil {
			problem(w, http.StatusBadRequest, "cursor", "Invalid term alias cursor.")
			return
		}
	}
	limit := 50
	if query.Has("limit") {
		limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil || limit < 1 || limit > 100 {
			problem(w, http.StatusBadRequest, "limit", "Invalid term alias page size.")
			return
		}
	}
	items, err := a.store.ListTaxonomyAliases(ctx, a.siteID, id, locale, after, limit+1)
	if err != nil {
		failure(w, err)
		return
	}
	var next string
	if len(items) > limit {
		items = items[:limit]
		next = items[limit-1]
	}
	if items == nil {
		items = []string{}
	}
	writeJSON(w, http.StatusOK, struct {
		Items []string `json:"items"`
		Next  string   `json:"next,omitempty"`
	}{items, next})
}

func (a *API) taxonomyTerms(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if r.Method == http.MethodPost {
		if !p.Allows(access.Operate, "", uuid.Nil) {
			problem(w, 403, "forbidden", "Term registration requires an administrator.")
			return
		}
		authority, ok := a.draftAuthority(w, r, p)
		if !ok {
			return
		}
		a.authorityTaxonomyWrite(w, r, storage.OperationAuthority(authority), "createTaxonomyTerm", true)
		return
	}
	locale := r.URL.Query().Get("locale")
	if locale == "" {
		locale = p.Locale
	}
	locale, err := storage.CanonicalLocale(locale)
	if err != nil {
		failure(w, err)
		return
	}
	if !p.Allows(access.ReadDraft, locale, p.ContentID) {
		failure(w, storage.ErrNotFound)
		return
	}
	after, limit, ok := pageParams(w, r.URL.Query())
	if !ok {
		return
	}
	counts := r.URL.Query().Get("counts")
	if counts != "" && counts != "1" {
		problem(w, http.StatusBadRequest, "query", "Use counts=1 to include article counts.")
		return
	}
	page, err := contentservice.ReadTaxonomyTerms(r.Context(), a.store, a.siteID, contentservice.TaxonomyQuery{Locale: locale, Kind: r.URL.Query().Get("kind"), After: after, Limit: limit, Counts: counts == "1"})
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// termLocale reads the one locale query parameter of a term's language.
func termLocale(w http.ResponseWriter, r *http.Request, action string) (string, bool) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	valid := err == nil && len(r.URL.RawQuery) <= 1<<10
	for key, values := range query {
		valid = valid && key == "locale" && len(values) == 1
	}
	locale, err := storage.CanonicalLocale(query.Get("locale"))
	if !valid || err != nil {
		problem(w, http.StatusBadRequest, "query", "Name the term language to "+action+" with locale.")
		return "", false
	}
	return locale, true
}

// taxonomyTermUsage counts what deleting one localization changes: articles
// that get new revisions (and how many of them are live) and menu entries.
func (a *API) taxonomyTermUsage(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "Deleting terms requires a site-wide operator grant.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	locale, ok := termLocale(w, r, "check")
	if !ok {
		return
	}
	usage, err := a.store.TaxonomyTermUsage(r.Context(), a.siteID, id, locale)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, usage)
}

// deleteTaxonomyTerm removes one localization of a term like WordPress: the
// articles that use it in that locale get new revisions without it (live
// ones are republished) and menu entries linking to it are removed. If an
// article cannot be rewritten, the term stays and the refusal counts what
// still uses it and what already changed.
func (a *API) deleteTaxonomyTerm(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "Deleting terms requires a site-wide operator grant.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	locale, ok := termLocale(w, r, "delete")
	if !ok {
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	service := contentservice.Service{Store: a.store}
	result, opErr := service.DeleteNativeTaxonomy(r.Context(), storage.OperationAuthority(authority), id, locale)
	if opErr != nil && !result.Release.Committed() && !result.Unknown {
		editorialAuthorityFailure(w, opErr)
		return
	}
	if _, err := service.EncodeTaxonomyDelete(r.Context(), result); err != nil {
		if result.Release.Committed() || result.Unknown {
			problem(w, 503, "outcome-unknown", "Deletion may have partially completed. Inspect the term and affected articles before retrying.")
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	if result.Unknown {
		problem(w, 503, "outcome-unknown", "Deletion may have partially completed. Inspect the term and affected articles before retrying.")
		return
	}
	if opErr != nil {
		problem(w, 500, "partial-deletion", "Deletion stopped after changing some articles. Inspect the term and affected articles before retrying.")
		return
	}
	if result.Current != nil {
		problem(w, 409, "taxonomy-localization-changed", "The term changed during deletion. Review it and the affected articles before retrying.")
		return
	}
	if result.InUse != nil {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusConflict)
		json.NewEncoder(w).Encode(map[string]any{"type": "urn:pressprout:problem:taxonomy-term-in-use", "status": http.StatusConflict, "title": "Some articles could not be updated without this term. Edit them, then delete it again.", "articles": result.InUse.Articles, "menus": result.InUse.Menus, "changed": result.Progress})
		return
	}
	writeJSON(w, http.StatusOK, result.Progress)
}
