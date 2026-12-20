package httpserver

import (
	"context"
	"encoding/json"
	"maps"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

type collectionAPIFixture struct {
	*contentAPIFixture
	gate        storage.PublicRenderGate
	size, reads int
	onRead      func(int)
	query       func(storage.ArchiveQuery, string, string) (storage.PublicTypeCollection, error)
	posts       func(*storage.ArchiveCursor) (storage.PostsPage, error)
}

func (f *collectionAPIFixture) ReadPublicContent(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicRenderGate, storage.PublicPage, error) {
	f.reads++
	if f.onRead != nil {
		f.onRead(f.reads)
	}
	return f.gate, f.page, f.err
}
func (f *collectionAPIFixture) ArchivePageSize(context.Context, uuid.UUID, uuid.UUID) (int, error) {
	return f.size, nil
}
func (f *collectionAPIFixture) ReadPublishedTypeCollection(_ context.Context, q storage.ArchiveQuery, ns, key string) (storage.PublicTypeCollection, error) {
	return f.query(q, ns, key)
}
func (f *collectionAPIFixture) ListPublishedType(ctx context.Context, q storage.ArchiveQuery, ns, key string) (string, []storage.PublishedItem, error) {
	page, err := f.ReadPublishedTypeCollection(ctx, q, ns, key)
	return page.Label, page.Items, err
}
func (f *collectionAPIFixture) ReadPostsPage(_ context.Context, _, _ uuid.UUID, _ string, after *storage.ArchiveCursor) (storage.PostsPage, error) {
	return f.posts(after)
}

func newCollectionAPI(t *testing.T) (*ContentAPI, *collectionAPIFixture, *rendering.Renderer) {
	t.Helper()
	theme, err := rendering.LoadLocalizedTheme(map[string]string{"layout-pets.html": "pets", "layout-pet.html": "pet", "archive-pet.html": "archive"}, nil, nil, "", nil, rendering.ThemeOptions{
		Layouts:      map[string]string{"pets": "Pets", "pet": "Pet"},
		ArchivePages: map[string]rendering.ArchivePageBinding{"pets": {Namespace: "shelter", Type: "pet", IndexFilter: "species"}},
		Collections:  map[string]rendering.CollectionQuery{"related": {Entry: "layout-pet.html", Namespace: "shelter", Type: "pet", Limit: 1, MatchField: "species"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	item := storage.PublishedItem{ContentID: uuid.New(), Locale: "en", Path: "/animals", Title: "Animals", Revision: 7, Generation: 3}
	f := &collectionAPIFixture{contentAPIFixture: &contentAPIFixture{epoch: uuid.New(), page: storage.PublicPage{PublishedArticle: storage.PublishedArticle{PublishedItem: item}, TypeNamespace: "core", TypeKey: "page", LayoutKey: "pets"}}, size: 1}
	f.gate = storage.PublicRenderGate{Item: item, TypeNamespace: "core", TypeKey: "page", LayoutKey: "pets"}
	api, err := NewContentAPI(uuid.New(), uuid.New(), "https://public.example", f, true, "", "https://reader.example")
	if err != nil {
		t.Fatal(err)
	}
	api.SetCollectionThemes(func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) { return theme, nil })
	return api, f, theme
}
func collectionRequest(t *testing.T, api *ContentAPI, method, query, tag string, want int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "https://public.example"+ContentAPIPath+"/content/collections"+query, nil)
	if tag != "" {
		r.Header.Set("If-None-Match", tag)
	}
	r.Header.Set("Origin", "https://reader.example")
	if method == "OPTIONS" {
		r.Header.Set("Access-Control-Request-Method", "GET")
	}
	w := httptest.NewRecorder()
	api.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s: HTTP%d %s", method, query, w.Code, w.Body)
	}
	if w.Header().Get("Access-Control-Allow-Origin") != "https://reader.example" {
		t.Fatal("missing allowed public CORS")
	}
	if want >= 400 && (w.Header().Get("ETag") != "" || w.Header().Get("Cache-Control") != "no-store") {
		t.Fatal("failed read released a validator")
	}
	return w
}
func TestContentAPICollectionsArchivePaginationAndPrivacy(t *testing.T) {
	api, f, _ := newCollectionAPI(t)
	row := storage.PublishedItem{ContentID: uuid.New(), Locale: "en", Path: "/cat", Title: "Cat", Revision: 314159, PublishedAt: time.Unix(100, 0).UTC(), Sticky: true,
		PublishedCard: &storage.PublishedCard{FeaturedImageURL: "/cover", FeaturedImageWidth: 200, FeaturedImageHeight: 100, Fields: content.ThemeFields{"species": {Kind: "text", State: "scalar", Value: "cat"}}}}
	calls, policy := 0, int64(3)
	f.query = func(q storage.ArchiveQuery, ns, key string) (storage.PublicTypeCollection, error) {
		calls++
		if q.SiteID != api.site || q.HostID != api.host || q.Locale != "en" || !q.AttachedPage || q.Limit != f.size+1 || ns != "shelter" || key != "pet" || !maps.Equal(q.ChoiceFilters, map[string]string{"species": "cat"}) {
			t.Fatalf("wrong native query: %+v", q)
		}
		items := []storage.PublishedItem{row, row}
		if q.After != nil {
			if q.After.ContentID != row.ContentID || q.After.Sticky {
				t.Fatal("archive cursor retained posts-only ordering")
			}
			items = nil
		}
		return storage.PublicTypeCollection{Label: "Pets", Items: items, Policy: policy, Choices: []storage.PublicArchiveChoice{{Key: "species", Label: "Species", Options: []storage.FieldChoice{{Value: "cat", Label: "Cat"}}}}}, nil
	}
	path := "?path=%2Fanimals&filter.species=cat"
	first := collectionRequest(t, api, "GET", path, "", 200)
	var dto contentAPICollections
	if err := json.Unmarshal(first.Body.Bytes(), &dto); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || len(dto.Collections) != 1 || len(dto.Collections[0].Items) != 1 || dto.Collections[0].Next == "" || len(dto.Collections[0].Choices) != 1 || dto.Collections[0].Items[0].Fields["species"].Value != "cat" || dto.Collections[0].Items[0].FeaturedImage == nil {
		t.Fatalf("incorrect public collection: %s", first.Body)
	}
	if strings.Contains(first.Body.String(), "revision") || strings.Contains(first.Body.String(), "314159") || strings.Contains(first.Body.String(), "schema_version") {
		t.Fatal("raw card metadata leaked")
	}
	tag := first.Header().Get("ETag")
	if tag == "" {
		t.Fatal("missing validator")
	}
	head := collectionRequest(t, api, "HEAD", path, "", 200)
	if head.Body.Len() != 0 || head.Header().Get("ETag") != tag {
		t.Fatal("HEAD differs")
	}
	collectionRequest(t, api, "GET", path, tag, 304)
	continuation, err := url.Parse(dto.Collections[0].URL)
	if err != nil {
		t.Fatal(err)
	}
	if continuation.Query().Get("filter.species") != "cat" || continuation.Query().Get("name") != "archive" {
		t.Fatal("continuation URL lost selection")
	}
	token := url.QueryEscape(dto.Collections[0].Next)
	collectionRequest(t, api, "GET", "?"+continuation.RawQuery+"&after="+token, "", 200)
	collectionRequest(t, api, "GET", path+"&after="+token, "", 200)
	collectionRequest(t, api, "GET", "?path=%2Fanimals&filter.species=dog&after="+token, "", 400)
	api.host = uuid.New()
	collectionRequest(t, api, "GET", path+"&after="+token, "", 400)
	// A cursor issued on this host remains bound to its schema and page size.
	fresh := collectionRequest(t, api, "GET", path, "", 200)
	if err := json.Unmarshal(fresh.Body.Bytes(), &dto); err != nil {
		t.Fatal(err)
	}
	policy++
	collectionRequest(t, api, "GET", path+"&after="+url.QueryEscape(dto.Collections[0].Next), "", 400)
	policy--
	f.size = 2
	collectionRequest(t, api, "GET", path+"&after="+url.QueryEscape(dto.Collections[0].Next), "", 400)
	f.size = 1
	oldEpoch := f.epoch
	f.epoch = uuid.New()
	collectionRequest(t, api, "GET", path+"&after="+url.QueryEscape(dto.Collections[0].Next), "", 400)
	f.epoch = oldEpoch
	api.images = false
	noMedia := collectionRequest(t, api, "GET", path, "", 200)
	if strings.Contains(noMedia.Body.String(), "featured_image") {
		t.Fatal("media advertised without storage")
	}
	for _, bad := range []string{"", "?path=%2Fanimals&path=%2Fanimals", "?path=%2Fanimals&filter.species=", "?path=%2Fanimals&limit=1", "?path=%2Fanimals&name=unknown", "?path=%2Fanimals&after=invalid"} {
		status := 400
		if strings.Contains(bad, "name=unknown") {
			status = 404
		}
		collectionRequest(t, api, "GET", bad, "", status)
	}
	collectionRequest(t, api, "OPTIONS", "", "", 204)
}
func TestContentAPICollectionChoiceRoundTrip(t *testing.T) {
	api, f, _ := newCollectionAPI(t)
	options := []storage.FieldChoice{
		{Value: "", Label: "Clear"}, {Value: "invalid\nvalue"},
		{Value: strings.Repeat("a", 256)}, {Value: strings.Repeat("b", 257)},
		{Value: strings.Repeat("я", content.MaxChoiceValueBytes/2)},
	}
	choices := []storage.PublicArchiveChoice{{Key: "species", Options: options[:2]}, {Key: "invalid\nkey", Options: options}}
	for _, key := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		choices = append(choices, storage.PublicArchiveChoice{Key: key, Options: options})
	}
	row := storage.PublishedItem{ContentID: uuid.New(), Locale: "en", Path: "/cat", PublishedAt: time.Unix(100, 0).UTC()}
	var got storage.ArchiveQuery
	f.query = func(q storage.ArchiveQuery, ns, key string) (storage.PublicTypeCollection, error) {
		got = q
		page := storage.PublicTypeCollection{Label: "Pets", Choices: choices, Policy: 1}
		if q.After == nil {
			page.Items = []storage.PublishedItem{row, {ContentID: uuid.New()}}
		}
		return page, nil
	}
	read := func(query string) contentAPICollection {
		t.Helper()
		w := collectionRequest(t, api, "GET", "?"+query, "", 200)
		var dto contentAPICollections
		if err := json.Unmarshal(w.Body.Bytes(), &dto); err != nil || len(dto.Collections) != 1 {
			t.Fatalf("archive projection: %v", err)
		}
		return dto.Collections[0]
	}
	discovery := read("path=%2Fanimals")
	if discovery.IndexFilter != "" || len(discovery.Choices) != 8 || len(discovery.Choices[0].Options) != 3 || options[0].Value != "" {
		t.Fatal("invalid choices leaked, valid choices lost or reader snapshot mutated")
	}
	for i, option := range discovery.Choices[0].Options {
		if option.Value != options[i+2].Value {
			t.Fatal("choice order or spelling changed")
		}
		params := url.Values{"path": {"/animals"}}
		for _, choice := range discovery.Choices {
			params.Set("filter."+choice.Key, option.Value)
		}
		page := read(params.Encode())
		continuation, err := url.Parse(page.URL)
		if err != nil || page.Next == "" {
			t.Fatalf("missing collection continuation: %v", err)
		}
		read(continuation.RawQuery + "&after=" + page.Next)
		if got.After == nil || got.After.ContentID != row.ContentID || len(got.ChoiceFilters) != 8 || got.ChoiceFilters["h"] != option.Value {
			t.Fatalf("lost cursor or selectors with %d-byte option", len(option.Value))
		}
	}
	collectionRequest(t, api, "GET", "?path=%2Fanimals&filter.a="+strings.Repeat("a", content.MaxChoiceValueBytes+1), "", 400)
}

func TestContentAPICollectionsRecheckWithdrawalAndChange(t *testing.T) {
	for _, change := range []string{"withdraw", "epoch", "choices", "membership", "source", "theme"} {
		t.Run(change, func(t *testing.T) {
			api, f, _ := newCollectionAPI(t)
			calls := 0
			changed := false
			f.query = func(storage.ArchiveQuery, string, string) (storage.PublicTypeCollection, error) {
				calls++
				page := storage.PublicTypeCollection{Label: "Pets", Policy: 1, Items: []storage.PublishedItem{}, Choices: []storage.PublicArchiveChoice{}}
				if changed && calls == 2 && change == "choices" {
					page.Choices = append(page.Choices, storage.PublicArchiveChoice{Key: "changed", Options: []storage.FieldChoice{{Value: "cat"}}})
				}
				if changed && calls == 2 && change == "membership" {
					page.Items = append(page.Items, storage.PublishedItem{ContentID: uuid.New(), Path: "/new", Title: "New"})
				}
				return page, nil
			}
			first := collectionRequest(t, api, "GET", "?path=%2Fanimals", "", 200)
			calls = 0
			changed = true
			f.reads = 0
			f.onRead = func(n int) {
				if n == 2 {
					switch change {
					case "withdraw":
						f.err = storage.ErrNotFound
					case "epoch":
						f.epoch = uuid.New()
					case "source":
						f.gate.Item.Revision++
					case "theme":
						f.page.LayoutKey = "pet"
					}
				}
			}
			want := 503
			if change == "withdraw" {
				want = 404
			}
			w := collectionRequest(t, api, "GET", "?path=%2Fanimals", first.Header().Get("ETag"), want)
			if strings.Contains(w.Body.String(), "/new") {
				t.Fatal("changed cards escaped revalidation")
			}
		})
	}
}
func TestContentAPICollectionsNativeRelatedAndPosts(t *testing.T) {
	api, f, theme := newCollectionAPI(t)
	f.page.TypeNamespace, f.page.TypeKey, f.page.LayoutKey = "shelter", "pet", "pet"
	f.page.Fields = content.ThemeFields{"species": {Kind: "text", State: "scalar", Value: "cat"}}
	f.query = func(q storage.ArchiveQuery, ns, key string) (storage.PublicTypeCollection, error) {
		if q.AttachedPage || q.Limit != 2 || q.ChoiceFilters["species"] != "cat" {
			t.Fatalf("related query drift: %+v", q)
		}
		return storage.PublicTypeCollection{Label: "Pets", Items: []storage.PublishedItem{f.page.PublishedItem, {ContentID: uuid.New(), Path: "/sibling", Title: "Sibling"}}}, nil
	}
	// Stable sibling identities are required for the release recheck.
	sibling := uuid.New()
	old := f.query
	f.query = func(q storage.ArchiveQuery, ns, key string) (storage.PublicTypeCollection, error) {
		v, e := old(q, ns, key)
		v.Items[1].ContentID = sibling
		return v, e
	}
	w := collectionRequest(t, api, "GET", "?path=%2Fanimals&name=related", "", 200)
	if strings.Contains(w.Body.String(), `"title":"Animals"`) || !strings.Contains(w.Body.String(), "Sibling") {
		t.Fatal("origin was not excluded")
	}
	if _, changed := theme.CollectionsFor("layout-pet.html")[0].Filters["species"]; changed {
		t.Fatal("mutated theme declaration")
	}
	collectionRequest(t, api, "GET", "?path=%2Fanimals&name=related&filter.species=cat", "", 400)
	collectionRequest(t, api, "GET", "?path=%2Fanimals&name=related&after=invalid", "", 400)
	f.page.Fields = nil
	collectionRequest(t, api, "GET", "?path=%2Fanimals&name=related", "", 404)
	f.page.IsPostsPage = true
	f.page.TypeNamespace, f.page.TypeKey = "core", "page"
	first := storage.PublishedItem{ContentID: uuid.New(), Locale: "en", Path: "/pinned", Title: "Pinned", Sticky: true, PublishedAt: time.Unix(100, 0).UTC()}
	f.posts = func(after *storage.ArchiveCursor) (storage.PostsPage, error) {
		rows := []storage.PublishedItem{first, {ContentID: uuid.New(), Path: "/older", PublishedAt: time.Unix(90, 0)}}
		if after != nil {
			if !after.Sticky || after.ContentID != first.ContentID {
				t.Fatal("lost sticky boundary")
			}
			rows = nil
		}
		return storage.PostsPage{Page: f.page.PublishedItem, PostsPerPage: 1, Items: rows}, nil
	}
	w = collectionRequest(t, api, "GET", "?path=%2Fanimals", "", 200)
	var dto contentAPICollections
	if err := json.Unmarshal(w.Body.Bytes(), &dto); err != nil {
		t.Fatal(err)
	}
	if len(dto.Collections) != 1 || dto.Collections[0].Kind != "posts" || !dto.Collections[0].Items[0].Sticky {
		t.Fatal("posts precedence/order lost")
	}
	collectionRequest(t, api, "GET", "?path=%2Fanimals&name=posts&after="+url.QueryEscape(dto.Collections[0].Next), "", 200)
	collectionRequest(t, api, "GET", "?path=%2Fanimals&filter.species=cat", "", 400)
}

func TestContentAPICollectionsEmptyRedirectAndRetiredHint(t *testing.T) {
	api, f, _ := newCollectionAPI(t)
	f.query = func(storage.ArchiveQuery, string, string) (storage.PublicTypeCollection, error) {
		return storage.PublicTypeCollection{Label: "Pets", Policy: 2, Items: []storage.PublishedItem{}, Choices: []storage.PublicArchiveChoice{}}, nil
	}
	empty := collectionRequest(t, api, "GET", "?path=%2Fanimals", "", 200)
	if strings.Contains(empty.Body.String(), "index_filter") {
		t.Fatal("retired public choice retained indexing hint")
	}
	detail := api.detail(f.page)
	if detail.CollectionsURL != "https://public.example"+ContentAPIPath+"/content/collections?path=%2Fanimals" {
		t.Fatalf("missing discovery URL: %s", detail.CollectionsURL)
	}
	many := url.Values{"path": {"/animals"}}
	for _, key := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"} {
		many.Set("filter."+key, "x")
	}
	collectionRequest(t, api, "GET", "?"+many.Encode(), "", 400)
	f.page.LayoutKey = "plain"
	all := collectionRequest(t, api, "GET", "?path=%2Fanimals", "", 200)
	var dto contentAPICollections
	if err := json.Unmarshal(all.Body.Bytes(), &dto); err != nil {
		t.Fatal(err)
	}
	if len(dto.Collections) != 0 {
		t.Fatal("ordinary page invented collections")
	}
	f.gate.Redirect = true
	f.gate.RedirectStatus = 301
	moved := collectionRequest(t, api, "GET", "?path=%2Fold&name=archive&filter.species=cat", "", 301)
	location, err := url.Parse(moved.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if location.Query().Get("path") != "/animals" || location.Query().Get("filter.species") != "cat" || location.Query().Get("name") != "archive" {
		t.Fatal("redirect lost selection")
	}
	f.err = storage.ErrNotFound
	collectionRequest(t, api, "GET", "?path=%2Fprivate", "", 404)
}

func TestContentAPICollectionsDefaultThemeReference(t *testing.T) {
	api, fixture, _ := newCollectionAPI(t)
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	fixture.page.TypeNamespace, fixture.page.TypeKey, fixture.page.LayoutKey = "reader", "story", ""
	fixture.gate.TypeNamespace, fixture.gate.TypeKey, fixture.gate.LayoutKey = "reader", "story", ""
	var want *storage.ThemeReference
	calls := 0
	api.SetCollectionThemes(func(_ context.Context, ref *storage.ThemeReference) (*rendering.Renderer, error) {
		calls++
		if want == nil {
			if ref != nil {
				t.Errorf("default theme received a managed release: %+v", ref)
				return nil, storage.ErrInvalid
			}
		} else if ref == nil || *ref != *want {
			t.Errorf("managed reference differs: %+v", ref)
			return nil, storage.ErrInvalid
		}
		return theme, nil
	})
	first := collectionRequest(t, api, "GET", "?path=%2Fanimals", "", 200)
	var data contentAPICollections
	if err := json.Unmarshal(first.Body.Bytes(), &data); err != nil || len(data.Collections) != 0 {
		t.Fatalf("default collections: %s", first.Body)
	}
	if calls != 2 {
		t.Fatalf("default theme was not rechecked: %d", calls)
	}
	collectionRequest(t, api, "HEAD", "?path=%2Fanimals", "", 200)
	collectionRequest(t, api, "GET", "?path=%2Fanimals", first.Header().Get("ETag"), 304)
	fixture.gate.Theme = storage.ThemeReference{ID: "reader.theme", Version: "1.0.0", Digest: strings.Repeat("a", 64)}
	want = &fixture.gate.Theme
	selected := collectionRequest(t, api, "GET", "?path=%2Fanimals", first.Header().Get("ETag"), 200)
	if selected.Header().Get("ETag") == first.Header().Get("ETag") {
		t.Fatal("theme change reused validator")
	}
}
