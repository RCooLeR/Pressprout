package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/semantic"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type settingsVectorIndex struct {
	ready   bool
	queries int
}

func (i *settingsVectorIndex) Prepare(context.Context) error { return nil }
func (i *settingsVectorIndex) Close() error                  { return nil }
func (i *settingsVectorIndex) Ready(context.Context, semantic.Scope) (bool, error) {
	return i.ready, nil
}
func (i *settingsVectorIndex) Nearest(context.Context, semantic.Scope, []float32, int, float64) ([]storage.PublishedItem, error) {
	i.queries++
	return nil, nil
}
func (i *settingsVectorIndex) Rebuild(context.Context, semantic.Scope, func(func(storage.PublishedItem) (bool, error), func(storage.PublishedItem, [][]float32) error) error) error {
	return nil
}

func TestSearchSettingsHTTPContract(t *testing.T) {
	store, ctx := editorialAITestStore(t), t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, kind := uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "core", Key: "post", Label: "Post"}))
	identity := access.New(store)
	login := func(name string, role access.Role) (uuid.UUID, string) {
		t.Helper()
		password := uuid.NewString()
		actor, err := identity.CreateUser(ctx, site, name, password, role, "", role == access.Admin)
		must(err)
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return actor, session.Token
	}
	actor, operator := login("search-operator", access.Admin)
	_, editor := login("search-editor", access.Editor)
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Garden shade", Slug: "garden", Body: json.RawMessage(`[]`)})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}, HostID: host, Revision: draft.Revision, Path: "/garden", Visibility: "public"})
	must(err)
	var inference atomic.Int32
	digest := strings.Repeat("a", 64)
	var disableDuringInference atomic.Bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprintf(w, `{"models":[{"name":"qwen3-embedding:0.6b","digest":%q}]}`, digest)
		case "/api/embed":
			inference.Add(1)
			if disableDuringInference.Load() {
				if _, err := store.SaveSearchSettings(ctx, site, host, 2, storage.SearchSettings{Mode: "keyword"}); err != nil {
					t.Error(err)
				}
			}
			fmt.Fprint(w, `{"model":"qwen3-embedding:0.6b","embeddings":[[1,0]]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	encoder, err := semantic.NewEncoder(provider.URL, "qwen3-embedding:0.6b", digest, 2)
	must(err)
	index := &settingsVectorIndex{ready: true}
	search, err := semantic.NewSearch(store, index, encoder, uuid.Nil, time.Second, .64)
	must(err)
	origin, _ := url.Parse("https://desk.example")
	publicOrigin, _ := url.Parse("https://public.example")
	config := Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: publicOrigin, Search: search}
	api, err := New(config)
	must(err)
	request := editorialAIRequest(t, &api, origin)
	const path = "/api/v1/site/search"
	read := func() semantic.SettingsStatus {
		t.Helper()
		response := request("GET", path, operator, "", nil, 200)
		var status semantic.SettingsStatus
		must(json.Unmarshal(response.Body.Bytes(), &status))
		if response.Header().Get("ETag") != versionTag(status.Version) {
			t.Fatal("missing settings version")
		}
		return status
	}
	status := read()
	if status.Mode != "runtime" || status.Version != 0 || status.EffectiveMode != "hybrid" || status.RuntimeProfile == nil || status.Reason != "index_ready" || inference.Load() != 0 {
		t.Fatalf("default status must inspect the index without inference: %+v", status)
	}
	request("GET", path, "", "", nil, 401)
	request("GET", path, editor, "", nil, 403)
	request("PUT", path, editor, versionTag(0), map[string]string{"mode": "keyword"}, 403)
	request("PUT", path, operator, "", map[string]string{"mode": "keyword"}, 428)
	request("PUT", path, operator, versionTag(0), map[string]string{"mode": "hybrid", "profile_id": strings.Repeat("b", 64)}, 422)
	request("PUT", path, operator, versionTag(0), map[string]string{"mode": "keyword", "origin": "http://arbitrary"}, 400)
	theme, err := rendering.Load("")
	must(err)
	public, err := httpserver.NewPublicWithThemes(site, host, publicOrigin.String(), store, func(context.Context) (*rendering.Renderer, error) { return theme, nil }, httpserver.PublicPageOptions{HybridSearch: search})
	must(err)
	publicQuery := func(wantRanked bool) {
		t.Helper()
		response := httptest.NewRecorder()
		public.ServeHTTP(response, httptest.NewRequest("GET", publicOrigin.String()+"/_pressprout/en/search?q=shade&mode=hybrid", nil))
		if response.Code != 200 || !strings.Contains(response.Body.String(), "Garden shade") || strings.Contains(response.Body.String(), `name="mode" value="hybrid"`) != wantRanked {
			t.Fatalf("public search mode=%v returned %d: %s", wantRanked, response.Code, response.Body)
		}
	}
	publicQuery(true)
	if inference.Load() != 1 || index.queries != 1 {
		t.Fatal("runtime mode did not rank")
	}
	request("PUT", path, operator, versionTag(0), map[string]string{"mode": "keyword"}, 200)
	publicQuery(false)
	if inference.Load() != 1 || index.queries != 1 {
		t.Fatal("keyword mode performed vector work")
	}
	request("PUT", path, operator, versionTag(0), map[string]string{"mode": "runtime"}, 412)
	status = read()
	if status.EffectiveMode != "keyword" || status.Reason != "keyword_only" {
		t.Fatal("saved keyword state not reported")
	}
	request("PUT", path, operator, versionTag(1), map[string]string{"mode": "hybrid", "profile_id": search.ProfileInfo().ID}, 200)
	api, err = New(config)
	must(err)
	publicQuery(true)
	if read().Version != 2 {
		t.Fatal("restarted API lost desired profile")
	}
	index.ready = false
	if status = read(); status.Reason != "index_unready" || status.EffectiveMode != "keyword" {
		t.Fatalf("unready index claimed readiness: %+v", status)
	}
	before := inference.Load()
	publicQuery(true)
	if inference.Load() != before {
		t.Fatal("unready index called model")
	}
	index.ready = true
	// A policy change made while inference runs must discard the ranked outcome.
	disableDuringInference.Store(true)
	_, ranked, err := search.SearchHybrid(ctx, storage.ArchiveQuery{SiteID: site, HostID: host, Locale: "en", Limit: 5}, "shade")
	must(err)
	if ranked {
		t.Fatal("returned ranked result after concurrent disable")
	}
	disableDuringInference.Store(false)
	// Changing the provisioned model keeps the saved approval, but cannot reuse it.
	_, err = store.SaveSearchSettings(ctx, site, host, 3, storage.SearchSettings{Mode: "hybrid", ProfileID: search.ProfileInfo().ID})
	must(err)
	changedEncoder, err := semantic.NewEncoder(provider.URL, "embeddinggemma:300m", digest, 768)
	must(err)
	changedSearch, err := semantic.NewSearch(store, index, changedEncoder, uuid.Nil, time.Second, .64)
	must(err)
	config.Search = changedSearch
	api, err = New(config)
	must(err)
	if status = read(); status.Mode != "hybrid" || status.EffectiveMode != "keyword" || status.Reason != "profile_unavailable" {
		t.Fatalf("changed profile was implicitly approved: %+v", status)
	}
	before = inference.Load()
	_, ranked, err = changedSearch.SearchHybrid(ctx, storage.ArchiveQuery{SiteID: site, HostID: host, Locale: "en", Limit: 5}, "shade")
	must(err)
	if ranked || inference.Load() != before {
		t.Fatal("unapproved profile performed inference")
	}
	config.Search = nil
	api, err = New(config)
	must(err)
	if status = read(); status.EffectiveMode != "keyword" || status.Reason != "runtime_unavailable" {
		t.Fatal("missing optional runtime not reported")
	}
}
