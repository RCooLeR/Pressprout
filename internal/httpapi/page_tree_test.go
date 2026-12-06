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

// The tree is shared by every language, so a language grant may read it but
// not change it; a section's saved menu also needs menus.
func TestPageTreeRights(t *testing.T) {
	site, user := uuid.New(), uuid.New()
	sectionsOn := &storage.Store{}
	sectionsOn.SetSiteSections(true)
	api := &API{siteID: site, store: sectionsOn}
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
	// Site sections are off unless serve turns them on: their API answers as a switched-off module.
	operator := access.Principal{SiteID: site, UserID: user, Role: access.Admin}
	off := &API{siteID: site, store: &storage.Store{}}
	for _, handler := range []authenticated{off.siteSections, off.createSiteSection, off.siteSection} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/site-sections", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		req.SetPathValue("key", "hcr")
		w := httptest.NewRecorder()
		handler(w, req, operator)
		if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "module_disabled") {
			t.Errorf("sections off: HTTP %d %s", w.Code, w.Body)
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
