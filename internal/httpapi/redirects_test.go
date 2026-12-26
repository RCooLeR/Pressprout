package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestArticleRedirectPaginationValidation(t *testing.T) {
	for _, tc := range []struct {
		query, locale string
		after         string
		limit, code   int
	}{
		{"", "en", "", 50, 200},
		{"after=%2Fen%2Fcaf%C3%A9&limit=100", "en", "/en/café", 100, 200},
		{"after=%2Fen", "en", "/en", 50, 200},
		{"after=%2Flegacy&limit=1", "", "/legacy", 1, 200},
		{"after=%zz", "en", "", 0, 400},
		{"after=", "en", "", 0, 400},
		{"after=%2Fen%2Fold&after=%2Fen%2Fother", "en", "", 0, 400},
		{"limit=0", "en", "", 0, 400},
		{"limit=101", "en", "", 0, 400},
		{"limit=1&limit=2", "en", "", 0, 400},
		{"after=%2Fapi%2Fold", "", "", 0, 400},
		{"after=%2Fuk%2Fold", "en", "", 0, 403},
		{"after=%2Fenglish%2Fold", "en", "", 0, 403},
	} {
		t.Run(tc.query, func(t *testing.T) {
			w := httptest.NewRecorder()
			after, limit, ok := articleRedirectPageParams(w, tc.query, storage.LanguageLayout{}, tc.locale, true)
			if ok != (tc.code == http.StatusOK) || after != tc.after || limit != tc.limit || w.Code != tc.code {
				t.Fatalf("pagination = %q, %d, %t, HTTP %d", after, limit, ok, w.Code)
			}
		})
	}
}

func TestArticleRedirectMutationValidation(t *testing.T) {
	const edit = http.MethodPut
	const remove = http.MethodDelete
	for _, tc := range []struct {
		name, method, locale, body string
		wantPath                   string
		wantStatus, code           int
	}{
		{"normalized same locale", edit, "en", `{"path":"/%65n/cafe%CC%81/","status":301,"expected_version":7}`, "/en/café", 301, 200},
		{"create only", edit, "", `{"path":"/old","status":302,"expected_version":7,"create_only":true}`, "/old", 302, 200},
		{"unprefixed legacy", edit, "", `{"path":"/old","status":302,"expected_version":7}`, "/old", 302, 200},
		{"scoped deletion", remove, "en", `{"path":"/en/old","expected_version":7}`, "/en/old", 0, 200},
		{"temporary redirect", edit, "en", `{"path":"/en/old","status":307,"expected_version":7}`, "/en/old", 307, 200},
		{"permanent redirect", edit, "en", `{"path":"/en/old","status":308,"expected_version":7}`, "/en/old", 308, 200},
		{"foreign locale", edit, "en", `{"path":"/uk/old","status":301,"expected_version":7}`, "", 0, 403},
		{"foreign locale deletion", remove, "en", `{"path":"/uk/old","expected_version":7}`, "", 0, 403},
		{"reserved path", edit, "", `{"path":"/robots.txt","status":301,"expected_version":7}`, "", 0, 422},
		{"reserved download", edit, "", `{"path":"/DOWNLOAD/brochure","status":301,"expected_version":7}`, "", 0, 422},
		{"reserved llms", edit, "", `{"path":"/llms.txt","status":301,"expected_version":7}`, "", 0, 422},
		{"external URL", edit, "", `{"path":"https://other.example/","status":301,"expected_version":7}`, "", 0, 422},
		{"status not redirect", edit, "en", `{"path":"/en/old","status":201,"expected_version":7}`, "", 0, 422},
		{"expected version missing", edit, "en", `{"path":"/en/old","status":301}`, "", 0, 422},
		{"status invalid on delete", remove, "en", `{"path":"/en/old","status":301,"expected_version":7}`, "", 0, 400},
		{"stale", remove, "en", `{"path":"/en/old","expected_version":6}`, "", 0, 412},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, "/", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			change, ok := readArticleRedirectMutation(w, r, storage.LanguageLayout{}, tc.locale, 7, true)
			if ok != (tc.code == http.StatusOK) || w.Code != tc.code ||
				change.CreateOnly != (tc.name == "create only") || change.Path != tc.wantPath || change.Status != tc.wantStatus || (ok && change.ExpectedVersion != 7) {
				t.Fatalf("mutation = %+v, %t, HTTP %d", change, ok, w.Code)
			}
			if tc.code == http.StatusPreconditionFailed && w.Header().Get("ETag") != `"7"` {
				t.Fatalf("stale response lacks the current version: %v", w.Header())
			}
		})
	}
}

func TestArticleRedirectScopeAndOrigin(t *testing.T) {
	site, host, user := uuid.New(), uuid.New(), uuid.New()
	scopeAPI := &API{hostID: host}
	for _, tc := range []struct {
		role   access.Role
		locale string
		want   string
	}{
		{access.Admin, "", ""},
		{access.Admin, "en", "en"},
		{access.Publisher, "", "en"},
		{access.Publisher, "en", "en"},
	} {
		p := testPrincipal(site, user, tc.role, tc.locale)
		if locale := scopeAPI.articleRedirectLocale(p, storage.ContentStatus{GardenID: host, Locale: "en"}); locale != tc.want {
			t.Errorf("grant %+v received locale restriction %q, want %q", p, locale, tc.want)
		}
	}
	origin, _ := url.Parse("https://desk.example")
	public, _ := url.Parse("https://public.example")
	api, err := New(Config{SiteID: site, HostID: uuid.New(), Store: &storage.Store{}, AdminOrigin: origin, PublicOrigin: public})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/content/" + uuid.NewString() + "/redirects"
	for _, tc := range []struct {
		method, base, origin string
		code                 int
	}{
		{http.MethodGet, public.String(), "", 404},
		{http.MethodGet, origin.String(), "", 401},
		{http.MethodPut, origin.String(), public.String(), 403},
		{http.MethodDelete, origin.String(), "", 403},
		{http.MethodDelete, origin.String(), origin.String(), 401},
	} {
		r := httptest.NewRequest(tc.method, tc.base+path, nil)
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Errorf("%s on %s returned %d, want %d", tc.method, tc.base, w.Code, tc.code)
		}
	}
}
