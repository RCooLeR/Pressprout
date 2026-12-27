package app

import (
	"bytes"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const readerFixtureOrigin = "https://reader.example.test"

// readerRequest keeps submitted secrets and returned cookies out of failure output.
func readerRequest(t *testing.T, h http.Handler, method, path, password, origin, etag string, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
	t.Helper()
	var form string
	if method == http.MethodPost {
		form = url.Values{"password": {password}}.Encode()
	}
	r := httptest.NewRequest(method, readerFixtureOrigin+path, strings.NewReader(form)).WithContext(t.Context())
	if method == http.MethodPost {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
	}
	if etag != "" {
		r.Header.Set("If-None-Match", etag)
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s returned %d, want %d", method, path, w.Code, want)
	}
	return w
}

func TestArticlePasswordPublicContract(t *testing.T) {
	dsn, db := os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_DATABASE")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || dsn == "" {
		t.Skip("requires a disposable database")
	}
	if !regexp.MustCompile(`^ps_[a-f0-9]{32}$`).MatchString(db) {
		t.Fatal("expected an isolated contract database")
	}
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	checkBackupTestDSN(t, engine, dsn, db)
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(storage.Migrate(ctx, engine, dsn))
	left, err := storage.Open(ctx, engine, dsn)
	check(err)
	defer left.Close()
	right, err := storage.Open(ctx, engine, dsn)
	check(err)
	defer right.Close()
	site, host, kind := uuid.New(), uuid.New(), uuid.New()
	withoutClosingSlash(t, left, site)
	dir := t.TempDir()
	cfg := siteConfig{public: readerFixtureOrigin, themesDir: t.TempDir(), privateFiles: dir, cacheEpoch: uuid.NewString()}
	node := func(store *storage.Store, hostID uuid.UUID) http.Handler {
		h, err := siteHandler(ctx, site, hostID, store, cfg)
		check(err)
		return h
	}
	first, second := node(left, host), node(right, host)
	publisher, err := access.New(left).CreateUser(ctx, site, "edition-publisher", uuid.NewString(), access.Admin, "", true)
	check(err)
	check(left.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "reader", Key: "resource", Label: "Resource"}))
	cover := importTestCover(t, ctx, left, dir, site, uuid.Nil, 120, 60)
	check(downloads.PrepareFeaturedImage(ctx, dir, left, site, cover.ID))
	const title = "Private reading room edition"
	const draftTitle = "Unreleased revision with different title"
	const route = "/uk/reading-room"
	draft, err := left.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: publisher, EditorID: publisher,
		Locale: "uk", Title: title, Slug: "reading-room", Body: []byte("[]"), FeaturedImageVersionID: &cover.ID})
	check(err)
	change := storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: publisher, ExpectedVersion: draft.Version}
	publish := func(visibility string, rev int64) {
		_, err := left.Publish(ctx, storage.PublishInput{PublicationChange: change, HostID: host, Path: route, Revision: rev, Visibility: visibility})
		check(err)
		change.ExpectedVersion++
	}
	publish("public", 1)
	oldPublic := readerRequest(t, second, "GET", route, "", "", "", nil, 200)
	tag := oldPublic.Header().Get("ETag")
	if tag == "" {
		t.Fatal("fixture did not warm the shared public path")
	}
	publish("private", 1)
	readerRequest(t, second, "GET", route, "", "", tag, nil, 404)
	setPassword := func(pass string) {
		v, err := access.NewPasswordVerifier(pass)
		check(err)
		check(left.SetArticlePassword(ctx, change, v))
		change.ExpectedVersion++
	}
	firstPassword := uuid.NewString()
	setPassword(firstPassword)
	saved, err := left.SaveDraft(ctx, storage.SaveDraftInput{ContentID: draft.ContentID, TypeID: kind, EditorID: publisher,
		ExpectedVersion: change.ExpectedVersion, Title: draftTitle, Slug: "reading-room", Body: []byte("[]")})
	check(err)
	change.ExpectedVersion = saved.Version
	challenge := readerRequest(t, second, "GET", route, "", "", tag, nil, 200)
	if strings.Contains(challenge.Body.String(), title) || !strings.Contains(challenge.Body.String(), "Пароль до статті") ||
		challenge.Header().Get("ETag") != "" || !strings.Contains(challenge.Header().Get("X-Robots-Tag"), "noindex") {
		t.Fatal("locked response exposed the edition or reused its public validator")
	}
	publicImage := content.FeaturedImagePath(draft.ContentID, cover.ID, content.JPEGRendition)
	privateImage := route + "?pp_asset=featured." + cover.ID.String()
	readerRequest(t, first, "GET", publicImage, "", "", "", nil, 404)
	readerRequest(t, second, "GET", privateImage, "", "", tag, nil, 404)
	readerRequest(t, first, "POST", route, firstPassword, "https://elsewhere.example", "", nil, 403)
	readerRequest(t, first, "POST", route, "incorrect fixture input", readerFixtureOrigin, "", nil, 403)
	unlock := func(pass string) *http.Cookie {
		response := readerRequest(t, first, "POST", route, pass, readerFixtureOrigin, "", nil, 303)
		cookies := response.Result().Cookies()
		if response.Header().Get("Location") != readerFixtureOrigin+route || len(cookies) != 1 ||
			!cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].Domain != "" || cookies[0].Path != route {
			t.Fatal("unlock did not redirect to the edition with a host-only, path-scoped reader cookie")
		}
		return cookies[0]
	}
	reader := unlock(firstPassword)
	// Use the very same grant on discovery endpoints. Reader access is local
	// to the canonical article and cannot promote an edition into a listing.
	shard := uuid.Nil.String() + "." + uuid.Nil.String() + ".xml"
	for _, address := range []string{"/_pressprout/uk/archive", "/_pressprout/uk/feed.rss",
		"/_pressprout/uk/feed.atom", "/_pressprout/uk/search?q=reading", "/sitemap-" + shard, "/sitemap-images-" + shard} {
		list := readerRequest(t, second, "GET", address, "", "", "", reader, 200)
		if strings.Contains(list.Body.String(), route) || strings.Contains(list.Body.String(), title) ||
			strings.Contains(list.Body.String(), cover.ID.String()) {
			t.Fatalf("private edition appeared in %s", address)
		}
	}
	page := readerRequest(t, second, "GET", route, "", "", tag, reader, 200)
	if !strings.Contains(page.Body.String(), title) || strings.Contains(page.Body.String(), draftTitle) ||
		!strings.Contains(page.Body.String(), privateImage) || page.Header().Get("ETag") != "" ||
		!strings.Contains(page.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("reader did not receive the private published edition and its scoped cover")
	}
	image := readerRequest(t, second, "GET", privateImage, "", "", tag, reader, 200)
	info, err := jpeg.DecodeConfig(bytes.NewReader(image.Body.Bytes()))
	check(err)
	if info.Width != 120 || image.Header().Get("ETag") != "" || bytes.Contains(image.Body.Bytes(), []byte(featuredSourceMarker)) {
		t.Fatal("private delivery did not serve the approved JPEG")
	}
	readerRequest(t, second, "GET", publicImage, "", "", "", reader, 404)
	readerRequest(t, node(right, uuid.New()), "GET", route, "", "", "", reader, 404)
	head := readerRequest(t, first, "HEAD", route, "", "", tag, reader, 200)
	if head.Body.Len() > 0 {
		t.Fatal("HEAD emitted the article body")
	}
	nextPassword := uuid.NewString()
	setPassword(nextPassword)
	readerRequest(t, second, "GET", privateImage, "", "", "", reader, 404)
	readerRequest(t, first, "POST", route, firstPassword, readerFixtureOrigin, "", nil, 403)
	reader = unlock(nextPassword)
	publish("private", saved.Revision)
	readerRequest(t, second, "GET", route, "", "", tag, reader, 404)
	readerRequest(t, second, "GET", privateImage, "", "", "", reader, 404)
	publish("public", saved.Revision)
	readerRequest(t, second, "GET", privateImage, "", "", "", reader, 404)
	released := readerRequest(t, second, "GET", route, "", "", tag, nil, 200)
	if !strings.Contains(released.Body.String(), draftTitle) {
		t.Fatal("public site lost the new public edition")
	}
}
