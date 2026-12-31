package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// visitor returns a function that reads a public address of the site as a visitor, following redirects
// inside the site. The function returns the last answer and the address that gave it.
func (s *agentSite) visitor() func(address string) (int, string, string) {
	s.t.Helper()
	return s.visitorWith(`{{.Content.Title}}`)
}

// visitorWith shows a page with the given template.
func (s *agentSite) visitorWith(template string) func(address string) (int, string, string) {
	s.t.Helper()
	renderer, err := rendering.LoadEntries(map[string]string{"single.html": `<html><body>PAGE:` + template + `</body></html>`}, nil)
	s.must(err)
	themes := func(context.Context) (*rendering.Renderer, error) { return renderer, nil }
	router, err := httpserver.NewGardenRouter(s.installed.SiteID, s.installed.HostID, agentSiteOrigin, s.store, func(host uuid.UUID) (http.Handler, error) {
		return httpserver.NewPublicWithThemes(s.installed.SiteID, host, agentSiteOrigin, s.store, themes, httpserver.PublicPageOptions{})
	})
	s.must(err)
	return func(address string) (int, string, string) {
		s.t.Helper()
		for range 5 {
			request := httptest.NewRequest(http.MethodGet, agentSiteOrigin+address, nil)
			request = request.WithContext(builtinmodules.NewContext(request.Context(), builtinmodules.Defaults()))
			reply := httptest.NewRecorder()
			router.Invalidate()
			router.ServeHTTP(reply, request)
			location, err := url.Parse(reply.Header().Get("Location"))
			if reply.Code < 300 || reply.Code > 399 || err != nil || location.Scheme+"://"+location.Host != agentSiteOrigin {
				title := reply.Body.String()
				if _, after, ok := strings.Cut(title, "PAGE:"); ok {
					title, _, _ = strings.Cut(after, "<")
				}
				return reply.Code, address, title
			}
			address = location.RequestURI()
		}
		s.t.Fatalf("redirect loop at %s", address)
		return 0, "", ""
	}
}

func (s *agentSite) languages(host uuid.UUID, home map[string]uuid.UUID, locales ...string) {
	s.t.Helper()
	settings, err := s.store.ReadingSettings(s.ctx, s.installed.SiteID, host)
	s.must(err)
	settings.DefaultLocale, settings.Locales = locales[0], nil
	for _, locale := range locales {
		entry := storage.HomepageLocale{Locale: locale}
		if page, ok := home[locale]; ok {
			entry.ContentID = &page
		}
		settings.Locales = append(settings.Locales, entry)
	}
	_, err = s.store.SetReadingSettings(s.ctx, s.installed.SiteID, host, settings.Version, settings)
	s.must(err)
}

