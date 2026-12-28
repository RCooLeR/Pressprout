package app

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/modules/resourcetools"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func TestPublicAggregateViewsHTTPContract(t *testing.T) {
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
	control := &aggregateFixtureControl{}
	registry := aggregateFixtureRegistry(t, control)
	must(store.UseModuleRegistry(registry))
	site, host, record := aggregateFixtureSite, aggregateFixtureHost, aggregateFixtureProduct
	withoutClosingSlash(t, store, site)
	kind, resourceType, photos := uuid.New(), uuid.New(), uuid.New()
	actor, err := store.CreateSiteUser(ctx, site, "public-view-operator", "fixture-verifier", storage.UserGrant{Role: "admin"}, true)
	must(err)
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "test", Key: "product", Label: "Product", Fields: []storage.FieldDefinition{{ID: photos, Key: "photos", Kind: "reference", ReferenceEditor: "image", ReferenceList: true, Public: true}}}))
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: resourceType, Namespace: "library", Key: "resource", Label: "Resource"}))
	settings, err := store.ReadingSettings(ctx, site, host)
	must(err)
	settings.Locales = []storage.HomepageLocale{{Locale: "en"}, {Locale: "uk"}, {Locale: "ar"}}
	_, err = store.SetReadingSettings(ctx, site, host, 0, settings)
	must(err)
	publish := func(snapshot storage.Snapshot, path string) {
		t.Helper()
		_, err := store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: snapshot.ContentID, ActorID: actor, ExpectedVersion: snapshot.Version}, Revision: snapshot.Revision, HostID: host, Path: path, Visibility: "public"})
		must(err)
	}
	legacy, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: resourceType, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Legacy target", Slug: "legacy", Body: []byte("[]")})
	must(err)
	publish(legacy, "/en/legacy")
	dir := t.TempDir()
	image := importTestCover(t, ctx, store, dir, site, uuid.Nil, 120, 60)
	must(downloads.PrepareInlineImage(ctx, dir, store, site, image.ID))
	blockID := uuid.New()
	document := func(count int) json.RawMessage {
		blocks := []any{map[string]any{"id": uuid.New(), "type": "core.paragraph", "version": 1, "attrs": map[string]any{"text": "Native description"}}}
		for index := 0; index < count; index++ {
			id := uuid.New()
			if index == 0 {
				id = blockID
			}
			blocks = append(blocks, map[string]any{"id": id, "type": aggregateFixtureBlock, "version": 1, "attrs": map[string]any{"product_id": record}})
		}
		blocks = append(blocks, map[string]any{"id": uuid.New(), "type": resourcetools.Summary, "version": 1, "attrs": map[string]any{"content_id": legacy.ContentID}}, map[string]any{"id": uuid.New(), "type": "core.image", "version": 1, "attrs": map[string]any{"version_id": image.ID, "alt": "Diagram", "caption": ""}})
		raw, _ := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": blocks})
		return raw
	}
	group := uuid.Nil
	articles := map[string]storage.Snapshot{}
	for _, locale := range []string{"en", "uk", "ar"} {
		snapshot, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, TranslationGroupID: group, OwnerID: actor, EditorID: actor, Locale: locale, Title: "Native " + locale, Slug: "offer", Body: document(2), Values: []storage.FieldValue{{ID: uuid.New(), FieldID: photos, Kind: "reference", State: "scalar", Reference: &image.ID}}, CanSelectPrivateMedia: true})
		must(err)
		if group == uuid.Nil {
			group = snapshot.TranslationGroupID
		}
		publish(snapshot, "/"+locale+"/offer")
		articles[locale] = snapshot
	}
	turnOnModules(t, store, builtinmodules.HeadlessAPI)
	handler, err := newSiteHandler(ctx, site, host, store, registry, siteConfig{public: "https://offer.example", themesDir: t.TempDir(), privateFiles: dir, cacheEpoch: "aggregate-test"})
	must(err)
	request := func(method, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://offer.example"+path, nil)
		r.Header.Set("If-None-Match", "*")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	expect := func(method, path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := request(method, path)
		if w.Code != want {
			t.Fatalf("%s %s = %d, want %d", method, path, w.Code, want)
		}
		if w.Header().Get("ETag") != "" || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatal("dynamic response retained validators")
		}
		return w
	}
	apiPath := func(locale string) string {
		return httpserver.ContentAPIPath + "/content/resolve?path=" + url.QueryEscape("/"+locale+"/offer")
	}
	// Optional registered-but-never-installed owner must not query absent tables.
	before := expect("GET", apiPath("en"), 200)
	if !strings.Contains(before.Body.String(), `"status":"unavailable"`) {
		t.Fatal("missing optional owner did not fall back")
	}
	must(store.MigrateModuleRegistry(ctx, registry))
	for _, pkg := range registry.Packages() {
		if pkg.ID == aggregateFixtureOwner || pkg.ID == "library.resource-tools" {
			must(store.SetModulePackageEnabled(ctx, pkg, true, []string{"core.content"}, nil))
		}
	}
	authority := storage.ModuleManagementAuthority{SiteID: site, ActorID: actor}
	version := applyAggregateFixture(t, ctx, store, registry, authority, record, 0, aggregateFixturePayload{Marker: "first private"}, false)
	version = applyAggregateFixture(t, ctx, store, registry, authority, record, version, aggregateFixturePayload{Public: aggregateFixtureView("APPROVED", "1")}, false)
	var pkg extension.ModulePackage
	for _, candidate := range registry.Packages() {
		if candidate.ID == aggregateFixtureOwner {
			pkg = candidate
		}
	}
	// All public reads dedupe exact sources into one owned-table batch.
	traces := diagnostics.NewStore(2, time.Minute)
	traceCtx, capture := traces.Begin(ctx, site, "GET", "/en/offer")
	_, page, err := store.ReadPublicRender(traceCtx, site, host, "/en/offer")
	must(err)
	traces.Finish(capture)
	sourceBatches := 0
	for _, op := range traces.Latest(site, 1)[0].Operations {
		if op.Name == "public_aggregate_sources" {
			sourceBatches++
		}
	}
	traceCtx, capture = traces.Begin(ctx, site, "GET", "/en/legacy")
	_, _, err = store.ReadPublicRender(traceCtx, site, host, "/en/legacy")
	must(err)
	traces.Finish(capture)
	for _, op := range traces.Latest(site, 1)[0].Operations {
		if strings.HasPrefix(op.Name, "public_aggregate_") {
			t.Fatal("normal page issued an aggregate query")
		}
	}
	if sourceBatches != 1 {
		t.Fatal("same-table references were not batched")
	}
	if page.PublicAggregates == nil {
		t.Fatal("missing prepared native snapshot")
	}
	_, input, ok := page.PublicAggregates.Input(blockID)
	if !ok || bytes.Contains(input.PublicData, []byte("991337")) {
		t.Fatal("public preparation selected private data")
	}
	for _, locale := range []string{"en", "uk", "ar"} {
		start := control.calls.Load()
		jsonResponse := expect("GET", apiPath(locale), 200)
		if control.calls.Load() != start+1 {
			t.Fatal("duplicate block occurrences invoked presenter twice")
		}
		if !strings.Contains(jsonResponse.Body.String(), `"amount_minor":"9007199254740993"`) || !strings.Contains(jsonResponse.Body.String(), `"approved_revision":"1"`) || !strings.Contains(jsonResponse.Body.String(), record.String()) || strings.Contains(jsonResponse.Body.String(), "991337") {
			t.Fatal("public DTO lost exact approved values or identity")
		}
		html := expect("GET", "/"+locale+"/offer", 200).Body.String()
		if !strings.Contains(html, "90071992547409.93 UAH") || !strings.Contains(html, "Native description") || !strings.Contains(html, content.InlineImagePath(articles[locale].ContentID, image.ID, content.JPEGRendition)) {
			t.Fatal("aggregate rebuilding lost money or native inline content")
		}
		if locale == "en" && (!strings.Contains(html, "Legacy target") || !strings.Contains(html, "/en/legacy")) {
			t.Fatal("legacy module block was lost")
		}
		expect("HEAD", apiPath(locale), 200)
	}
	// Whole-page bounds suppress all aggregate presentation rather than
	// partially exposing a truncated selection.
	for _, mode := range []string{"instances", "references"} {
		raw := document(33)
		want := 33
		if mode == "references" {
			raw = document(17)
			want = 17
			var wire struct {
				Format  string           `json:"format"`
				Version int              `json:"version"`
				Blocks  []map[string]any `json:"blocks"`
			}
			must(json.Unmarshal(raw, &wire))
			for index := 2; index <= 17; index++ {
				wire.Blocks[index]["attrs"] = map[string]any{"product_id": uuid.New()}
			}
			raw, err = json.Marshal(wire)
			must(err)
		}
		bounded, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Bounded " + mode, Slug: "bounded-" + mode, Body: raw, CanSelectPrivateMedia: true})
		must(err)
		path := "/en/bounded-" + mode
		publish(bounded, path)
		start := control.calls.Load()
		response := expect("GET", httpserver.ContentAPIPath+"/content/resolve?path="+url.QueryEscape(path), 200)
		if control.calls.Load() != start || strings.Count(response.Body.String(), `"status":"unavailable"`) != want || strings.Contains(response.Body.String(), "APPROVED") {
			t.Fatal("page aggregate bounds allowed partial/unbounded presentation")
		}
	}

	stable := expect("GET", apiPath("en"), 200).Body.Bytes()
	version = applyAggregateFixture(t, ctx, store, registry, authority, record, version, aggregateFixturePayload{Marker: "PRIVATE-CHANGED"}, false)
	if current := expect("GET", apiPath("en"), 200).Body.Bytes(); !bytes.Equal(stable, current) {
		t.Fatal("stable private draft save changed public identity")
	}
	beforeCallbacks := control.calls.Load()
	markdown := expect("GET", apiPath("en")+"&format=markdown", 200)
	if control.calls.Load() != beforeCallbacks || markdown.Header().Get("X-Pressprout-Markdown-Incomplete") != "true" || strings.Contains(markdown.Body.String(), "APPROVED") {
		t.Fatal("Markdown invoked or silently included a dynamic view")
	}
	// Malformed/oversized/null persisted projections must match the same unavailable shape.
	driver := "mysql"
	if engine == storage.PostgreSQL {
		driver = "pgx"
	}
	database, err := sql.Open(driver, dsn)
	must(err)
	defer database.Close()
	table := extension.ModuleStoragePrefix(aggregateFixtureOwner) + "records"
	update := "UPDATE " + table + " SET public_data=? WHERE site_id=? AND record_id=?"
	var siteArg, recordArg any = site[:], record[:]
	if engine == storage.PostgreSQL {
		update = "UPDATE " + table + " SET public_data=$1 WHERE site_id=$2 AND record_id=$3"
		siteArg, recordArg = site.String(), record.String()
	}
	validRaw, err := store.ReadOwnedAggregate(ctx, authority, aggregateFixtureRecords, record, pkg)
	must(err)
	unavailable := ""
	for _, raw := range []any{[]byte("{"), nil, []byte("{" + strings.Repeat(" ", extension.MaxAggregatePublicBytes) + "}"), []byte("{}"), []byte(`{"published":false,"view":{}}`)} {
		_, err = database.ExecContext(ctx, update, raw, siteArg, recordArg)
		must(err)
		response := expect("GET", apiPath("en"), 200).Body.String()
		if unavailable == "" {
			unavailable = response
		} else if response != unavailable {
			t.Fatal("unavailable states exposed different public data")
		}
		_, err = database.ExecContext(ctx, update, []byte(validRaw.PublicData), siteArg, recordArg)
		must(err)
	}
	if unavailable != before.Body.String() {
		t.Fatal("uninstalled and malformed sources exposed different unavailable shapes")
	}
	// A presenter blocks after its input snapshot; withdrawals and activation ABA
	// must be visible at the final response fence, before any offered price bytes.
	for _, transition := range []string{"withdraw", "activation", "public-bytes"} {
		pause := &aggregateFixturePause{entered: make(chan struct{}), release: make(chan struct{})}
		control.pause.Store(pause)
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- request("GET", "/en/offer") }()
		select {
		case <-pause.entered:
		case <-time.After(3 * time.Second):
			t.Fatal("presenter did not start")
		}
		if transition == "withdraw" {
			version = applyAggregateFixture(t, ctx, store, registry, authority, record, version, aggregateFixturePayload{Public: json.RawMessage(`{"published":false,"view":{}}`)}, false)
		} else if transition == "public-bytes" {
			_, err = database.ExecContext(ctx, update, []byte("{}"), siteArg, recordArg)
			must(err)
		} else {
			must(store.SetModulePackageEnabled(ctx, pkg, false, nil, nil))
			must(store.SetModulePackageEnabled(ctx, pkg, true, []string{"core.content"}, nil))
		}
		control.pause.Store(nil)
		close(pause.release)
		response := <-done
		if response.Code != 503 || strings.Contains(response.Body.String(), "APPROVED") || response.Header().Get("ETag") != "" {
			t.Fatal("late response escaped a changed authority fence")
		}
		if transition == "public-bytes" {
			_, err = database.ExecContext(ctx, update, []byte(validRaw.PublicData), siteArg, recordArg)
			must(err)
		}
		version = applyAggregateFixture(t, ctx, store, registry, authority, record, version, aggregateFixturePayload{Public: aggregateFixtureView("APPROVED", "2")}, false)
	}
	// Current private version is a fence only; it never appears in the closed DTO.
	if body := expect("GET", apiPath("en"), 200).Body.String(); strings.Contains(body, "private_data") || strings.Contains(body, "private_version") || strings.Contains(body, "991337") {
		t.Fatal("private fields reached the reader")
	}
	version = applyAggregateFixture(t, ctx, store, registry, authority, record, version, aggregateFixturePayload{}, true)
	if body := expect("GET", apiPath("en"), 200).Body.String(); body != unavailable {
		t.Fatal("purge did not share the generic unavailable result")
	}
	// Leave a separate live identity for the native dump/restore contract.
	restored := uuid.MustParse("019ab080-cccc-7000-8000-000000000104")
	restoredVersion := applyAggregateFixture(t, ctx, store, registry, authority, restored, 0, aggregateFixturePayload{}, false)
	applyAggregateFixture(t, ctx, store, registry, authority, restored, restoredVersion, aggregateFixturePayload{Public: aggregateFixtureView("RESTORED-OFFER", "1")}, false)
	restoredBody := fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[{"id":"%s","type":"example.offer","version":1,"attrs":{"product_id":"%s"}}]}`, uuid.New(), restored)
	restoredArticle, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Restored native offer", Slug: "restored-offer", Body: restoredBody})
	must(err)
	publish(restoredArticle, "/en/restored-offer")
}
func TestPublicAggregateViewsRestored(t *testing.T) {
	if os.Getenv("PRESSPROUT_TEST_RESTORED") != "1" {
		t.Skip("requires native restored fixture")
	}
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	store, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	registry := aggregateFixtureRegistry(t, &aggregateFixtureControl{})
	turnOnModules(t, store, builtinmodules.HeadlessAPI)
	handler, err := newSiteHandler(ctx, aggregateFixtureSite, aggregateFixtureHost, store, registry, siteConfig{public: "https://offer.example", themesDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	path := httpserver.ContentAPIPath + "/content/resolve?path=" + url.QueryEscape("/en/restored-offer")
	request := httptest.NewRequest("GET", "https://offer.example"+path, nil)
	request.Header.Set("If-None-Match", "*")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != 200 || !strings.Contains(response.Body.String(), "RESTORED-OFFER") || strings.Contains(response.Body.String(), "991337") || response.Header().Get("ETag") != "" {
		t.Fatal("restored approved view did not revalidate from native state")
	}
	if err := store.VerifyModuleAggregates(ctx, registry); err != nil {
		t.Fatal(err)
	}
}
