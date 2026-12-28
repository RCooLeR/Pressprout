package storage_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPublicCacheContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if engine == "" || dsn == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("cache contract requires a configured disposable database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := storage.Migrate(ctx, engine, dsn); err != nil {
		t.Fatal(err)
	}
	pool := func() *storage.Store {
		t.Helper()
		store, err := storage.Open(ctx, engine, dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { store.Close() })
		if err := store.CheckSchema(ctx); err != nil {
			t.Fatal(err)
		}
		return store
	}
	a, b := pool(), pool()
	site, host, typ, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if _, err := a.SavePermalinkBases(ctx, site, 0, storage.PermalinkBases{TrailingSlash: new(false)}); err != nil {
		t.Fatal(err)
	}
	if err := a.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "cache", Key: "resource", Label: "Cached resource"}); err != nil {
		t.Fatal(err)
	}
	makeDraft := func(locale string, group uuid.UUID) storage.Snapshot {
		t.Helper()
		draft, err := a.CreateDraft(ctx, storage.CreateDraftInput{
			SiteID: site, TypeID: typ, Locale: locale, TranslationGroupID: group, Title: "Library guide " + locale,
			Slug: "guide", Body: []byte(`[]`), OwnerID: actor, EditorID: actor,
		})
		if err != nil {
			t.Fatal(err)
		}
		return draft
	}
	en := makeDraft("en", uuid.Nil)
	uk := makeDraft("uk", en.TranslationGroupID)
	publish := func(contentID uuid.UUID, path, visibility string, expected, rev int64) {
		t.Helper()
		if _, err := b.Publish(ctx, storage.PublishInput{
			PublicationChange: storage.PublicationChange{SiteID: site, ContentID: contentID, ActorID: actor, ExpectedVersion: expected},
			HostID:            host, Revision: rev, Path: path, Visibility: visibility,
		}); err != nil {
			t.Fatal(err)
		}
	}
	publish(en.ContentID, "/en/guide", "public", 1, 1)
	publish(uk.ContentID, "/uk/guide", "public", 1, 1)

	builtin, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	active, err := rendering.LoadEntries(map[string]string{"single.html": `{{.Head}}<h1>Installed {{.Content.Title}}</h1>`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ref := storage.ThemeReference{ID: "example.reference", Version: "1.0.0", Digest: strings.Repeat("a", 64)}
	var renders atomic.Int32
	resolve := func(_ context.Context, candidate *storage.ThemeReference) (*rendering.Renderer, error) {
		renders.Add(1)
		if candidate == nil {
			return builtin, nil
		}
		if *candidate != ref {
			return nil, storage.ErrInvalid
		}
		return active, nil
	}
	tracesA, tracesB := diagnostics.NewStore(8, time.Minute), diagnostics.NewStore(8, time.Minute)
	const origin = "https://public.example"
	makeHandler := func(store *storage.Store, traces *diagnostics.Store) http.Handler {
		t.Helper()
		h, err := httpserver.NewCachedPublic(site, host, origin, store, resolve, httpserver.PublicCacheOptions{
			PublicPageOptions: httpserver.PublicPageOptions{TraceStore: traces},
		})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	one, two := makeHandler(a, tracesA), makeHandler(b, tracesB)
	request := func(h http.Handler, method, path, tag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, origin+path, nil)
		if tag != "" {
			r.Header.Set("If-None-Match", tag)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	get := func(h http.Handler, path, tag string) *httptest.ResponseRecorder {
		return request(h, http.MethodGet, path, tag)
	}
	first, second := get(one, "/en/guide", ""), get(two, "/en/guide", "")
	oldTag := first.Header().Get("ETag")
	if first.Code != 200 || second.Code != 200 || oldTag == "" || oldTag != second.Header().Get("ETag") ||
		!strings.Contains(first.Body.String(), `hreflang="uk"`) || renders.Load() != 2 {
		t.Fatalf("initial independent fills failed: codes %d/%d, theme resolutions %d", first.Code, second.Code, renders.Load())
	}
	for i, h := range []http.Handler{one, two} {
		warm := request(h, http.MethodHead, "/en/guide", oldTag)
		if warm.Code != 304 || warm.Header().Get("Cache-Status") != "Pressprout; hit" || renders.Load() != 2 {
			t.Fatalf("instance %d rendered or missed a warm validator: %d %v", i, warm.Code, warm.Header())
		}
		trace := []*diagnostics.Store{tracesA, tracesB}[i].Latest(site, 1)
		if len(trace) != 1 || trace[0].RenderUS != 0 || len(trace[0].Operations) != 2 ||
			trace[0].Operations[0].Name != "public_route_gate" || trace[0].Operations[1].Name != "public_render_dependencies" {
			t.Fatalf("warm gate performed unbounded reads: %+v", trace)
		}
	}

	next, err := b.SaveDraft(ctx, storage.SaveDraftInput{
		ContentID: en.ContentID, TypeID: typ, EditorID: actor, ExpectedVersion: 2,
		Title: "Unpublished changes", Slug: "guide", Body: []byte(`[]`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if stillPublic := get(one, "/en/guide", oldTag); stillPublic.Code != 304 {
		t.Fatalf("draft save changed the public representation: %d", stillPublic.Code)
	}

	publish(uk.ContentID, "/uk/guide", "private", 2, 1)
	for _, h := range []http.Handler{one, two} {
		afterAlternate := get(h, "/en/guide", oldTag)
		if afterAlternate.Code != 200 || strings.Contains(afterAlternate.Body.String(), `hreflang="uk"`) {
			t.Fatalf("alternate visibility change reused old HTML: %d %s", afterAlternate.Code, afterAlternate.Body.String())
		}
	}
	if _, err := a.SetTheme(ctx, site, 0, &ref); err != nil {
		t.Fatal(err)
	}
	var installedTag string
	for _, h := range []http.Handler{one, two} {
		themed := get(h, "/en/guide", "")
		if themed.Code != 200 || !strings.Contains(themed.Body.String(), "Installed Library guide") {
			t.Fatalf("active theme invalidation failed: %d %s", themed.Code, themed.Body.String())
		}
		installedTag = themed.Header().Get("ETag")
	}
	if _, err := b.SetTheme(ctx, site, 1, &ref); err != nil {
		t.Fatal(err)
	}
	if same := get(one, "/en/guide", installedTag); same.Code != 304 || same.Header().Get("Cache-Status") != "Pressprout; hit" {
		t.Fatalf("selecting an identical release changed the cached representation: %d %v", same.Code, same.Header())
	}
	disabled, err := httpserver.NewCachedPublic(site, host, origin, b, resolve, httpserver.PublicCacheOptions{Disable: true})
	if err != nil {
		t.Fatal(err)
	}
	if baseline := get(disabled, "/en/guide", installedTag); baseline.Code != 304 ||
		baseline.Header().Get("Cache-Status") != "Pressprout; fwd=bypass" {
		t.Fatalf("disabling cache changed representation semantics: %d %v", baseline.Code, baseline.Header())
	}
	publish(en.ContentID, "/en/updated", "public", next.Version, next.Revision)
	for _, h := range []http.Handler{one, two} {
		fromOldRoute := get(h, "/en/guide", oldTag)
		if fromOldRoute.Code != 308 || fromOldRoute.Header().Get("Location") != origin+"/en/updated" {
			t.Fatalf("old cached URL bypassed canonical route: %d %v", fromOldRoute.Code, fromOldRoute.Header())
		}
		fromCurrentRoute := get(h, "/en/updated", "")
		if fromCurrentRoute.Code != 200 || !strings.Contains(fromCurrentRoute.Body.String(), "Installed Unpublished changes") {
			t.Fatalf("newly published revision not visible: %d %s", fromCurrentRoute.Code, fromCurrentRoute.Body.String())
		}
	}
	if err := b.Unpublish(ctx, storage.PublicationChange{SiteID: site, ContentID: en.ContentID, ActorID: actor, ExpectedVersion: next.Version + 1}); err != nil {
		t.Fatal(err)
	}
	for _, h := range []http.Handler{one, two} {
		stale := get(h, "/en/updated", "*")
		if stale.Code != 404 || stale.Header().Get("ETag") != "" || stale.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("warm instance disclosed withdrawn page: %d %v", stale.Code, stale.Header())
		}
	}
}
