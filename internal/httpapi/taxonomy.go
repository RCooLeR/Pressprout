package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"pressprout/internal/access"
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
		var in struct {
			ID          uuid.UUID                         `json:"term_id,omitempty"`
			Kind        string                            `json:"kind"`
			Locale      string                            `json:"locale"`
			Label       string                            `json:"label"`
			Slug        string                            `json:"slug"`
			Description *string                           `json:"description,omitempty"`
			ParentID    *string                           `json:"parent_id,omitempty"`
			Expected    *storage.TaxonomyTermLocalization `json:"expected,omitempty"`
		}
		if !decode(w, r, &in, 64<<10) {
			return
		}
		// An absent parent keeps the stored one; an empty string moves the
		// term to the top level.
		var parent *uuid.UUID
		if in.ParentID != nil {
			value := uuid.Nil
			if *in.ParentID != "" {
				parsed, err := uuid.Parse(*in.ParentID)
				if err != nil || parsed == uuid.Nil {
					problem(w, http.StatusUnprocessableEntity, "taxonomy-parent", "Choose a parent category from this site.")
					return
				}
				value = parsed
			}
			parent = &value
		}
		term, err := a.store.RegisterTaxonomyTerm(r.Context(), storage.TaxonomyTermInput{SiteID: a.siteID,
			TermID: in.ID, Kind: in.Kind, Locale: in.Locale, Label: in.Label, Slug: in.Slug,
			Description: in.Description, ParentID: parent, Expected: in.Expected})
		if errors.Is(err, storage.ErrTaxonomyParent) {
			problem(w, http.StatusUnprocessableEntity, "taxonomy-parent",
				"Choose a parent category that is neither this category nor one of its subcategories. Tags have no parent.")
			return
		}
		if err != nil {
			var conflict *storage.TaxonomyLocalizationConflict
			if errors.As(err, &conflict) {
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(http.StatusConflict)
				json.NewEncoder(w).Encode(map[string]any{
					"type": "urn:pressprout:problem:taxonomy-localization-changed", "status": http.StatusConflict,
					"title":   "This term changed since you opened it. Review the current label and archive slug.",
					"current": conflict.Current,
				})
				return
			}
			failure(w, err)
			return
		}
		status := http.StatusOK
		if in.ID == uuid.Nil {
			status = http.StatusCreated
		}
		writeJSON(w, status, term)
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
	list := a.store.ListTaxonomyTerms
	switch r.URL.Query().Get("counts") {
	case "":
	case "1":
		list = a.store.ListTaxonomyTermsWithCounts
	default:
		problem(w, http.StatusBadRequest, "query", "Use counts=1 to include article counts.")
		return
	}
	items, err := list(r.Context(), a.siteID, locale, r.URL.Query().Get("kind"), after, limit+1)
	if err != nil {
		failure(w, err)
		return
	}
	page := map[string]any{}
	if len(items) > limit {
		items = items[:limit]
		page["next"] = items[limit-1].ID
	}
	page["items"] = items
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
	deleted, err := a.store.DeleteTaxonomyLocalization(r.Context(), a.siteID, p.UserID, id, locale)
	var inUse *storage.TaxonomyTermInUse
	if errors.As(err, &inUse) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusConflict)
		json.NewEncoder(w).Encode(map[string]any{
			"type": "urn:pressprout:problem:taxonomy-term-in-use", "status": http.StatusConflict,
			"title":    "Some articles could not be updated without this term. Edit them, then delete it again.",
			"articles": inUse.Articles, "menus": inUse.Menus, "changed": deleted,
		})
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, deleted)
}
