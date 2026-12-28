package app

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Exercise generated news XML and the operator report against the same
// published Post. A second store simulates a serving process independent of
// the editor. Only the external analytics response is replaced.
func TestNewsPublishingSEOContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || engine == "" || dsn == "" {
		t.Skip("requires a disposable publication database")
	}
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(storage.Migrate(ctx, engine, dsn))
	writer, err := storage.Open(ctx, engine, dsn)
	check(err)
	defer writer.Close()
	reader, err := storage.Open(ctx, engine, dsn)
	check(err)
	defer reader.Close()
	site, host, kind, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	withoutClosingSlash(t, writer, site)
	check(writer.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "core", Key: "post", Label: "Post"}))
	const public = "https://news.example"
	handler, err := siteHandler(ctx, site, host, reader, siteConfig{public: public, themesDir: t.TempDir(), newsPublicationName: "Газета & News"})
	check(err)
	get := func(path string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, public+path, nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s returned %d: %s", path, w.Code, w.Body)
		}
		return w.Body.String()
	}
	const index = "/sitemap-news.xml"
	if !strings.Contains(get("/robots.txt"), public+index) || !strings.Contains(get(index), "<urlset") {
		t.Fatal("empty news sitemap missing from robots")
	}
	const title = "Огляд & факти"
	draft, err := writer.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
		Locale: "uk", Title: title, Slug: "issue", Body: []byte(`{"format":"pressprout.blocks","version":1,"blocks":[]}`)})
	check(err)
	change := func() storage.PublicationChange {
		status, err := writer.ContentStatus(ctx, site, draft.ContentID)
		check(err)
		return storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: status.Version}
	}
	publish := func(path string) storage.PublishedItem {
		row, err := writer.Publish(ctx, storage.PublishInput{PublicationChange: change(), HostID: host, Revision: draft.Revision, Path: path, Visibility: "public"})
		check(err)
		return row
	}
	const former = "/uk/issue"
	const current = "/uk/new-issue"
	first := publish(former)
	publish(current)
	var sitemap struct {
		Shards []struct {
			Location string `xml:"loc"`
		} `xml:"sitemap"`
	}
	check(xml.Unmarshal([]byte(get(index)), &sitemap))
	if len(sitemap.Shards) != 1 || !strings.HasPrefix(sitemap.Shards[0].Location, public+"/sitemap-news-") {
		t.Fatalf("unexpected shard index: %+v", sitemap)
	}
	shard := strings.TrimPrefix(sitemap.Shards[0].Location, public)
	body := get(shard)
	for _, part := range []string{"<loc>" + public + current + "</loc>", "<news:title>Огляд &amp; факти</news:title>", "<news:language>uk</news:language>",
		"<news:publication_date>" + first.PublishedAt.UTC().Format(time.RFC3339) + "</news:publication_date>"} {
		if !strings.Contains(body, part) {
			t.Fatalf("missing %q in shard %s", part, body)
		}
	}
	temp := t.TempDir()
	dsnFile, tokenFile := filepath.Join(temp, "dsn"), filepath.Join(temp, "token")
	check(os.WriteFile(dsnFile, []byte(dsn), 0600))
	check(os.WriteFile(tokenFile, []byte("fixture\n"), 0600))
	registry, err := modules.Compile()
	check(err)
	var out bytes.Buffer
	calls := 0
	provider := searchConsoleFixture(t, public+current, 200, `{"responseAggregationType":"byPage","rows":[{"keys":["огляд"],"clicks":2,"impressions":8,"position":3.5,"ctr":0.25}]}`)
	run := func(selectedHost uuid.UUID, path string) error {
		out.Reset()
		query := searchConsoleCommand(&out, googleQueryTransport(func(req *http.Request) (*http.Response, error) { calls++; return provider.RoundTrip(req) }))
		root := &cli.Command{Name: "pressprout", Writer: io.Discard, Metadata: map[string]any{registryKey: registry},
			Flags:    []cli.Flag{&cli.StringFlag{Name: "engine", Value: string(engine)}, &cli.StringFlag{Name: "dsn-file", Value: dsnFile}},
			Commands: []*cli.Command{query}}
		return root.Run(ctx, []string{"pressprout", "search-console", "--site-id", site.String(), "--host-id", selectedHost.String(), "--public-origin", public,
			"--path", path, "--start-date", "2026-03-01", "--end-date", "2026-03-31", "--limit", "5", "--token-file", tokenFile})
	}
	check(run(host, former))
	var report searchConsoleReport
	check(json.Unmarshal(out.Bytes(), &report))
	if report.ContentID != draft.ContentID || report.Page != public+current || len(report.Queries) != 1 || report.Queries[0].Query != "огляд" || calls != 1 {
		t.Fatalf("unexpected Google report for moved article: %+v", report)
	}
	if err = run(uuid.New(), current); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("wrong host resolved article: %v", err)
	}
	check(writer.Unpublish(ctx, change()))
	if strings.Contains(get(shard), "<news:news>") || !strings.Contains(get(index), "<urlset") {
		t.Fatal("withdrawn article remained in the news sitemap")
	}
	if err = run(host, current); !errors.Is(err, storage.ErrNotFound) || calls != 1 {
		t.Fatalf("withdrawn article contacted analytics: %v, calls %d", err, calls)
	}
}
