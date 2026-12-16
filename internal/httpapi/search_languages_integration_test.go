package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/semantic"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

type languageVectorFixture struct {
	settingsVectorIndex
	readyLanguages []string
	failedLocale   string
	items          []storage.PublishedItem
	calls          int
	limit          int
	onQuery        func()
}

func (i *languageVectorFixture) Ready(_ context.Context, scope semantic.Scope) (bool, error) {
	if scope.Locale == i.failedLocale {
		return false, fmt.Errorf("index unavailable")
	}
	return slices.Contains(i.readyLanguages, scope.Locale), nil
}

func (i *languageVectorFixture) Nearest(context.Context, semantic.Scope, []float32, int, float64) ([]storage.PublishedItem, error) {
	return i.items, nil
}

func (i *languageVectorFixture) ReadyLanguages(context.Context, semantic.Scope, []string) ([]string, error) {
	return i.readyLanguages, nil
}
func (i *languageVectorFixture) NearestLanguages(_ context.Context, _ semantic.Scope, locales []string, _ []float32, limit int, _ float64) ([]storage.PublishedItem, error) {
	i.calls++
	i.limit = limit
	if i.onQuery != nil {
		i.onQuery()
	}
	return i.items, nil
}

func TestSearchLanguagesHTTPContract(t *testing.T) {
	store, ctx := editorialAITestStore(t), t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, kind, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "search", Key: "article", Label: "Article"}))
	settings, err := store.ReadingSettings(ctx, site, host)
	must(err)
	settings.Locales = []storage.HomepageLocale{{Locale: "en"}, {Locale: "uk"}, {Locale: "ar"}}
	_, err = store.SetReadingSettings(ctx, site, host, 0, settings)
	must(err)
	publish := func(locale, title, path, visibility string) storage.Snapshot {
		t.Helper()
		draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: locale, Title: title, Slug: uuid.NewString(), Body: []byte(`[]`)})
		must(err)
		_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}, HostID: host, Revision: draft.Revision, Path: path, Visibility: visibility})
		must(err)
		return draft
	}
	en := publish("en", "shade English", "/garden", "public")
	ar := publish("ar", "shade العربية", "/ar/garden", "public")
	uk := publish("uk", "shade Українська", "/uk/garden", "public")
	private := publish("uk", "shade private", "/uk/private", "private")
	var inference atomic.Int32
	var unavailable atomic.Bool
	digest := strings.Repeat("a", 64)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprintf(w, `{"models":[{"name":"qwen3-embedding:0.6b","digest":%q}]}`, digest)
		case "/api/embed":
			inference.Add(1)
			if unavailable.Load() {
				http.Error(w, "unavailable", 503)
				return
			}
			fmt.Fprint(w, `{"model":"qwen3-embedding:0.6b","embeddings":[[1,0]]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	encoder, err := semantic.NewEncoder(provider.URL, "qwen3-embedding:0.6b", digest, 2)
	must(err)
	index := &languageVectorFixture{readyLanguages: []string{"en", "ar"}}
	search, err := semantic.NewSearch(store, index, encoder, uuid.Nil, time.Second, .64)
	must(err)
	q := storage.ArchiveQuery{SiteID: site, HostID: host, Locale: "en", Limit: 5}
	current, err := store.CurrentSearchEditions(ctx, q, []uuid.UUID{en.ContentID, ar.ContentID, uk.ContentID})
	must(err)
	for _, item := range current {
		if item.Locale != "uk" {
			index.items = append(index.items, item.PublishedItem)
		}
	}
	// An index is not trusted to return public coordinates or text.
	index.items = append(index.items, storage.PublishedItem{ContentID: private.ContentID, Locale: "en", Revision: 1, Generation: 1})
	theme, err := rendering.Load("")
	must(err)
	public, err := httpserver.NewPublicWithThemes(site, host, "https://public.example", store, func(context.Context) (*rendering.Renderer, error) { return theme, nil }, httpserver.PublicPageOptions{HybridSearch: search})
	must(err)
	request := func(method, query string, want int) string {
		t.Helper()
		out := httptest.NewRecorder()
		public.ServeHTTP(out, httptest.NewRequest(method, "https://public.example/_pressprout/en/search?"+query, nil))
		if out.Code != want {
			t.Fatalf("HTTP %d: %s", out.Code, out.Body)
		}
		return out.Body.String()
	}
	body := request("GET", "q=shade&scope=all&mode=hybrid", 200)
	for _, part := range []string{`name="scope" value="all" checked`, `lang="ar" dir="rtl"`, `hreflang="ar"`, `Arabic`, `/uk/garden`, `Some language indexes are not ready.`, `Search this language only`, `scope=all`} {
		if !strings.Contains(body, part) {
			t.Fatalf("missing %q in cross-language result", part)
		}
	}
	if inference.Load() != 1 || index.calls != 1 || index.limit != storage.SearchLanguageCandidateLimit(httpserver.DefaultSearchPageSize, 3) || strings.Contains(body, "shade private") {
		t.Fatal("inference/bounds/public hydration contract failed")
	}
	before := inference.Load()
	request("HEAD", "q=shade&scope=all&mode=hybrid", 200)
	request("GET", "q=shade&scope=unknown", 400)
	request("GET", "q=shade&scope=all&after=invalid", 400)
	if inference.Load() != before {
		t.Fatal("HEAD or invalid input invoked model")
	}
	ordinary := request("GET", "q=shade", 200)
	if strings.Contains(ordinary, `href="https://public.example/ar/garden"`) {
		t.Fatal("ordinary search widened to foreign language")
	}
	// Zero ready languages skips inference; keyword fallback keeps every locale.
	index.readyLanguages = nil
	body = request("GET", "q=shade&scope=all&mode=hybrid", 200)
	if inference.Load() != before || !strings.Contains(body, "/ar/garden") || !strings.Contains(body, "/uk/garden") {
		t.Fatal("unready index narrowed fallback or called model")
	}
	index.readyLanguages = []string{"en", "ar"}
	unavailable.Store(true)
	body = request("GET", "q=shade&scope=all&mode=hybrid", 200)
	if !strings.Contains(body, "/ar/garden") || !strings.Contains(body, "/uk/garden") {
		t.Fatal("offline encoder narrowed fallback")
	}
	unavailable.Store(false)
	for _, tc := range []struct {
		ready                []string
		failed, mode, reason string
	}{
		{[]string{"en", "ar", "uk"}, "", "hybrid", "index_ready"},
		{[]string{"en", "ar"}, "", "hybrid", "index_partial"},
		{[]string{"en", "ar"}, "uk", "hybrid", "index_partial"},
		{nil, "uk", "keyword", "index_unavailable"},
		{nil, "", "keyword", "index_unready"},
	} {
		index.readyLanguages, index.failedLocale = tc.ready, tc.failed
		status, err := search.SettingsStatus(ctx, site, host)
		must(err)
		if status.Reason != tc.reason || status.EffectiveMode != tc.mode {
			t.Fatalf("readiness %+v: %+v", tc, status)
		}
	}
	index.readyLanguages = []string{"en", "ar"}
	orchids := publish("en", "Orchids", "/orchids", "public")
	original := index.items
	for _, matched := range []bool{false, true} {
		index.items = nil
		want := orchids.ContentID
		if matched {
			for _, item := range original {
				if item.ContentID == en.ContentID {
					index.items = []storage.PublishedItem{item}
				}
			}
			want = en.ContentID
		}
		local, used, err := search.SearchHybrid(ctx, q, "what are orchids")
		must(err)
		if used != matched || len(local) != 1 || local[0].ContentID != want {
			t.Fatalf("definition search matched=%t: ranked=%t items=%+v", matched, used, local)
		}
		all, used, partial, err := search.SearchLanguages(ctx, q, "what are orchids")
		must(err)
		if used != matched || partial != matched || len(all) != 1 || all[0].ContentID != want {
			t.Fatalf("all-language definition search matched=%t: ranked=%t partial=%t items=%+v", matched, used, partial, all)
		}
	}
	index.items = original
	// Withdraw while the sidecar is running: final hydration must discard it.
	index.onQuery = func() {
		status, err := store.ContentStatus(ctx, site, ar.ContentID)
		must(err)
		must(store.Unpublish(ctx, storage.PublicationChange{SiteID: site, ContentID: ar.ContentID, ActorID: actor, ExpectedVersion: status.Version}))
	}
	items, ranked, partial, err := search.SearchLanguages(ctx, q, "unmatched")
	must(err)
	if !ranked || !partial || slices.ContainsFunc(items, func(item storage.SearchEdition) bool {
		return item.ContentID == ar.ContentID || item.ContentID == private.ContentID
	}) {
		t.Fatal("withdrawn/private vector candidate survived primary hydration")
	}
	index.onQuery = nil
	_, err = store.SaveSearchSettings(ctx, site, host, 0, storage.SearchSettings{Mode: "keyword"})
	must(err)
	before = inference.Load()
	request("GET", "q=shade&scope=all&mode=hybrid", 200)
	if inference.Load() != before {
		t.Fatal("disabled search profile invoked model")
	}
}
