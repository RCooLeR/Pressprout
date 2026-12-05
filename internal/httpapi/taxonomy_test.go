package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"pressprout/internal/access"
	"pressprout/internal/storage"
)

func TestTaxonomyTranslationsRequireSiteWideOperator(t *testing.T) {
	site := uuid.New()
	api := &API{siteID: site}
	for _, role := range []access.Role{access.Editor, access.Translator, access.Admin} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(method, "/", nil)
			r.SetPathValue("id", uuid.NewString())
			api.taxonomyTranslations(w, r, access.Principal{SiteID: site, UserID: uuid.New(), Role: role, Locale: "en"})
			if w.Code != http.StatusForbidden {
				t.Fatalf("locale-scoped %s %s returned %d", role, method, w.Code)
			}
		}
	}
}

func TestTaxonomyTranslationsRejectMalformedInput(t *testing.T) {
	site := uuid.New()
	api := &API{siteID: site}
	operator := access.Principal{SiteID: site, UserID: uuid.New(), Role: access.Admin}
	for _, query := range []string{"after=", "after=EN", "after=en-us", "after=bad_locale", "after=%zz",
		"after=en&after=uk", "limit=", "limit=0", "limit=101", "limit=1&limit=1", "locale=en"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/?"+query, nil)
		r.SetPathValue("id", uuid.NewString())
		api.taxonomyTranslations(w, r, operator)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("malformed query %q returned %d", query, w.Code)
		}
	}
	for _, tc := range []struct{ target, body string }{
		{"/?locale=en", `{"locale":"uk","label":"Label","slug":"slug"}`},
		{"/", `{"locale":"uk","locale":"en","label":"Label","slug":"slug"}`},
		{"/", `{"locale":"uk","label":"Label","slug":"slug","kind":"category"}`},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, tc.target, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		r.SetPathValue("id", uuid.NewString())
		api.taxonomyTranslations(w, r, operator)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("malformed create %q returned %d", tc.body, w.Code)
		}
	}
}

func TestTaxonomyAliasesRequireSiteWideTaxonomy(t *testing.T) {
	site := uuid.New()
	api := &API{siteID: site}
	for _, tc := range []struct {
		role   access.Role
		locale string
		id     uuid.UUID
	}{
		{role: access.Publisher},
		{role: access.Admin, locale: "en"},
		{role: access.Admin, id: uuid.New()},
	} {
		for _, method := range []string{http.MethodGet, http.MethodDelete} {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(method, "/?locale=en&slug=historical", nil)
			r.SetPathValue("id", uuid.NewString())
			api.taxonomyAliases(w, r, access.Principal{SiteID: site, UserID: uuid.New(), Role: tc.role, Locale: tc.locale, ContentID: tc.id})
			if w.Code != http.StatusForbidden {
				t.Fatalf("scoped %s %s returned %d", tc.role, method, w.Code)
			}
		}
	}
}

func TestTaxonomyAliasesRejectMalformedQueries(t *testing.T) {
	site := uuid.New()
	api := &API{siteID: site}
	operator := access.Principal{SiteID: site, UserID: uuid.New(), Role: access.Admin}
	for method, queries := range map[string][]string{
		http.MethodGet: {
			"", "locale=bad_locale", "locale=en&locale=uk", "locale=en&after=", "locale=en&after=%2F",
			"locale=en&after=%zz", "locale=en&after=a&after=b", "locale=en&limit=0", "locale=en&limit=101", "locale=en&limit=1&limit=1", "locale=en&slug=a",
		},
		http.MethodDelete: {
			"locale=en", "locale=en&slug=", "locale=en&slug=%2F", "locale=en&slug=%zz", "locale=en&slug=a&slug=b", "locale=en&slug=a&after=b",
		},
	} {
		for _, query := range queries {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(method, "/?"+query, nil)
			r.SetPathValue("id", uuid.NewString())
			api.taxonomyAliases(w, r, operator)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("malformed %s query %q returned %d", method, query, w.Code)
			}
		}
	}
}

func TestTaxonomyTermDeletionRequiresSiteWideTaxonomy(t *testing.T) {
	site := uuid.New()
	api := &API{siteID: site}
	for _, principal := range []access.Principal{
		{SiteID: site, UserID: uuid.New(), Role: access.Publisher},
		{SiteID: site, UserID: uuid.New(), Role: access.Admin, Locale: "en"},
		{SiteID: site, UserID: uuid.New(), Role: access.Admin, ContentID: uuid.New()},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodDelete, "/?locale=en", nil)
		r.SetPathValue("id", uuid.NewString())
		api.deleteTaxonomyTerm(w, r, principal)
		if w.Code != http.StatusForbidden {
			t.Fatalf("scoped %s deletion returned %d", principal.Role, w.Code)
		}
	}
}

func TestTaxonomyTermDeletionRejectsMalformedQueries(t *testing.T) {
	site := uuid.New()
	api := &API{siteID: site}
	operator := access.Principal{SiteID: site, UserID: uuid.New(), Role: access.Admin}
	for _, query := range []string{"", "locale=", "locale=bad_locale", "locale=en&locale=uk", "locale=en&slug=a", "locale=%zz"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodDelete, "/?"+query, nil)
		r.SetPathValue("id", uuid.NewString())
		api.deleteTaxonomyTerm(w, r, operator)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("malformed deletion query %q returned %d", query, w.Code)
		}
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodDelete, "/?locale=en", nil)
	r.SetPathValue("id", "not-a-uuid")
	api.deleteTaxonomyTerm(w, r, operator)
	if w.Code != http.StatusNotFound {
		t.Fatalf("malformed term id returned %d", w.Code)
	}
}

func TestTaxonomyTermsRejectMalformedParentsAndCounts(t *testing.T) {
	site := uuid.New()
	api := &API{siteID: site}
	operator := access.Principal{SiteID: site, UserID: uuid.New(), Role: access.Admin}
	for _, parent := range []string{`"not-a-uuid"`, `"00000000-0000-0000-0000-000000000000"`} {
		w := httptest.NewRecorder()
		body := `{"kind":"category","locale":"en","label":"Label","slug":"label","parent_id":` + parent + `}`
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		api.authorityTaxonomyWrite(w, r, storage.OperationAuthority{}, "createTaxonomyTerm", true)
		if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "taxonomy-parent") {
			t.Fatalf("parent %s returned %d %s", parent, w.Code, w.Body.String())
		}
	}
	for _, counts := range []string{"0", "true", "yes"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/?locale=en&counts="+counts, nil)
		api.taxonomyTerms(w, r, operator)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("counts=%s returned %d", counts, w.Code)
		}
	}
}