// TestSectionBecomesGardenContract turns a branch of pages into a garden at the
// address of the branch. No old address is lost, and nothing else that lives
// below that address disappears without a word.
func TestSectionBecomesGardenContract(t *testing.T) {
	site := newAgentSite(t)
	admin := site.administrator("section-admin")
	main := site.installed.HostID
	locales := []string{"en", "ja", "uk", "fr"}
	site.languages(main, nil, locales...)
	visit := site.visitor()
	publish := func(page storage.Snapshot, garden uuid.UUID, path string) {
		t.Helper()
		_, err := site.store.Publish(site.ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site.installed.SiteID, ContentID: page.ContentID, ActorID: admin.id, ExpectedVersion: page.Version},
			HostID: garden, Revision: page.Revision, Path: path, Visibility: "public"})
		site.must(err)
	}
	prefix := func(locale string) string {
		if locale == "en" {
			return ""
		}
		return "/" + locale
	}
	// Two groups with a page in each of four languages: /products and /products/pump.
	groups := map[string]uuid.UUID{}
	pages := map[string]storage.Snapshot{}
	old := map[string]string{}
	for _, name := range []string{"products", "products/pump"} {
		source := site.page(admin.id, main, "en", strings.ReplaceAll(name, "/", "-"))
		groups[name] = source.TranslationGroupID
		for _, locale := range locales {
			page := source
			if locale != "en" {
				var err error
				page, err = site.store.CreateTranslationDraft(site.ctx, storage.TranslationDraftInput{SiteID: site.installed.SiteID, SourceContentID: source.ContentID, SourceRevision: 1, ExpectedSourceVersion: 1,
					OwnerID: admin.id, EditorID: admin.id, Locale: locale, Title: name + " " + locale, Slug: strings.ReplaceAll(name, "/", "-"), Body: []byte(`[]`)})
				site.must(err)
			}
			path := prefix(locale) + "/" + name
			pages[name+" "+locale] = page
			old[path+"/"] = page.Title
		}
	}
	for name, page := range pages {
		path, locale, _ := strings.Cut(name, " ")
		publish(page, main, prefix(locale)+"/"+path)
	}
	about := site.page(admin.id, main, "en", "about")
	publish(about, main, "/about")

	redirect := func(page uuid.UUID, path string) {
		t.Helper()
		status, err := site.store.ContentStatus(site.ctx, site.installed.SiteID, page)
		site.must(err)
		site.desk(http.MethodPut, "/api/v1/content/"+page.String()+"/redirects", admin.token, "", map[string]any{"create_only": true, "path": path, "status": 301, "expected_version": status.Version}, 200)
	}
	redirect(pages["products/pump en"].ContentID, "/products/old-pump")
	redirect(pages["products/pump ja"].ContentID, "/ja/products/old-pump")
	old["/products/old-pump/"], old["/ja/products/old-pump/"] = pages["products/pump en"].Title, pages["products/pump ja"].Title

	working := func(stage string) {
		t.Helper()
		for address, title := range old {
			if code, at, got := visit(address); code != 200 || got != title {
				t.Fatalf("%s: %s gave %d %q at %s, want %q", stage, address, code, got, at, title)
			}
		}
	}
	working("before")

	type refusal struct {
		Title     string
		Conflicts []string
		Total     int `json:"conflicts_total"`
	}
	garden := func(method, path string, body map[string]any, status int) (storage.Garden, refusal) {
		t.Helper()
		answer := site.desk(method, path, admin.token, "", body, status).Body.Bytes()
		var created storage.Garden
		var refused refusal
		if status < 300 {
			site.must(json.Unmarshal(answer, &created))
		} else {
			site.must(json.Unmarshal(answer, &refused))
		}
		return created, refused
	}
	body := map[string]any{"key": "products", "name": "Products", "address": "products", "all_types": true, "default_locale": "en", "locales": locales}
	if _, refused := garden(http.MethodPost, "/api/v1/gardens", body, 409); refused.Total != 10 || !slices.Contains(refused.Conflicts, "page /uk/products/pump") || !strings.Contains(refused.Title, "more") && len(refused.Title) < 200 {
		t.Fatalf("a garden over living pages: %+v", refused)
	}
	body["address"] = "products-move"
	products, _ := garden(http.MethodPost, "/api/v1/gardens", body, 201)
	here := "/api/v1/gardens/" + products.GardenID.String()
	move := func(group uuid.UUID) {
		t.Helper()
		var moved storage.GardenMoveResult
		site.must(json.Unmarshal(site.desk(http.MethodPost, here+"/move", admin.token, "", map[string]any{"translation_group_ids": []uuid.UUID{group}, "remove_path_prefix": "/products"}, 200).Body.Bytes(), &moved))
		if moved.RepublishedItems != 4 {
			t.Fatalf("moved %+v", moved)
		}
	}
	move(groups["products/pump"])
	working("between the two groups")
	if _, at, _ := visit("/ja/products/old-pump/"); at != "/products-move/ja/pump/" && at != "/ja/products-move/pump/" {
		t.Fatalf("the moved page is at %s", at)
	}

	// What does not belong to the garden still stands in its way, and all of it is named.
	redirect(about.ContentID, "/products/about-us")
	rule := func(source string, version int, method string) {
		t.Helper()
		input := map[string]any{"source": source, "expected_version": version}
		status := 204
		if method == http.MethodPut {
			input["target"], input["status"], status = "https://partner.example/list", 301, 200
		}
		site.desk(method, "/api/v1/redirects/external", admin.token, "", input, status)
	}
	rule("/products/list", 0, http.MethodPut)
	take := func(status int) (storage.Garden, refusal) {
		t.Helper()
		current, err := site.store.Garden(site.ctx, site.installed.SiteID, products.GardenID)
		site.must(err)
		return garden(http.MethodPut, here, map[string]any{"expected_version": current.Version, "address": "products"}, status)
	}
	_, refused := take(409)
	want := []string{"page /fr/products", "page /ja/products", "page /products", "redirect /products/about-us", "page /uk/products", "redirect rule /products/list"}
	if slices.Sort(want); !slices.Equal(slices.Sorted(slices.Values(refused.Conflicts)), want) {
		t.Fatalf("conflicts: %q", refused.Conflicts)
	}
	for _, conflict := range want {
		if !strings.Contains(refused.Title, conflict) {
			t.Errorf("the message does not name %q: %s", conflict, refused.Title)
		}
	}
	rule("/products/list", 1, http.MethodDelete)
	status, err := site.store.ContentStatus(site.ctx, site.installed.SiteID, about.ContentID)
	site.must(err)
	site.desk(http.MethodDelete, "/api/v1/content/"+about.ContentID.String()+"/redirects", admin.token, "", map[string]any{"path": "/products/about-us", "expected_version": status.Version}, 200)
	move(groups["products"])
	working("after the second group")

	// The address of the garden shows its start page, so that has to be the old page.
	if _, refused = take(409); refused.Total != 4 || !strings.Contains(refused.Title, "not the start page of the garden") {
		t.Fatalf("without a start page: %+v", refused)
	}
	home := map[string]uuid.UUID{}
	for _, locale := range locales {
		home[locale] = pages["products "+locale].ContentID
	}
	site.languages(products.GardenID, home, locales...)
	taken, _ := take(200)
	if taken.FullAddress != "/products" {
		t.Fatalf("the garden is at %s", taken.FullAddress)
	}
	working("after the garden took the address")
	for _, address := range []string{"/products/pump/", "/ja/products/pump/"} {
		if _, at, _ := visit(address); at != address {
			t.Errorf("%s leads to %s", address, at)
		}
	}
	// The addresses in between keep working, and pages of the garden can still change.
	if code, at, _ := visit("/products-move/pump/"); code != 200 || at != "/products/pump/" {
		t.Errorf("the address in between gave %d at %s", code, at)
	}
	site.must(site.store.VerifyContentSelections(site.ctx))
	site.must(site.store.VerifyReadingSettings(site.ctx))
}

