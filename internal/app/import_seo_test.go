package app

import (
	"bytes"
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

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestWordPressSEOImportContract(t *testing.T) {
	ctx, store, _ := restoreDB(t, true)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, kind, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	host = plainSite(t, store, site)
	check(store.ProvisionType(ctx, storage.TypeDefinition{
		SiteID: site, TypeID: kind, Namespace: "offline", Key: "guide", Label: "Guide",
	}))
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		check(os.WriteFile(path, data, 0600))
		return path
	}
	dsn := write("dsn", []byte(os.Getenv("PRESSPROUT_TEST_DSN")))
	const source, origin = "synthetic-wordpress-seo", "https://imported.example.test"
	const english, ukrainian = "/en/guide", "/uk/guide"
	mapping := importer.Mapping{SourceKey: source, Types: map[string]importer.TypeMapping{"post": {TypeID: kind, Locale: "en"}},
		Items: map[string]importer.ItemMapping{
			"101": {Locale: "en", Group: "guide", PublishPath: english},
			"102": {Locale: "uk", Group: "guide", PublishPath: ukrainian},
		}}
	mappingPath := func() string {
		t.Helper()
		raw, err := json.Marshal(mapping)
		check(err)
		return write("mapping.json", raw)
	}
	clean := write("clean.xml", wordpressSEOFixture("Yoast %%title%%", "1", "", false))
	held := write("held.xml", wordpressSEOFixture("Held Yoast %%title%%", "1", "https://unavailable.invalid/held", true))
	corrected := write("corrected.xml", wordpressSEOFixture("Corrected %%title%%", "2", "", false))
	inventory := func(wxr, provider string) importer.Inventory {
		t.Helper()
		args := []string{"pressprout", "import", "wordpress", "inventory", "--wxr", wxr}
		if provider != "" {
			args = append(args, "--seo-provider", provider)
		}
		var out bytes.Buffer
		check(Run(ctx, args, &out))
		var receipt importer.Inventory
		check(json.Unmarshal(out.Bytes(), &receipt))
		return receipt
	}
	apply := func(wxr, provider string, wantErr error) importer.Report {
		t.Helper()
		args := []string{"pressprout", "--engine", os.Getenv("PRESSPROUT_TEST_ENGINE"), "--dsn-file", dsn,
			"import", "wordpress", "apply", "--wxr", wxr, "--mapping", mappingPath(), "--site-id", site.String(),
			"--actor-id", actor.String(), "--publish", "--host-id", host.String()}
		if provider != "" {
			args = append(args, "--seo-provider", provider)
		}
		var out bytes.Buffer
		if err := Run(ctx, args, &out); !errors.Is(err, wantErr) {
			t.Fatalf("apply profile %q: got %v, want %v", provider, err, wantErr)
		}
		var receipt importer.Report
		check(json.Unmarshal(out.Bytes(), &receipt))
		if !receipt.Complete || len(receipt.Details) != 2 {
			t.Fatalf("incomplete import receipt: %+v", receipt)
		}
		return receipt
	}
	handler, err := siteHandler(ctx, site, host, store, siteConfig{public: origin, themesDir: t.TempDir()})
	check(err)
	page := func(path, robots string, want, absent []string) string {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, origin+path, nil).WithContext(ctx))
		body := w.Body.String()
		if w.Code != http.StatusOK || w.Header().Get("X-Robots-Tag") != robots {
			t.Fatalf("%s: HTTP %d, robots %q, want %q", path, w.Code, w.Header().Get("X-Robots-Tag"), robots)
		}
		for _, needle := range want {
			if !strings.Contains(body, needle) {
				t.Errorf("%s lacks %q", path, needle)
			}
		}
		for _, needle := range absent {
			if strings.Contains(body, needle) {
				t.Errorf("%s unexpectedly contains %q", path, needle)
			}
		}
		return body
	}
	contentID := storage.WordPressContentID(site, source, 101)
	draft := func() (storage.ContentStatus, storage.Snapshot) {
		t.Helper()
		status, err := store.ContentStatus(ctx, site, contentID)
		check(err)
		snapshot, err := store.EditorialRevision(ctx, storage.EditorialScope{SiteID: site, Reach: storage.EverythingReach()}, contentID, status.DraftRevision)
		check(err)
		return status, snapshot
	}

	for _, provider := range []string{"yoast", "rank-math"} {
		inv := inventory(clean, provider).SEO
		if inv == nil || inv.Provider != provider || inv.ConvertedItems != 2 || inv.ConvertedMetadata < 8 ||
			inv.BlockedItems != 0 || inv.Issues["seo_unselected_provider"] == 0 || len(inv.Examples) == 0 {
			t.Fatalf("%s did not account for converted and unselected metadata: %+v", provider, inv)
		}
	}
	inv := inventory(held, "yoast").SEO
	if inv == nil || inv.BlockedItems != 2 || inv.Issues["seo_unsupported_canonical"] != 1 || inv.Issues["seo_invalid_robots"] != 1 {
		t.Fatalf("inventory missed publication blockers: %+v", inv)
	}
	if report := apply(clean, "yoast", nil); report.Outcomes["created"] != 2 || report.Published != 2 || report.PublicationHeld != 0 {
		t.Fatalf("unexpected initial Yoast apply: %+v", report)
	}
	status, snapshot := draft()
	native := content.ReadSEO(snapshot.Body)
	if native.Title != "Yoast English guide" || native.SocialTitle != "Yoast Open Graph" ||
		native.TwitterTitle != "Yoast Twitter" || !native.NoIndex || !native.NoFollow ||
		native.MaxSnippet == nil || *native.MaxSnippet != 0 {
		t.Fatalf("wrong native Yoast revision: %+v", native)
	}
	const restricted = "noindex, nofollow, max-snippet:0"
	first := page(english, restricted, []string{
		"<title>Yoast English guide</title>", `property="og:title" content="Yoast Open Graph"`,
		`name="twitter:title" content="Yoast Twitter"`, `name="robots" content="` + restricted + `"`,
		`rel="canonical" href="` + origin + english + `"`,
	}, []string{"Rank Math", "wordpress.example.test"})
	page(ukrainian, "", nil, []string{`hreflang="en"`})
	entries, err := store.SitemapEntries(ctx, site, host, uuid.Nil, uuid.Nil)
	check(err)
	if len(entries) != 1 || entries[0].Path != ukrainian {
		t.Fatalf("Yoast noindex did not exclude only the English article: %+v", entries)
	}

	blocked := apply(held, "yoast", importer.ErrUnreconciled)
	if blocked.PublicationHeld != 2 || blocked.Published != 0 || blocked.Outcomes["updated"] != 2 {
		t.Fatalf("unsupported canonical or robots did not hold publication: %+v", blocked)
	}
	heldStatus, heldDraft := draft()
	if heldStatus.DraftRevision <= status.DraftRevision || heldStatus.PublishedRevision == nil ||
		status.PublishedRevision == nil || *heldStatus.PublishedRevision != *status.PublishedRevision ||
		content.ReadSEO(heldDraft.Body).Title != "Held Yoast English guide" {
		t.Fatal("held import did not separate the new draft from the last good publication")
	}
	if retained := page(english, restricted, nil, []string{"Held Yoast", "unavailable.invalid"}); retained != first {
		t.Fatal("the held import changed the last good public page")
	}
	forgotten := apply(corrected, "", importer.ErrUnreconciled)
	if forgotten.Published != 0 || forgotten.Outcomes["conflict"] != 2 {
		t.Fatalf("checkpoint permitted an implicit provider reset: %+v", forgotten)
	}
	for _, detail := range forgotten.Details {
		if !strings.Contains(detail.Reason, "--seo-provider") {
			t.Fatalf("checkpoint did not identify the required selector: %+v", detail)
		}
	}
	if current, _ := draft(); current.Version != heldStatus.Version {
		t.Fatal("missing provider mutated a checkpointed draft")
	}

	if retry := apply(corrected, "yoast", nil); retry.PublicationHeld != 0 || retry.Published != 2 {
		t.Fatalf("corrected source did not publish: %+v", retry)
	}
	page(english, "nofollow, max-snippet:0", []string{"<title>Corrected English guide</title>", `hreflang="uk"`}, nil)
	page(ukrainian, "", []string{`hreflang="en"`}, nil)
	mapping.SEOProvider = "rank-math"
	if switched := apply(corrected, "", nil); switched.Inventory.SEO == nil || switched.Inventory.SEO.Provider != "rank-math" || switched.Published != 2 {
		t.Fatalf("explicit mapping provider did not switch converters: %+v", switched)
	}
	status, snapshot = draft()
	native = content.ReadSEO(snapshot.Body)
	if native.Title != "Rank Math English guide" || native.SocialTitle != "Rank Math Facebook" ||
		native.TwitterTitle != "Rank Math Twitter" || native.NoIndex || !native.NoArchive ||
		native.MaxVideoPreview == nil || *native.MaxVideoPreview != -1 {
		t.Fatalf("wrong native Rank Math revision: %+v", native)
	}
	const rankRobots = "noarchive, max-video-preview:-1, max-image-preview:large"
	page(english, rankRobots, []string{
		"<title>Rank Math English guide</title>", `property="og:title" content="Rank Math Facebook"`,
		`name="twitter:title" content="Rank Math Twitter"`, `hreflang="uk"`,
	}, []string{"Yoast"})
	entries, err = store.SitemapEntries(ctx, site, host, uuid.Nil, uuid.Nil)
	check(err)
	if len(entries) != 2 {
		t.Fatalf("corrected and explicitly switched articles should be indexable: %+v", entries)
	}
	local, err := store.SaveDraft(ctx, storage.SaveDraftInput{
		ContentID: contentID, TypeID: kind, EditorID: actor, ExpectedVersion: status.Version,
		Title: "Local edit", Slug: snapshot.Slug, Body: snapshot.Body, Values: snapshot.Values,
	})
	check(err)
	conflict := apply(corrected, "", importer.ErrUnreconciled)
	if conflict.Outcomes["conflict"] != 1 {
		t.Fatalf("import overwrote local edit: %+v", conflict)
	}
	if _, actual := draft(); actual.Title != local.Title || actual.Revision != local.Revision {
		t.Fatal("local immutable revision was replaced")
	}
	page(english, rankRobots, []string{"<title>Rank Math English guide</title>"}, []string{"Local edit"})

	mapping.SourceKey, mapping.SEOProvider = "unselected-wordpress-seo", ""
	mapping.Items["101"] = importer.ItemMapping{Locale: "en", PublishPath: "/en/legacy-guide"}
	mapping.Items["102"] = importer.ItemMapping{Locale: "uk", PublishPath: "/uk/legacy-guide"}
	legacy := apply(held, "", nil)
	if legacy.Inventory.SEO != nil || legacy.PublicationHeld != 0 || legacy.Published != 2 {
		t.Fatalf("unselected legacy import applied plugin metadata: %+v", legacy)
	}
	page("/en/legacy-guide", "", []string{"<title>English guide</title>"}, []string{"Yoast", "Rank Math", "unavailable.invalid"})
}

