package app

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestWordPressAttributionCLIContract(t *testing.T) {
	ctx, store, _ := restoreDB(t, true)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, foreignSite, host, kind := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	host = plainSite(t, store, site)
	account := func(siteID uuid.UUID, name, role string, bootstrap bool) uuid.UUID {
		t.Helper()
		id, err := store.CreateSiteUser(ctx, siteID, name, "test-verifier", storage.UserGrant{Role: role}, bootstrap)
		must(err)
		return id
	}
	actor := account(site, "import-operator", "admin", true)
	ella := account(site, "ella-destination", "editor", false)
	oleksii := account(site, "oleksii-destination", "editor", false)
	foreign := account(foreignSite, "foreign-destination", "admin", true)
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "attribution", Key: "trail", Label: "Trail"}))

	dir := t.TempDir()
	write := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		must(os.WriteFile(path, data, 0600))
		return path
	}
	dsn, engine := os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_ENGINE")
	cli := []string{"pressprout", "--engine", engine, "--dsn-file", write("dsn", []byte(dsn))}
	driver := "mysql"
	bind := func(query string) string { return query }
	idArg := func(id uuid.UUID) any { return id[:] }
	if storage.Engine(engine) == storage.PostgreSQL {
		driver = "pgx"
		bind = func(query string) string {
			n := 0
			parts := strings.Split(query, "?")
			for i := 1; i < len(parts); i++ {
				n++
				parts[i] = fmt.Sprintf("$%d%s", n, parts[i])
			}
			return strings.Join(parts, "")
		}
		idArg = func(id uuid.UUID) any { return id.String() }
	}
	database, err := sql.Open(driver, dsn)
	must(err)
	t.Cleanup(func() { _ = database.Close() })

	const source, origin = "wordpress-attribution", "https://historic.example.test"
	const newerPath, olderPath = "/en/newer-trail", "/en/older-trail"
	const newerGMT, olderGMT, correctedGMT = "2020-06-03 15:45:00", "2014-02-10 09:25:00", "2022-11-05 21:30:00"
	parseDate := func(value string) time.Time {
		t.Helper()
		date, err := time.Parse("2006-01-02 15:04:05", value)
		must(err)
		return date
	}
	newerDate, olderDate, correctedDate := parseDate(newerGMT), parseDate(olderGMT), parseDate(correctedGMT)
	export := func(title, creator, date string) []byte {
		return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:wp="http://wordpress.org/export/1.2/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:content="http://purl.org/rss/1.0/modules/content/">
<channel><title>Historic trails</title><wp:wxr_version>1.2</wp:wxr_version>
<item><title>Newer trail</title><dc:creator>ella-press</dc:creator><content:encoded>Newer fixture text</content:encoded><wp:post_id>4</wp:post_id>
<wp:post_type>post</wp:post_type><wp:status>publish</wp:status><wp:post_name>newer-trail</wp:post_name><wp:post_date_gmt>%s</wp:post_date_gmt></item>
<item><title>%s</title><dc:creator>%s</dc:creator><content:encoded>Older fixture text</content:encoded><wp:post_id>5</wp:post_id>
<wp:post_type>post</wp:post_type><wp:status>publish</wp:status><wp:post_name>older-trail</wp:post_name><wp:post_date_gmt>%s</wp:post_date_gmt></item>
</channel></rss>`, newerGMT, title, creator, date))
	}
	original := write("original.xml", export("Older trail", "oleksii-press", olderGMT))
	corrected := write("corrected.xml", export("Older trail corrected", "ella-press", correctedGMT))
	apply := func(sourceKey, wxr string, authors map[string]uuid.UUID, publish bool, wantErr error) importer.Report {
		t.Helper()
		raw, err := json.Marshal(map[string]any{
			"source_key": sourceKey, "authors": authors,
			"types": map[string]importer.TypeMapping{"post": {TypeID: kind, Locale: "en"}},
			"items": map[string]importer.ItemMapping{"4": {PublishPath: newerPath}, "5": {PublishPath: olderPath}},
		})
		must(err)
		args := append(append([]string{}, cli...), "import", "wordpress", "apply", "--wxr", wxr, "--mapping", write("mapping.json", raw),
			"--site-id", site.String(), "--actor-id", actor.String())
		if publish {
			args = append(args, "--publish", "--host-id", host.String())
		}
		var output bytes.Buffer
		if err := Run(ctx, args, &output); !errors.Is(err, wantErr) {
			t.Fatalf("apply returned %v, expected %v", err, wantErr)
		}
		var report importer.Report
		if output.Len() > 0 {
			must(json.Unmarshal(output.Bytes(), &report))
		}
		return report
	}
	authors := map[string]uuid.UUID{"ella-press": ella, "oleksii-press": oleksii}
	newerID, olderID := storage.WordPressContentID(site, source, 4), storage.WordPressContentID(site, source, 5)
	assertDraft := func(id, owner uuid.UUID, date time.Time, title string) storage.ContentStatus {
		t.Helper()
		status, err := store.ContentStatus(ctx, site, id)
		must(err)
		snapshot, err := store.EditorialRevision(ctx, storage.EditorialScope{SiteID: site, Reach: storage.EverythingReach()}, id, status.DraftRevision)
		must(err)
		var storedOwner uuid.UUID
		must(database.QueryRowContext(ctx, bind("SELECT owner_id FROM content_items WHERE content_id=?"), idArg(id)).Scan(&storedOwner))
		if snapshot.Attribution.AuthorID != owner || !snapshot.Attribution.PublishedAt.Equal(date) ||
			snapshot.EditorID != actor || storedOwner != owner || snapshot.Title != title {
			t.Fatalf("attributed draft mismatch: owner=%s editor=%s title=%q attribution=%+v", storedOwner, snapshot.EditorID, snapshot.Title, snapshot.Attribution)
		}
		return status
	}
	handler, err := siteHandler(ctx, site, host, store, siteConfig{public: origin, themesDir: t.TempDir()})
	must(err)
	get := func(path string) string {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, origin+path, nil).WithContext(ctx))
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d", path, w.Code)
		}
		return w.Body.String()
	}
	started := time.Now().UTC().Add(-time.Minute)
	assertPublic := func(firstPath, secondPath string, firstDate, secondDate time.Time) map[string]time.Time {
		t.Helper()
		archive := get("/_pressprout/en/archive")
		firstIndex, secondIndex := strings.Index(archive, origin+firstPath), strings.Index(archive, origin+secondPath)
		if firstIndex < 0 || secondIndex <= firstIndex {
			t.Fatalf("public archive did not order %s before %s", firstPath, secondPath)
		}
		var feed struct {
			Items []struct {
				Link string `xml:"link"`
				Date string `xml:"pubDate"`
			} `xml:"channel>item"`
		}
		must(xml.Unmarshal([]byte(get("/_pressprout/en/feed.rss")), &feed))
		if len(feed.Items) != 2 || feed.Items[0].Link != origin+firstPath || feed.Items[1].Link != origin+secondPath ||
			feed.Items[0].Date != firstDate.Format(time.RFC1123Z) || feed.Items[1].Date != secondDate.Format(time.RFC1123Z) {
			t.Fatalf("RSS chronology mismatch: %+v", feed.Items)
		}
		var atom struct {
			Updated string `xml:"updated"`
			Entries []struct {
				Published string `xml:"published"`
				Updated   string `xml:"updated"`
			} `xml:"entry"`
		}
		must(xml.Unmarshal([]byte(get("/_pressprout/en/feed.atom")), &atom))
		if len(atom.Entries) != 2 || atom.Entries[0].Published != firstDate.Format(time.RFC3339) ||
			atom.Entries[1].Published != secondDate.Format(time.RFC3339) {
			t.Fatalf("Atom publication timestamps mismatch: %+v", atom.Entries)
		}
		for _, updated := range []string{atom.Updated, atom.Entries[0].Updated, atom.Entries[1].Updated} {
			date, err := time.Parse(time.RFC3339, updated)
			if err != nil || date.Before(started) {
				t.Fatalf("Atom update timestamp was backdated: %q", updated)
			}
		}
		var index struct {
			XMLName xml.Name `xml:"sitemapindex"`
			Shards  []string `xml:"sitemap>loc"`
		}
		must(xml.Unmarshal([]byte(get("/sitemap.xml")), &index))
		if len(index.Shards) != 1 {
			t.Fatalf("sitemap index has %d shards, expected 1", len(index.Shards))
		}
		shardPath, ok := strings.CutPrefix(index.Shards[0], origin+"/")
		if !ok {
			t.Fatalf("sitemap shard has the wrong origin: %q", index.Shards[0])
		}
		var shard struct {
			XMLName xml.Name `xml:"urlset"`
			URLs    []struct {
				Location string `xml:"loc"`
				LastMod  string `xml:"lastmod"`
			} `xml:"url"`
		}
		must(xml.Unmarshal([]byte(get("/"+shardPath)), &shard))
		if len(shard.URLs) != 2 {
			t.Fatalf("sitemap shard has %d URLs, expected 2", len(shard.URLs))
		}
		lastMods := make(map[string]time.Time, len(shard.URLs))
		for _, url := range shard.URLs {
			lastMod, err := time.Parse(time.RFC3339, url.LastMod)
			if err != nil || url.LastMod != lastMod.UTC().Format(time.RFC3339) {
				t.Fatalf("sitemap lastmod for %s is not UTC RFC3339: %q", url.Location, url.LastMod)
			}
			lastMods[url.Location] = lastMod
		}
		for i, path := range []string{firstPath, secondPath} {
			if lastMod := lastMods[origin+path]; lastMod.Format(time.RFC3339) != atom.Entries[i].Updated {
				t.Fatalf("sitemap lastmod for %s is %v, expected the public update %s", path, lastMod, atom.Entries[i].Updated)
			}
		}
		for _, item := range []struct {
			path string
			date time.Time
		}{{firstPath, firstDate}, {secondPath, secondDate}} {
			article := get(item.path)
			if !strings.Contains(article, `"datePublished":"`+item.date.Format(time.RFC3339)+`"`) ||
				strings.Contains(article, "ella-press") || strings.Contains(article, "oleksii-press") {
				t.Fatalf("article metadata lost historic chronology or exposed source login: %s", item.path)
			}
		}
		return lastMods
	}

	initial := apply(source, original, authors, true, nil)
	if !initial.Complete || initial.Published != 2 || initial.Outcomes["created"] != 2 {
		t.Fatalf("initial attribution receipt: %+v", initial)
	}
	assertDraft(newerID, ella, newerDate, "Newer trail")
	old := assertDraft(olderID, oleksii, olderDate, "Older trail")
	initialLastMods := assertPublic(newerPath, olderPath, newerDate, olderDate)
	replayed := apply(source, original, authors, true, nil)
	if replayed.Outcomes["unchanged"] != 2 {
		t.Fatalf("identical replay unexpectedly changed the articles: %+v", replayed.Outcomes)
	}

	revision := apply(source, corrected, authors, false, nil)
	if !revision.Complete || revision.Outcomes["updated"] != 1 || revision.Outcomes["unchanged"] != 1 {
		t.Fatalf("corrected attribution receipt: %+v", revision)
	}
	pending := assertDraft(olderID, ella, correctedDate, "Older trail corrected")
	if old.PublishedRevision == nil || pending.PublishedRevision == nil || *pending.PublishedRevision != *old.PublishedRevision ||
		pending.DraftRevision == old.DraftRevision || strings.Contains(get(olderPath), "Older trail corrected") {
		t.Fatal("corrected draft replaced the selected public revision before review")
	}
	previous, err := store.EditorialRevision(ctx, storage.EditorialScope{SiteID: site, Reach: storage.EverythingReach()}, olderID, *old.PublishedRevision)
	must(err)
	if previous.Attribution.AuthorID != oleksii || !previous.Attribution.PublishedAt.Equal(olderDate) {
		t.Fatalf("prior revision attribution changed: %+v", previous.Attribution)
	}
	pendingLastMods := assertPublic(newerPath, olderPath, newerDate, olderDate)
	for url, initialLastMod := range initialLastMods {
		if !pendingLastMods[url].Equal(initialLastMod) {
			t.Fatalf("unpublished corrections changed sitemap lastmod for %s", url)
		}
	}
	approved, err := json.Marshal(map[string]any{"site_id": site, "content_id": olderID, "actor_id": actor, "host_id": host,
		"expected_version": pending.Version, "revision": pending.DraftRevision, "path": olderPath, "visibility": "public"})
	must(err)
	approvalStarted := time.Now().UTC().Truncate(time.Second)
	must(Run(ctx, append(append([]string{}, cli...), "content", "publish", "--file", write("publish.json", approved)), &bytes.Buffer{}))
	approvedLastMods := assertPublic(olderPath, newerPath, correctedDate, newerDate)
	if approvedLastMods[origin+olderPath].Before(approvalStarted) || !approvedLastMods[origin+newerPath].Equal(initialLastMods[origin+newerPath]) {
		t.Fatalf("sitemap lastmod did not reflect the approved correction: %+v", approvedLastMods)
	}
	var auditCount int
	must(database.QueryRowContext(ctx, bind(`SELECT COUNT(*) FROM audit_entries WHERE site_id=? AND content_id=? AND actor_id=?
		AND action='content.published' AND created_at>=?`), idArg(site), idArg(olderID), idArg(actor), started).Scan(&auditCount))
	if auditCount != 2 {
		t.Fatalf("historic dates or mapped authors leaked into audit: valid publication events=%d", auditCount)
	}

	invalidSource := source + "-foreign"
	apply(invalidSource, original, map[string]uuid.UUID{"ella-press": foreign, "oleksii-press": foreign}, false, importer.ErrUnreconciled)
	if _, err := store.ContentStatus(ctx, site, storage.WordPressContentID(site, invalidSource, 4)); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("foreign author produced an article: %v", err)
	}
	var users, editors int
	must(database.QueryRowContext(ctx, bind("SELECT COUNT(*) FROM site_users WHERE site_id=?"), idArg(site)).Scan(&users))
	must(database.QueryRowContext(ctx, bind("SELECT COUNT(DISTINCT user_id) FROM site_user_grants WHERE site_id=? AND role='editor'"), idArg(site)).Scan(&editors))
	if users != 3 || editors != 2 {
		t.Fatalf("import changed target accounts or grants: users=%d editors=%d", users, editors)
	}
	t.Log("verified CLI attribution, owner and editor separation, replay, draft review, audit clock, archive order, RSS, Atom, sitemap, SEO and foreign-owner refusal")
}
