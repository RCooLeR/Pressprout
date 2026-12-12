package httpserver

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type agentDiscoveryFixture struct {
	contentAPIFixture
	reads  int
	layout storage.LanguageLayout
}

func (f *agentDiscoveryFixture) ReadPublicContent(ctx context.Context, site, host uuid.UUID, path string) (storage.PublicRenderGate, storage.PublicPage, error) {
	f.reads++
	if path == "/missing" {
		return storage.PublicRenderGate{}, storage.PublicPage{}, storage.ErrNotFound
	}
	return f.contentAPIFixture.ReadPublicContent(ctx, site, host, path)
}
func (f *agentDiscoveryFixture) PublicContentLocales(context.Context, uuid.UUID, uuid.UUID) (storage.LanguageLayout, error) {
	return f.layout, nil
}

func TestAgentDiscoveryLiveSelectionsAndValidators(t *testing.T) {
	f := &agentDiscoveryFixture{layout: storage.LanguageLayout{Default: "en", Locales: []string{"en", "uk", "ar"}}}
	f.page = storage.PublicPage{PublishedArticle: storage.PublishedArticle{PublishedItem: storage.PublishedItem{Locale: "uk", Title: "Native [title]\n<script>", Path: "/uk/Нова"}}, Documentation: &storage.PublicDocumentationIdentity{SoftwareRelease: "next", TopicID: "intro"}}
	api, err := NewContentAPI(uuid.New(), uuid.New(), "https://public.example", f, false, "deployment")
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{"/old", "/missing", "/uk/Нова"}
	handler, err := api.AgentDiscovery(paths)
	if err != nil {
		t.Fatal(err)
	}
	paths[0] = "/mutated"
	request := func(method, target, tag string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, target, nil)
		r.Header.Set("If-None-Match", tag)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: %d %s", method, target, w.Code, w.Body)
		}
		return w
	}
	const address = "https://public.example/llms.txt"
	w := request("GET", address, "", 200)
	body, tag := w.Body.String(), w.Header().Get("ETag")
	if !strings.Contains(body, `Native \[title\] \<script\>`) || strings.Count(body, "format=markdown") != 1 || !strings.Contains(body, "%2Fuk%2F%25D0%259D%25D0%25BE%25D0%25B2%25D0%25B0") || !strings.Contains(body, "Development documentation") || strings.Contains(body, "/missing") || strings.Contains(body, "/old") || strings.Contains(body, "mutated") {
		t.Fatalf("incorrect bounded public index: %s", body)
	}
	// Plain prose keeps its punctuation; only markup characters are escaped.
	for _, prose := range []string{"# public.example\n", "): Read-only JSON and Markdown routes, limits and pagination.\n", "language uk. Software release next; topic intro. Development documentation, not a released version.\n"} {
		if !strings.Contains(body, prose) {
			t.Fatalf("over-escaped prose %q in: %s", prose, body)
		}
	}
	if tag == "" || w.Header().Get("Content-Type") != "text/plain; charset=utf-8" || w.Header().Get("Cache-Control") != "no-cache" || w.Header().Get("X-Robots-Tag") != "noindex" {
		t.Fatal("incorrect discovery headers")
	}
	if f.reads != 3 {
		t.Fatal("selected routes not checked")
	}
	request("GET", address, tag, 304)
	if f.reads != 6 {
		t.Fatal("conditional response bypassed current publication")
	}
	head := request("HEAD", address, "", 200)
	if head.Body.Len() != 0 || head.Header().Get("ETag") != tag || head.Header().Get("Content-Length") != w.Header().Get("Content-Length") {
		t.Fatal("HEAD differs from GET")
	}
	f.page.NoIndex = true
	w = request("GET", address, tag, 200)
	if strings.Contains(w.Body.String(), "format=markdown") {
		t.Fatal("noindex page discovered")
	}
	f.page.NoIndex = false
	f.page.Body = []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"noindex":true}}`)
	w = request("GET", address, tag, 200)
	if strings.Contains(w.Body.String(), "format=markdown") {
		t.Fatal("published robots policy ignored")
	}
	f.page.Body = nil
	f.page.TypeKey = "guide"
	f.page.SEOSettings.Types = map[string]content.TypeSEO{"guide": {Robots: content.TypeRobots{NoIndex: true}}}
	if strings.Contains(request("GET", address, tag, 200).Body.String(), "format=markdown") {
		t.Fatal("current type robots policy ignored")
	}
	f.page.SEOSettings = content.SiteSEO{}
	f.layout.Locales = []string{"en", "ar"}
	if strings.Contains(request("GET", address, tag, 200).Body.String(), "format=markdown") {
		t.Fatal("removed public locale remains selected")
	}
	f.layout.Locales = []string{"en", "uk", "ar"}
	f.err = storage.ErrNotFound
	w = request("GET", address, tag, 200)
	if strings.Contains(w.Body.String(), "format=markdown") {
		t.Fatal("withdrawal retained selected title")
	}
	f.err = errors.New("database unavailable")
	failed := request("GET", address, tag, 503)
	if failed.Header().Get("ETag") != "" || failed.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("failed read reused index")
	}
	f.err = nil
	f.epoch = uuid.New()
	if request("GET", address, tag, 200).Header().Get("ETag") == tag {
		t.Fatal("restore epoch did not invalidate")
	}
	before := f.reads
	request("GET", "https://other.example/llms.txt", "", 404)
	request("GET", address+"?", "", 400)
	request("GET", address+"?path=/private", "", 400)
	request("POST", address, "", 405)
	request("GET", "https://public.example/%6clms.txt", "", 404)
	if f.reads != before {
		t.Fatal("invalid request read content")
	}
	f.page.Title = strings.Repeat("x", maxAgentDiscoveryBytes)
	request("GET", address, "", 503)
	f.page.Title = "Title"
	f.layout.Locales = []string{"en", "en"}
	request("GET", address, "", 503)
}

func TestAgentDiscoveryConfiguration(t *testing.T) {
	for _, paths := range [][]string{{""}, {"https://other.test/a"}, {"//other/a"}, {"/a?secret=yes"}, {"/a", "/a/"}, {"/uk/Нова", "/uk/%D0%9D%D0%BE%D0%B2%D0%B0"}, {"/llms.txt"}, {"/api/v1/content"}, {"/preview/token"}, {"/a/../b"}, make([]string, 33)} {
		if ValidateAgentDiscovery(paths) == nil {
			t.Fatalf("accepted invalid paths %q", paths)
		}
	}
	if err := ValidateAgentDiscovery([]string{"/", "/uk/Україна", "/ar/العربية"}); err != nil {
		t.Fatal(err)
	}
	if err := ValidateAgentDiscovery(nil); err != nil {
		t.Fatal(err)
	}
}