func wordpressSEOFixture(yoastTitle, noindex, canonical string, malformed bool) []byte {
	var out bytes.Buffer
	out.WriteString(`<rss version="2.0" xmlns:wp="http://wordpress.org/export/1.2/" xmlns:content="http://purl.org/rss/1.0/modules/content/"><channel><wp:wxr_version>1.2</wp:wxr_version>`)
	for _, item := range []struct {
		id            int
		title, locale string
	}{{101, "English guide", "en"}, {102, "Ukrainian guide", "uk"}} {
		link := "https://wordpress.example.test/" + item.locale + "/guide"
		fmt.Fprintf(&out, `<item><title>%s</title><link>%s</link><wp:post_id>%d</wp:post_id><wp:post_type>post</wp:post_type>
			<wp:status>publish</wp:status><wp:post_name>guide</wp:post_name><content:encoded><![CDATA[<p>Imported paragraph</p>]]></content:encoded>`,
			item.title, link, item.id)
		itemCanonical, index, title, follow, advanced := link, "2", "Yoast %%title%%", "0", "none"
		if item.id == 101 {
			index, title, follow, advanced = noindex, yoastTitle, "1", "max-snippet:0"
			if canonical != "" {
				itemCanonical = canonical
			}
		} else if malformed {
			title, advanced = yoastTitle, "max-snippet:broken"
		} else if strings.HasPrefix(yoastTitle, "Corrected") {
			title = yoastTitle
		}
		for _, meta := range [][2]string{
			{"_yoast_wpseo_title", title}, {"_yoast_wpseo_opengraph-title", "Yoast Open Graph"},
			{"_yoast_wpseo_twitter-title", "Yoast Twitter"}, {"_yoast_wpseo_canonical", itemCanonical},
			{"_yoast_wpseo_meta-robots-noindex", index}, {"_yoast_wpseo_meta-robots-nofollow", follow},
			{"_yoast_wpseo_meta-robots-adv", advanced},
			{"rank_math_title", "Rank Math %title%"}, {"rank_math_facebook_title", "Rank Math Facebook"},
			{"rank_math_twitter_use_facebook", "off"}, {"rank_math_twitter_title", "Rank Math Twitter"},
			{"rank_math_canonical_url", link}, {"rank_math_robots", `a:2:{i:0;s:5:"index";i:1;s:9:"noarchive";}`},
			{"rank_math_advanced_robots", `a:2:{s:17:"max-video-preview";i:-1;s:17:"max-image-preview";s:5:"large";}`},
		} {
			fmt.Fprintf(&out, "<wp:postmeta><wp:meta_key>%s</wp:meta_key><wp:meta_value>", meta[0])
			_ = xml.EscapeText(&out, []byte(meta[1]))
			out.WriteString("</wp:meta_value></wp:postmeta>")
		}
		out.WriteString("</item>")
	}
	out.WriteString("</channel></rss>")
	return out.Bytes()
}
