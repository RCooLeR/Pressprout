package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/contentservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// managedTerm reads the term's ID from the address. The account needs the
// taxonomy capability for the garden of the term, or for the whole site.
func (a *API) managedTerm(w http.ResponseWriter, r *http.Request, p access.Principal) (uuid.UUID, bool) {
	if !p.Access.AnyPlace(access.Taxonomy) {
		failure(w, &storage.CapabilityError{Capability: storage.CapTaxonomy, Part: "Managing categories and tags"})
		return uuid.Nil, false
	}
	id, ok := pathID(w, r)
	if !ok {
		return uuid.Nil, false
	}
	if err := a.store.CheckTermAccess(r.Context(), p.Access, a.siteID, id); err != nil {
		failure(w, err)
		return uuid.Nil, false
	}
	return id, true
}

func (a *API) taxonomyTranslations(w http.ResponseWriter, r *http.Request, p access.Principal) {
	id, ok := a.managedTerm(w, r, p)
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
	a.nativeTaxonomyInspection(w, r, p, "listTaxonomyTranslations", id)
}

func (a *API) taxonomyAliases(w http.ResponseWriter, r *http.Request, p access.Principal) {
	id, ok := a.managedTerm(w, r, p)
	if !ok {
		return
	}
	if r.Method != http.MethodDelete {
		a.nativeTaxonomyInspection(w, r, p, "listTaxonomyAliases", id)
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

}

func (a *API) taxonomyTerms(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if r.Method == http.MethodPost {
		if !p.Access.AnyPlace(access.Taxonomy) {
			failure(w, &storage.CapabilityError{Capability: storage.CapTaxonomy, Part: "Creating categories and tags"})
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
	gardenFilter, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	gardenID := gardenFilter
	if gardenID == uuid.Nil {
		gardenID = a.hostID
	}
	if !p.Access.CoversLocaleInGarden(access.ReadDraft, gardenID, locale) && !p.Access.Place(access.Taxonomy, storage.PlaceIn(gardenID)) {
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
	page, err := contentservice.ReadTaxonomyTerms(r.Context(), a.store, a.siteID, contentservice.TaxonomyQuery{GardenID: gardenID, Locale: locale, Kind: r.URL.Query().Get("kind"), After: after, Limit: limit, Counts: counts == "1"})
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
	id, ok := a.managedTerm(w, r, p)
	if !ok {
		return
	}
	a.nativeTaxonomyInspection(w, r, p, "taxonomyTermUsage", id)
}

// deleteTaxonomyTerm removes one localization of a term like WordPress: the
// articles that use it in that locale get new revisions without it (live
// ones are republished) and menu entries linking to it are removed. If an
// article cannot be rewritten, the term stays and the refusal counts what
// still uses it and what already changed.
func (a *API) deleteTaxonomyTerm(w http.ResponseWriter, r *http.Request, p access.Principal) {
	id, ok := a.managedTerm(w, r, p)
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
	var input struct {
		Expected *storage.TaxonomyTermSnapshot `json:"expected_state"`
		Merge    *storage.TagMerge             `json:"merge_into,omitempty"`
	}
	if !decode(w, r, &input, 64<<10) {
		return
	}
	if input.Expected == nil {
		failure(w, storage.ErrInvalid)
		return
	}
	var result storage.OperationTaxonomyDeleteResult
	var opErr error
	if input.Merge != nil {
		result, opErr = a.store.MergeTags(r.Context(), storage.OperationAuthority(authority), id, locale, *input.Expected, *input.Merge)
		if errors.Is(opErr, storage.ErrConflict) {
			problem(w, 409, "taxonomy-merge-changed", "The destination or tag usage changed. Reload tags and review the merge.")
			return
		}
	} else {
		result, opErr = service.DeleteTaxonomy(r.Context(), storage.OperationAuthority(authority), id, locale, *input.Expected)
	}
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
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]any{"type": "urn:pressprout:problem:taxonomy-localization-changed", "status": 409, "title": "The term changed. Review its current details before deleting it.", "current": result.Current})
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
