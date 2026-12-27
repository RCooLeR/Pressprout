package app

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Exercise the public URL across two independent pools. Opening a fallback
// must never turn an unavailable edition into a crawlable article.
func TestArticleLanguageFallbackHTTPContract(t *testing.T) {
	_, _, writer, reader := nativeAppStores(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, typ := uuid.New(), uuid.New(), uuid.New()
	withoutClosingSlash(t, writer, site)
	actor, err := writer.CreateSiteUser(ctx, site, "publisher", "fixture-verifier", storage.UserGrant{Role: "admin"}, true)
	must(err)
	must(writer.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "editorial", Key: "note", Label: "Note"}))
	_, err = writer.SetReadingSettings(ctx, site, host, 0, storage.ReadingSettings{DefaultLocale: "en", Locales: []storage.HomepageLocale{{Locale: "en"}, {Locale: "uk"}, {Locale: "fr"}}})
	must(err)
	draft := func(locale string, group uuid.UUID, body string) storage.Snapshot {
		t.Helper()
		item, err := writer.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, TranslationGroupID: group,
			OwnerID: actor, EditorID: actor, Locale: locale, Title: "A note", Slug: "note", Body: []byte(body)})
		must(err)
		return item
	}
	publish := func(item storage.Snapshot, path, visibility string) {
		t.Helper()
		_, err := writer.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site,
			ContentID: item.ContentID, ActorID: actor, ExpectedVersion: item.Version}, HostID: host, Revision: item.Revision, Path: path, Visibility: visibility})
		must(err)
	}
	en := draft("en", uuid.Nil, "[]")
	uk := draft("uk", en.TranslationGroupID, "[]")
	fr := draft("fr", en.TranslationGroupID, `{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"noindex":true}}`)
	publish(en, "/en/note", "public")
	publish(fr, "/fr/note", "public")
	private := draft("en", uuid.Nil, "[]")
	publish(private, "/en/private", "private")
	const origin = "https://reader.example.test"
	const selector = "?_pressprout_language"
	serve := func(hid uuid.UUID, fallback string) http.Handler {
		t.Helper()
		h, err := siteHandler(ctx, site, hid, reader, siteConfig{public: origin, themesDir: t.TempDir(), contentFallbackLocale: fallback})
		must(err)
		return h
	}
	request := func(h http.Handler, method, path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, method, origin+path, nil)
		req.Header.Set("Accept-Language", "uk-UA, en;q=0.5")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: got %d, want %d", method, path, w.Code, want)
		}
		return w
	}
	h := serve(host, "en")
	page := request(h, "GET", "/en/note", 200).Body.String()
	if !strings.Contains(page, "<summary>Choose a language</summary>") || !strings.Contains(page, "/en/note"+selector+"=uk") ||
		strings.Contains(page, selector+`"`) || strings.Contains(page, `hreflang="uk"`) || strings.Contains(page, `hreflang="fr"`) {
		t.Fatal("language picker or published-only alternate links incorrect")
	}
	if body := request(serve(host, ""), "GET", "/en/note", 200).Body.String(); strings.Contains(body, selector) {
		t.Fatal("picker advertised when disabled")
	}
	chooser := request(h, "GET", "/en/note"+selector, 200)
	if chooser.Header().Get("Content-Language") != "uk" || !strings.Contains(chooser.Body.String(), "Обрати мову") ||
		!strings.Contains(chooser.Body.String(), "Відкриється мовою") || !strings.Contains(chooser.Body.String(), `aria-current="page"`) ||
		chooser.Header().Get("X-Robots-Tag") != "noindex, follow" || !strings.Contains(chooser.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("chooser lacks localized fallback, current language or reuse policy")
	}
	if head := request(h, "HEAD", "/en/note"+selector, 200); head.Body.Len() != 0 || head.Header().Get("Content-Type") != chooser.Header().Get("Content-Type") {
		t.Fatal("HEAD did not describe the same localized choice")
	}
	target := func(source, locale, path string) {
		t.Helper()
		got := request(h, "GET", source+selector+"="+locale, http.StatusFound)
		if got.Header().Get("Location") != origin+path || !strings.Contains(got.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("wrong or cacheable target for %s from %s: %s", locale, source, got.Header().Get("Location"))
		}
	}
	target("/en/note", "uk", "/en/note")
	target("/en/note", "fr", "/en/note")
	request(h, "GET", "/uk/note"+selector, 404)
	request(h, "GET", "/fr/note"+selector, 404)
	request(h, "GET", "/en/private"+selector, 404)
	request(h, "GET", "/en/note/"+selector, 404)
	request(h, "GET", "/en/%2F"+selector, 400)
	request(h, "GET", "/en/note"+selector+"=de", 404)
	request(h, "GET", "/en/note"+selector+"=uk&_pressprout_language=en", 400)
	request(serve(uuid.New(), "en"), "GET", "/en/note"+selector, 404)
	request(serve(host, "fr"), "GET", "/en/note"+selector+"=uk", 404)
	ukPath := "/uk/" + url.PathEscape("нотатки")
	publish(uk, ukPath, "public")
	if body := request(h, "GET", "/en/note", 200).Body.String(); !strings.Contains(body, `href="`+origin+ukPath+`" hreflang="uk"`) {
		t.Fatal("publishing a translation did not refresh the inline choice")
	}
	target("/en/note", "uk", ukPath)
	target(ukPath, "en", "/en/note")
	status, err := writer.ContentStatus(ctx, site, uk.ContentID)
	must(err)
	must(writer.Unpublish(ctx, storage.PublicationChange{SiteID: site, ContentID: uk.ContentID, ActorID: actor, ExpectedVersion: status.Version}))
	target("/en/note", "uk", "/en/note")
	request(h, "GET", ukPath+selector, 404)
}
