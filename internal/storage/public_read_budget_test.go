package storage_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPublicReadQueryBudget(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || engine == "" || dsn == "" {
		t.Skip("public read budget requires a disposable SQL database")
	}
	ctx := t.Context()
	if err := storage.Migrate(ctx, engine, dsn); err != nil {
		t.Fatal(err)
	}
	store, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	site, host, foreignHost, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if _, err := store.SavePermalinkBases(ctx, site, 0, storage.PermalinkBases{TrailingSlash: new(false)}); err != nil {
		t.Fatal(err)
	}
	firstType, secondType := uuid.New(), uuid.New()
	repeater, integer, filter := uuid.New(), uuid.New(), uuid.New()
	for _, definition := range []storage.TypeDefinition{
		{SiteID: site, TypeID: firstType, Namespace: "budget", Key: "guide", Label: "Guide", Fields: []storage.FieldDefinition{
			{ID: repeater, Key: "rows", Kind: "container", Layout: "repeater", Public: true},
			{ID: integer, ParentID: repeater, Key: "reading", Kind: "integer", Public: true},
			{ID: filter, Key: "topic", Kind: "integer", Filterable: true},
		}},
		{SiteID: site, TypeID: secondType, Namespace: "budget", Key: "article", Label: "Article"},
	} {
		if err := store.ProvisionType(ctx, definition); err != nil {
			t.Fatal(err)
		}
	}
	publish := func(typeID, hostID uuid.UUID, slug string, visibility string, values []storage.FieldValue) {
		t.Helper()
		body := fmt.Appendf(nil, `[{"type":"paragraph","text":%q}]`, "Revision body of "+slug)
		draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typeID, OwnerID: actor,
			EditorID: actor, Locale: "en", Title: slug, Body: body, Values: values})
		if err != nil {
			t.Fatal(err)
		}
		_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{
			SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version},
			HostID: hostID, Revision: draft.Revision, Path: "/en/" + slug, Visibility: visibility})
		if err != nil {
			t.Fatal(err)
		}
	}
	topic := int64(21)
	filterValue := func(value int64) storage.FieldValue {
		return storage.FieldValue{ID: uuid.New(), FieldID: filter, State: "scalar", Kind: "integer", Integer: &value}
	}
	publish(firstType, host, "guide-zero", "public", []storage.FieldValue{filterValue(topic)})
	values := []storage.FieldValue{filterValue(topic)}
	layout := "repeater"
	for row := range 500 {
		parent, rowID := uuid.New(), uuid.New()
		reading := int64(row)
		values = append(values,
			storage.FieldValue{ID: parent, RowID: &rowID, FieldID: repeater, State: "container", Kind: "container", Layout: &layout, Ordinal: int64(row + 1)},
			storage.FieldValue{ID: uuid.New(), ParentID: &parent, FieldID: integer, State: "scalar", Kind: "integer", Integer: &reading})
	}
	publish(firstType, host, "guide-large", "public", values)
	publish(firstType, host, "guide-other-topic", "public", []storage.FieldValue{filterValue(topic - 1)})
	for i := range 8 {
		publish(firstType, host, fmt.Sprintf("guide-%02d", i), "public", []storage.FieldValue{filterValue(topic)})
	}
	for i := range 9 {
		publish(secondType, host, fmt.Sprintf("article-%02d", i), "public", nil)
	}
	publish(firstType, foreignHost, "wrong-host", "public", []storage.FieldValue{filterValue(topic)})
	publish(firstType, host, "private-item", "private", []storage.FieldValue{filterValue(topic)})

	theme, err := rendering.LoadEntries(map[string]string{
		"single.html":  `<h1>{{.Content.Title}}</h1>{{renderBlocks .Content.Blocks}}{{with index .Content.Fields "rows"}}{{range .Value}}<b>{{(index .Fields "reading").Value}}</b>{{end}}{{end}}`,
		"archive.html": `{{range .Archive.Items}}<a href="{{.URL}}">{{.Title}}</a>{{end}}`,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	const origin = "https://public.example"
	traces := diagnostics.NewStore(16, 0)
	handler, err := httpserver.NewCachedPublic(site, host, origin, store, func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) {
		return theme, nil
	}, httpserver.PublicCacheOptions{PublicPageOptions: httpserver.PublicPageOptions{TraceStore: traces, TraceEvery: 1}})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(httpserver.TraceArchives(site, traces, 1, handler))
	defer server.Close()
	call := func(path, etag string, want int) (http.Header, string, diagnostics.Trace) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "public.example"
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != want {
			t.Fatalf("%s returned HTTP %d, want %d: %v", path, resp.StatusCode, want, err)
		}
		latest := traces.Latest(site, 1)
		if len(latest) != 1 {
			t.Fatalf("%s has no captured trace", path)
		}
		return resp.Header, string(body), latest[0]
	}
	checkTrace := func(name string, trace diagnostics.Trace, cache string, want map[string]int) {
		t.Helper()
		got := make(map[string]int)
		for _, operation := range trace.Operations {
			got[operation.Name]++
		}
		calls := 0
		for _, count := range want {
			calls += count
		}
		t.Logf("%s cache=%s SQL=%d operations=%v", name, trace.Cache, trace.SQLCalls, got)
		if trace.Cache != cache || trace.SQLCalls != calls || !maps.Equal(got, want) {
			t.Fatalf("%s want cache=%q SQL=%d operations=%v", name, cache, calls, want)
		}
	}
	coldQueries := map[string]int{"public_route_gate": 2, "public_render_dependencies": 2, "public_revision_body": 1,
		"retained_schema": 1, "public_revision_fields": 1, "public_language_alternates": 1}
	warmQueries := map[string]int{"public_route_gate": 1, "public_render_dependencies": 1}
	for _, detail := range []struct {
		path string
		rows int
	}{{"/en/guide-zero", 0}, {"/en/guide-large", 500}} {
		headers, body, cold := call(detail.path, "", http.StatusOK)
		if !strings.Contains(body, "Revision body") || strings.Count(body, "<b>") != detail.rows {
			t.Fatalf("%s failed to render its revision and %d repeater rows", detail.path, detail.rows)
		}
		checkTrace(fmt.Sprintf("detail cold rows=%d", detail.rows), cold, "miss", coldQueries)
		tag := headers.Get("ETag")
		warmHeader, warmBody, warm := call(detail.path, "", http.StatusOK)
		_, conditionalBody, conditional := call(detail.path, tag, http.StatusNotModified)
		if tag == "" || warmHeader.Get("Cache-Status") != "Pressprout; hit" || warmBody != body ||
			conditionalBody != "" || warm.RenderUS != 0 || conditional.RenderUS != 0 {
			t.Fatalf("%s warm request did not use the cached representation", detail.path)
		}
		checkTrace(fmt.Sprintf("detail warm rows=%d", detail.rows), warm, "hit", warmQueries)
		checkTrace(fmt.Sprintf("detail conditional rows=%d", detail.rows), conditional, "hit", warmQueries)
	}

	_, archive, summary := call("/_pressprout/en/archive", "", http.StatusOK)
	if strings.Count(archive, "<a ") != 20 || !strings.Contains(archive, "guide-large") || !strings.Contains(archive, "article-08") ||
		strings.Contains(archive, "wrong-host") || strings.Contains(archive, "private-item") || strings.Contains(archive, "Revision body") {
		t.Fatal("archive did not contain exactly the 20 host-scoped public listings across both types")
	}
	checkTrace("host archive rows=20 types=2", summary, "live_archive", map[string]int{"public_archive_page_size": 1, "public_archive_listing": 1, "active_theme": 1, "language_layout": 1})
	_, typed, typedTrace := call("/_pressprout/en/archive/budget/guide", "", http.StatusOK)
	if strings.Count(typed, "<a ") != 11 || strings.Contains(typed, "article-08") || strings.Contains(typed, "wrong-host") {
		t.Fatal("typed archive did not contain exactly the 11 public guides")
	}
	// Type archive pages also load card fields, in batches of eight revisions
	// (two for eleven guides), and the schema those revisions were saved with.
	checkTrace("host typed archive rows=11", typedTrace, "live_archive",
		map[string]int{"public_archive_page_size": 1, "public_archive_type": 1, "public_archive_listing": 1, "active_theme": 1,
			"public_archive_cards": 2, "retained_schema": 1, "language_layout": 1})

	archiveQuery := storage.ArchiveQuery{SiteID: site, HostID: host, Locale: "en", Limit: 20}
	batchCtx, batchCapture := traces.Begin(ctx, site, http.MethodGet, "/archive/batch")
	selection, err := store.ListPublished(batchCtx, archiveQuery)
	if err != nil || len(selection) != 20 {
		t.Fatalf("mixed host listing retrieved %d items, want 20: %v", len(selection), err)
	}
	hydrated, err := store.LoadPublishedArticles(batchCtx, site, selection)
	traces.Finish(batchCapture)
	if err != nil || len(hydrated) != len(selection) {
		t.Fatalf("mixed host batch hydrated %d of %d selected items: %v", len(hydrated), len(selection), err)
	}
	for i, item := range hydrated {
		var blocks []content.Block
		err := json.Unmarshal(item.Body, &blocks)
		if item.PublishedItem != selection[i] || len(blocks) != 1 || blocks[0].Text != "Revision body of "+selection[i].Title || err != nil {
			t.Fatalf("hydrated body did not match the selected publication at position %d: %v", i, err)
		}
	}
	checkTrace("storage mixed archive and bodies rows=20 types=2", traces.Latest(site, 1)[0], "",
		map[string]int{"public_archive_listing": 1, "public_archive_bodies": 1})

	filterCtx, capture := traces.Begin(ctx, site, http.MethodGet, "/filter")
	filtered, err := store.ListPublished(filterCtx, storage.ArchiveQuery{SiteID: site, HostID: host, Locale: "en", TypeID: firstType,
		Filter: &storage.FilterExpr{Op: "eq", FieldID: filter, Value: topic}})
	traces.Finish(capture)
	if err != nil || len(filtered) != 10 {
		t.Fatalf("typed host filter retrieved %d items, want 10: %v", len(filtered), err)
	}
	for _, item := range filtered {
		if item.TypeID != firstType || item.HostID != host || item.Path == "/en/private-item" || item.Path == "/en/guide-other-topic" {
			t.Fatalf("typed filter escaped scope: %+v", item)
		}
	}
	checkTrace("storage typed filter rows=10", traces.Latest(site, 1)[0], "",
		map[string]int{"public_archive_filter_schema": 1, "public_archive_listing": 1})
}
