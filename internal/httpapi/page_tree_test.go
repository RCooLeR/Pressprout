package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPageTreeOutsideFilters(t *testing.T) {
	api := &API{siteID: uuid.New(), store: &storage.Store{}}
	reader := access.Principal{SiteID: api.siteID, UserID: uuid.New(), Role: access.Translator, Locale: "uk"}
	id := uuid.NewString()
	for _, key := range []string{"outside_type_id", "outside_after"} {
		for _, value := range []string{"", "bad", uuid.Nil.String(), id + "&" + key + "=" + id} {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/page-tree?"+key+"="+value, nil)
			w := httptest.NewRecorder()
			api.pageTree(w, req, reader)
			if w.Code != http.StatusBadRequest {
				t.Errorf("%s=%q returned %d", key, value, w.Code)
			}
		}
	}
}

// The tree is shared by every language, so a language grant may read it but
// not change it; a section's saved menu also needs menus.
func TestPageTreeRights(t *testing.T) {
	site, user := uuid.New(), uuid.New()
	api := &API{siteID: site, store: &storage.Store{}}
	group := uuid.NewString()
	refused := []struct {
		name      string
		principal access.Principal
		method    string
		handler   authenticated
		body      string
		want      int
	}{
		{"translator moves", access.Principal{SiteID: site, UserID: user, Role: access.Translator, Locale: "uk"}, http.MethodPut, api.placePageTreeNode, `{}`, http.StatusForbidden},
		{"translator removes", access.Principal{SiteID: site, UserID: user, Role: access.Translator, Locale: "uk"}, http.MethodDelete, api.removePageTreeNode, ``, http.StatusForbidden},
		{"publisher moves", access.Principal{SiteID: site, UserID: user, Role: access.Publisher}, http.MethodPut, api.placePageTreeNode, `{}`, http.StatusForbidden},
		{"publisher creates", access.Principal{SiteID: site, UserID: user, Role: access.Publisher}, http.MethodPost, api.createSiteSection, `{}`, http.StatusForbidden},
		{"editor binds a menu", access.Principal{SiteID: site, UserID: user, Role: access.Editor}, http.MethodPost, api.createSiteSection,
			`{"key":"hcr","root_group_id":"` + group + `","navigation":"menu","menu_key":"hcr-nav"}`, http.StatusForbidden},
		{"no editorial access", access.Principal{SiteID: site, UserID: user, Role: "custom:menus-only", Capabilities: 1 << 4}, http.MethodGet, api.pageTree, ``, http.StatusForbidden},
	}
	for _, tc := range refused {
		req := httptest.NewRequest(tc.method, "/api/v1/page-tree/"+group, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("If-Match", `"1"`)
		req.SetPathValue("group", group)
		w := httptest.NewRecorder()
		tc.handler(w, req, tc.principal)
		if w.Code != tc.want {
			t.Errorf("%s: HTTP %d %s", tc.name, w.Code, w.Body)
		}
	}
	for _, tc := range []struct {
		before, after storage.SiteSectionSettings
		changed       bool
	}{
		{storage.SiteSectionSettings{}, storage.SiteSectionSettings{Navigation: "tree"}, false},
		{storage.SiteSectionSettings{}, storage.SiteSectionSettings{Navigation: "menu", MenuKey: "a"}, true},
		{storage.SiteSectionSettings{Navigation: "menu", MenuKey: "a"}, storage.SiteSectionSettings{Navigation: "menu", MenuKey: "a"}, false},
		{storage.SiteSectionSettings{Navigation: "menu", MenuKey: "a"}, storage.SiteSectionSettings{Navigation: "menu", MenuKey: "b"}, true},
		{storage.SiteSectionSettings{Navigation: "menu", MenuKey: "a"}, storage.SiteSectionSettings{Navigation: "none"}, true},
	} {
		if got := menuBindingChanged(tc.before, tc.after); got != tc.changed {
			t.Errorf("%+v -> %+v changed = %t", tc.before, tc.after, got)
		}
	}
}
