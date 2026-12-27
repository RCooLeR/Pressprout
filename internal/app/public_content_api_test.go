package app

import (
	"context"
	"encoding/json"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/ipaccess"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

type contentAPIGate struct {
	calls int
	deny  bool
}

func (g *contentAPIGate) Admin(string) http.Handler { return http.NotFoundHandler() }
func (g *contentAPIGate) Middleware(_ string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.calls++
		if g.deny {
			w.WriteHeader(403)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func TestPublicContentAPIContract(t *testing.T) {
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	writer, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer writer.Close()
	site, host, kind, actor, publicField, privateField := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	withoutClosingSlash(t, store, site)
	integerField := uuid.New()
	maximum := int64(math.MaxInt64)
	definition := storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "Library", Key: "Guide", Label: "Guide", Fields: []storage.FieldDefinition{{ID: publicField, Key: "subtitle", Kind: "text", Public: true}, {ID: privateField, Key: "secret", Kind: "text"}, {ID: integerField, Key: "exact_integer", Kind: "integer", Public: true}}}
	must(store.ProvisionType(ctx, definition))
	publicValue, privateValue := "Public field", "PRIVATE-API-FIELD"
	values := []storage.FieldValue{{ID: uuid.New(), FieldID: publicField, Kind: "text", State: "scalar", Text: &publicValue}, {ID: uuid.New(), FieldID: privateField, Kind: "text", State: "scalar", Ordinal: 1, Text: &privateValue}}
	values = append(values, storage.FieldValue{ID: uuid.New(), FieldID: integerField, Kind: "integer", State: "scalar", Ordinal: 2, Integer: &maximum})
	settings, err := store.ReadingSettings(ctx, site, host)
	must(err)
	settings.Locales = []storage.HomepageLocale{{Locale: "en"}, {Locale: "uk"}, {Locale: "ar"}}
	_, err = store.SetReadingSettings(ctx, site, host, 0, settings)
	must(err)
	publish := func(path, visibility string) storage.Snapshot {
		t.Helper()
		body := `{"format":"pressprout.blocks","version":1,"blocks":[{"id":"` + uuid.NewString() + `","type":"core.paragraph","version":1,"attrs":{"text":"Public paragraph"}}]}`
		locale := "en"
		if strings.HasPrefix(path, "/uk/") {
			locale = "uk"
		}
		if strings.HasPrefix(path, "/ar/") {
			locale = "ar"
		}
		draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: locale, Title: "Public guide", Slug: uuid.NewString(), Body: json.RawMessage(body), Values: values})
		must(err)
		_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}, HostID: host, Revision: draft.Revision, Path: path, Visibility: visibility})
		must(err)
		return draft
	}
	first := publish("/first", "public")
	_ = publish("/second", "public")
	_ = publish("/private", "private")
	ukDraft := publish("/uk/Україна", "public")
	_ = publish("/ar/العربية", "public")
	gate := &contentAPIGate{}
	guard := ipaccess.New(func(context.Context) ([]ipaccess.Rule, error) {
		return []ipaccess.Rule{{ID: uuid.New(), Prefix: netip.MustParsePrefix("192.0.2.0/24")}}, nil
	})
	must(guard.Refresh(ctx))
	turnOnModules(t, store, builtinmodules.HeadlessAPI)
	config := siteConfig{public: "https://public.example", themesDir: t.TempDir(), gate: gate, ipAccess: guard, clientAddr: func(r *http.Request) netip.Addr { addr, _ := netip.ParseAddrPort(r.RemoteAddr); return addr.Addr() }}
	handler, err := siteHandler(ctx, site, host, store, config)
	must(err)
	discoveryConfig := config
	discoveryConfig.llmsPaths = []string{"/first", "/private", "/missing"}
	discovery, err := siteHandler(ctx, site, host, store, discoveryConfig)
	must(err)
	readDiscovery := func(h http.Handler, tag, peer string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("GET", config.public+httpserver.AgentDiscoveryPath, nil)
		r.RemoteAddr = peer
		r.Header.Set("If-None-Match", tag)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("llms.txt: %d %s", w.Code, w.Body)
		}
		return w
	}
	request := func(h http.Handler, method, path, tag, peer string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, config.public+httpserver.ContentAPIPath+path, nil)
		req.RemoteAddr = peer
		if tag != "" {
			req.Header.Set("If-None-Match", tag)
		}
		req.Header.Set("Cookie", "__Host-pressprout=ignored; article-unlock=ignored")
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		if out.Code != want {
			t.Fatalf("%s %s = %d: %s", method, path, out.Code, out.Body)
		}
		return out
	}
	const allowed = "198.51.100.10:1234"
	branding := request(handler, "GET", "/site?locale=en", "", allowed, 200)
	var publicSite map[string]any
	must(json.Unmarshal(branding.Body.Bytes(), &publicSite))
	wantFields := []string{"date_format", "latest_articles", "locale", "public_origin", "site_title", "tagline", "time_format", "time_zone", "week_start"}
	if fields := slices.Sorted(maps.Keys(publicSite)); !slices.Equal(fields, wantFields) {
		t.Fatalf("unexpected public site fields: %v", fields)
	}
	if publicSite["public_origin"] != config.public || publicSite["locale"] != "en" || publicSite["latest_articles"] != true {
		t.Fatal("public site response has the wrong origin, locale or homepage mode")
	}
	request(handler, "HEAD", "/site?locale=en", "", allowed, 200)
	request(handler, "GET", "/site?locale=en", branding.Header().Get("ETag"), allowed, 304)
	request(handler, "GET", "/site?locale=en", "", "192.0.2.3:1234", 403)
	request(handler, "GET", "/site?locale=fr", "", allowed, 404)
	gate.deny = true
	request(handler, "GET", "/site?locale=en", branding.Header().Get("ETag"), allowed, 403)
	gate.deny = false
	discovered := readDiscovery(discovery, "", allowed, 200)
	discoveryTag := discovered.Header().Get("ETag")
	if !strings.Contains(discovered.Body.String(), "path=%2Ffirst") || strings.Contains(discovered.Body.String(), "path=%2Fprivate") || strings.Contains(discovered.Body.String(), privateValue) {
		t.Fatal("agent index did not honor public eligibility")
	}
	readDiscovery(discovery, discoveryTag, allowed, 304)
	// /llms.txt is the headless-api module too.
	turnOffModules(t, store, builtinmodules.HeadlessAPI)
	readDiscovery(discovery, "", allowed, 404)
	turnOnModules(t, store, builtinmodules.HeadlessAPI)
	readDiscovery(discovery, discoveryTag, "192.0.2.3:1234", 403)
	gate.deny = true
	readDiscovery(discovery, discoveryTag, allowed, 403)
	gate.deny = false
	corsConfig := config
	corsConfig.publicContentAPIOrigins = []string{"https://frontend.example"}
	corsHandler, err := siteHandler(ctx, site, host, store, corsConfig)
	must(err)
	browserRead := func(method, path, peer string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, config.public+httpserver.ContentAPIPath+path, nil)
		r.RemoteAddr = peer
		r.Header.Set("Origin", "https://frontend.example")
		if method == http.MethodOptions {
			r.Header.Set("Access-Control-Request-Method", "GET")
		}
		w := httptest.NewRecorder()
		corsHandler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("browser %s %s: %d %s", method, path, w.Code, w.Body)
		}
		return w
	}
	if w := browserRead("GET", "/content/resolve?path=%2Ffirst", allowed, 200); w.Header().Get("Access-Control-Allow-Origin") != "https://frontend.example" || strings.Contains(w.Body.String(), privateValue) {
		t.Fatal("configured public browser read lost its projection boundary")
	}
	browserRead("GET", "/content/resolve?path=%2Fprivate", allowed, 404)
	browserRead("OPTIONS", "/locales", allowed, 204)
	browserRead("OPTIONS", "/locales", "192.0.2.3:1234", 403)
	gate.deny = true
	if w := browserRead("OPTIONS", "/locales", allowed, 403); w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("preflight bypassed the deployment gate")
	}
	gate.deny = false
	response := request(handler, "GET", "/content/resolve?path=%2Ffirst", "", allowed, 200)
	body, tag := response.Body.String(), response.Header().Get("ETag")
	if !strings.Contains(body, "Public paragraph") || !strings.Contains(body, "Public field") || strings.Contains(body, privateValue) || strings.Contains(body, "schema_version") || tag == "" || response.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("public detail projection or response boundary failed")
	}
	if !strings.Contains(body, `"kind":"integer","state":"scalar","value":"9223372036854775807"`) {
		t.Fatal("MaxInt64 field was not an exact decimal string")
	}
	markdown := request(handler, "GET", "/content/resolve?path=%2Ffirst&format=markdown", "", allowed, 200)
	markdownTag := markdown.Header().Get("ETag")
	if !strings.Contains(markdown.Body.String(), "Public paragraph") || strings.Contains(markdown.Body.String(), privateValue) || markdownTag == tag || markdown.Header().Get("X-Pressprout-Markdown-Incomplete") != "true" {
		t.Fatal("Markdown did not use the public projection or signal omitted fields")
	}
	request(handler, "GET", "/content/resolve?path=%2Ffirst&format=markdown", markdownTag, allowed, 304)
	for _, locale := range []string{"uk", "ar"} {
		list := request(handler, "GET", "/content?locale="+locale, "", allowed, 200)
		var links struct {
			Items []struct {
				DetailURL string `json:"detail_url"`
			} `json:"items"`
		}
		must(json.Unmarshal(list.Body.Bytes(), &links))
		if len(links.Items) != 1 {
			t.Fatal("localized publication missing")
		}
		link, err := url.Parse(links.Items[0].DetailURL)
		must(err)
		request(handler, "GET", strings.TrimPrefix(link.RequestURI(), httpserver.ContentAPIPath), "", allowed, 200)
	}
	ukStatus, err := writer.ContentStatus(ctx, site, ukDraft.ContentID)
	must(err)
	_, err = writer.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: ukDraft.ContentID, ActorID: actor, ExpectedVersion: ukStatus.Version}, HostID: host, Revision: ukDraft.Revision, Path: "/uk/Нова", Visibility: "public"})
	must(err)
	oldPath := (&url.URL{Path: "/uk/Україна"}).EscapedPath()
	alias := request(handler, "GET", "/content/resolve?"+url.Values{"path": {oldPath}}.Encode(), "", allowed, 308)
	aliasTarget, err := url.Parse(alias.Header().Get("Location"))
	must(err)
	if !strings.HasPrefix(aliasTarget.Path, httpserver.ContentAPIPath+"/") {
		t.Fatal("retained alias redirected out of JSON API")
	}
	request(handler, "GET", strings.TrimPrefix(aliasTarget.RequestURI(), httpserver.ContentAPIPath), "", allowed, 200)
	markdownAlias := request(handler, "GET", "/content/resolve?"+url.Values{"path": {oldPath}, "format": {"markdown"}}.Encode(), "", allowed, 308)
	markdownTarget, err := url.Parse(markdownAlias.Header().Get("Location"))
	must(err)
	if markdownTarget.Query().Get("format") != "markdown" {
		t.Fatal("native route move lost Markdown selection")
	}
	localizedMarkdown := request(handler, "GET", strings.TrimPrefix(markdownTarget.RequestURI(), httpserver.ContentAPIPath), "", allowed, 200)
	if localizedMarkdown.Header().Get("Content-Language") != "uk" {
		t.Fatal("Markdown route changed language")
	}
	request(handler, "GET", "/content/resolve?path=%2Fbad%2525path", "", allowed, 400)
	head := request(handler, "HEAD", "/content/resolve?path=%2Ffirst", "", allowed, 200)
	if head.Body.Len() != 0 || head.Header().Get("ETag") != tag || head.Header().Get("Content-Length") != response.Header().Get("Content-Length") {
		t.Fatal("HEAD representation differs")
	}
	request(handler, "GET", "/content/resolve?path=%2Ffirst", tag, allowed, 304)
	request(handler, "GET", "/content/resolve?path=%2Fprivate", "", allowed, 404)
	request(handler, "GET", "/content/resolve?path=%2Fprivate&format=markdown", "", allowed, 404)
	listing := request(handler, "GET", "/content?locale=en&type=Library%2FGuide&limit=1", "", allowed, 200)
	var page struct {
		Items []struct {
			ID uuid.UUID `json:"id"`
		} `json:"items"`
		Next string `json:"next_cursor"`
	}
	must(json.Unmarshal(listing.Body.Bytes(), &page))
	if len(page.Items) != 1 || page.Next == "" {
		t.Fatal("first keyset page missing")
	}
	second := request(handler, "GET", "/content?locale=en&type=Library%2FGuide&limit=1&after="+url.QueryEscape(page.Next), "", allowed, 200)
	var next struct {
		Items []struct {
			ID uuid.UUID `json:"id"`
		} `json:"items"`
		Next string `json:"next_cursor"`
	}
	must(json.Unmarshal(second.Body.Bytes(), &next))
	if len(next.Items) != 1 || next.Next != "" || next.Items[0].ID == page.Items[0].ID {
		t.Fatal("keyset skipped or duplicated public publication")
	}
	request(handler, "GET", "/content?locale=uk&type=Library%2FGuide&after="+url.QueryEscape(page.Next), "", allowed, 400)
	request(handler, "GET", "/content?locale=en&release=latest", "", allowed, 400)
	request(handler, "GET", "/locales", "", allowed, 200)
	wrongHost := httptest.NewRequest("GET", "https://other.example"+httpserver.ContentAPIPath+"/locales", nil)
	wrongHost.RemoteAddr = allowed
	wrong := httptest.NewRecorder()
	handler.ServeHTTP(wrong, wrongHost)
	if wrong.Code != 404 {
		t.Fatal("public API accepted another origin")
	}
	types := request(handler, "GET", "/types?locale=en", "", allowed, 200)
	if !strings.Contains(types.Body.String(), `"namespace":"Library"`) {
		t.Fatal("public type metadata missing")
	}
	spec := request(handler, "GET", "/openapi.json", "", allowed, 200)
	var document struct {
		Paths map[string]json.RawMessage `json:"paths"`
	}
	must(json.Unmarshal(spec.Body.Bytes(), &document))
	for _, route := range []string{
		"/site", "/locales", "/navigation", "/terms", "/types", "/search",
		"/content", "/content/resolve", "/content/collections", "/openapi.json",
		"/documentation/releases", "/documentation/resolve",
	} {
		if document.Paths[route] == nil {
			t.Errorf("public OpenAPI route %s missing", route)
		}
	}
	count := gate.calls
	request(handler, "GET", "/locales", "", "192.0.2.3:1234", 403)
	if gate.calls != count+1 {
		t.Fatal("public API bypassed Gate")
	}
	gate.deny = true
	request(handler, "GET", "/locales", "", allowed, 403)
	request(handler, "GET", "/content/resolve?path=%2Ffirst&format=markdown", markdownTag, allowed, 403)
	gate.deny = false
	request(handler, "GET", "/content/resolve?path=%2Ffirst&format=markdown", markdownTag, "192.0.2.3:1234", 403)
	turnOffModules(t, store, builtinmodules.HeadlessAPI)
	request(handler, "GET", "/locales", "", allowed, 404)
	request(handler, "GET", "/content/resolve?path=%2Ffirst&format=markdown", markdownTag, allowed, 404)
	turnOnModules(t, store, builtinmodules.HeadlessAPI)
	config.admin = "https://public.example"
	shared, err := siteHandler(ctx, site, host, store, config)
	must(err)
	request(shared, "GET", "/locales", "", allowed, 200)
	editorial := httptest.NewRecorder()
	shared.ServeHTTP(editorial, httptest.NewRequest("GET", config.public+"/api/v1/content", nil))
	if editorial.Code != 401 {
		t.Fatal("public API weakened editorial authentication")
	}
	definition.Fields[0].Public = false
	definition.Fields[1].Public = true
	_, err = writer.UpdateTypeSchema(ctx, definition, 1)
	must(err)
	revoked := request(handler, "GET", "/content/resolve?path=%2Ffirst", tag, allowed, 200)
	if revoked.Header().Get("ETag") == tag || strings.Contains(revoked.Body.String(), "Public field") || strings.Contains(revoked.Body.String(), privateValue) {
		t.Fatal("current/retained policy did not revoke old field response")
	}
	status, err := writer.ContentStatus(ctx, site, first.ContentID)
	must(err)
	_, err = writer.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: first.ContentID, ActorID: actor, ExpectedVersion: status.Version}, HostID: host, Revision: first.Revision, Path: "/first", Visibility: "private"})
	must(err)
	request(handler, "GET", "/content/resolve?path=%2Ffirst", tag, allowed, 404)
	request(handler, "GET", "/content/resolve?path=%2Ffirst&format=markdown", markdownTag, allowed, 404)
	if strings.Contains(readDiscovery(discovery, discoveryTag, allowed, 200).Body.String(), "path=%2Ffirst") {
		t.Fatal("agent index retained private publication")
	}
	status, err = writer.ContentStatus(ctx, site, first.ContentID)
	must(err)
	_, err = writer.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: first.ContentID, ActorID: actor, ExpectedVersion: status.Version}, HostID: host, Revision: first.Revision, Path: "/first", Visibility: "public"})
	must(err)
	status, err = writer.ContentStatus(ctx, site, first.ContentID)
	must(err)
	must(writer.Unpublish(ctx, storage.PublicationChange{SiteID: site, ContentID: first.ContentID, ActorID: actor, ExpectedVersion: status.Version}))
	gone := request(handler, "GET", "/content/resolve?path=%2Ffirst", tag, allowed, 404)
	if gone.Header().Get("ETag") != "" || gone.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("withdrawn content returned old validator")
	}
}