// TestRedirectIntoGardenContract leads an address into another garden and
// follows that garden when its address changes.
func TestRedirectIntoGardenContract(t *testing.T) {
	site := newAgentSite(t)
	admin := site.administrator("rules-admin")
	site.languages(site.installed.HostID, nil, "en", "ja")
	north := site.garden(admin, "north")
	visit := site.visitor()
	guide := site.page(admin.id, north, "en", "guide")
	_, err := site.store.Publish(site.ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site.installed.SiteID, ContentID: guide.ContentID, ActorID: admin.id, ExpectedVersion: 1},
		HostID: north, Revision: 1, Path: "/guide", Visibility: "public"})
	site.must(err)
	set := func(source, target string, garden any, version, status int) storage.ExternalRedirect {
		t.Helper()
		var saved storage.ExternalRedirect
		answer := site.desk(http.MethodPut, "/api/v1/redirects/external", admin.token, "", map[string]any{"source": source, "target": target, "target_garden_id": garden, "status": 301, "expected_version": version}, status)
		if status == 200 {
			site.must(json.Unmarshal(answer.Body.Bytes(), &saved))
		}
		return saved
	}
	if saved := set("/handbook", "/guide", north, 0, 200); saved.TargetGardenID == nil || *saved.TargetGardenID != north {
		t.Fatalf("saved %+v", saved)
	}
	set("/manuals/*", "/*", north, 0, 200)
	set("/wrong", "/guide", uuid.New(), 0, 422)
	set("/wrong", "https://partner.example/", north, 0, 422)
	// The rule's own garden is the same as none.
	if saved := set("/own", "/start", site.installed.HostID, 0, 200); saved.TargetGardenID != nil {
		t.Fatalf("own garden: %+v", saved)
	}
	follow := func(address, want string, status int) {
		t.Helper()
		if code, at, _ := visit(address); code != status || at != want {
			t.Fatalf("%s gave %d at %s, want %d at %s", address, code, at, status, want)
		}
	}
	follow("/handbook/", "/north/guide/", 200)
	follow("/manuals/guide/", "/north/guide/", 200)

	current, err := site.store.Garden(site.ctx, site.installed.SiteID, north)
	site.must(err)
	change := func(fields map[string]any, status int) {
		t.Helper()
		current, err = site.store.Garden(site.ctx, site.installed.SiteID, north)
		site.must(err)
		fields["expected_version"] = current.Version
		site.desk(http.MethodPut, "/api/v1/gardens/"+north.String(), admin.token, "", fields, status)
	}
	change(map[string]any{"address": "nord"}, 200)
	follow("/handbook/", "/nord/guide/", 200)
	change(map[string]any{"state": "closed"}, 200)
	// A closed target is unavailable without disclosing its canonical address.
	follow("/handbook/", "/handbook/", 404)

	// A garden that redirects lead into stays until the redirects are gone.
	empty := site.garden(admin, "empty")
	rule := set("/later", "/soon", empty, 0, 200)
	refused := site.desk(http.MethodDelete, "/api/v1/gardens/"+empty.String()+"?expected_version=1", admin.token, "", nil, 409)
	if !strings.Contains(refused.Body.String(), "redirect rules") {
		t.Fatal(refused.Body)
	}
	site.desk(http.MethodDelete, "/api/v1/redirects/external", admin.token, "", map[string]any{"source": "/later", "expected_version": rule.Version}, 204)
	site.desk(http.MethodDelete, "/api/v1/gardens/"+empty.String()+"?expected_version=1", admin.token, "", nil, 204)
	history, err := site.store.ListExternalRedirectHistory(site.ctx, site.installed.SiteID, site.installed.HostID, "/later", 10)
	site.must(err)
	if len(history) != 2 || history[0].TargetGardenID == nil || *history[0].TargetGardenID != empty {
		t.Fatalf("history: %s", fmt.Sprint(history))
	}
}
