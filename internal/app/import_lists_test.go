package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"golang.org/x/net/html"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Follow an existing WXR checkpoint through conversion, an unsupported edit,
// correction and local editing. The two readers keep their own public caches.
func TestWordPressListImportContract(t *testing.T) {
	ctx, store, _ := restoreDB(t, true)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, actor, kind := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	host = plainSite(t, store, site)
	check(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "recipe", Key: "guide", Label: "Guide"}))
	const source, origin, path = "wordpress-lists", "https://lists.example.test", "/en/method"
	const sourceID = 42
	id := storage.WordPressContentID(site, source, sourceID)
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		t.Helper()
		file := filepath.Join(dir, name)
		check(os.WriteFile(file, data, 0600))
		return file
	}
	profile := importer.Mapping{SourceKey: source,
		Types: map[string]importer.TypeMapping{"post": {TypeID: kind, Locale: "en"}},
		Items: map[string]importer.ItemMapping{"42": {PublishPath: path}}}
	writeMapping := func() string {
		t.Helper()
		data, err := json.Marshal(profile)
		check(err)
		return write("mapping.json", data)
	}
	mapping := writeMapping()
	dsn := write("dsn", []byte(os.Getenv("PRESSPROUT_TEST_DSN")))
	const markup = `<!-- wp:paragraph --><p>Before recipe</p><!-- /wp:paragraph -->
<!-- wp:list {"ordered":true,"type":"upper-roman","start":9,"reversed":true} -->
<ol reversed start="9" style="list-style-type:upper-roman" class="wp-block-list"><!-- wp:list-item -->
<li>Collect <strong>rosemary</strong><!-- wp:list -->
<ul class="wp-block-list"><!-- wp:list-item --><li>Read the <a href="/guide">guide</a></li><!-- /wp:list-item --></ul>
<!-- /wp:list --></li><!-- /wp:list-item -->
<!-- wp:list-item --><li>Store bundles</li><!-- /wp:list-item --></ol><!-- /wp:list -->
<!-- wp:paragraph --><p>After recipe</p><!-- /wp:paragraph -->`
	wx := func(body string) string {
		return write("recipe.xml", []byte(`<rss version="2.0" xmlns:wp="http://wordpress.org/export/1.2/" xmlns:content="http://purl.org/rss/1.0/modules/content/"><channel><wp:wxr_version>1.2</wp:wxr_version><item><title>Recipe</title><wp:post_id>42</wp:post_id><wp:post_name>method</wp:post_name><wp:post_type>post</wp:post_type><wp:status>publish</wp:status><content:encoded><![CDATA[`+body+`]]></content:encoded></item></channel></rss>`))
	}
	apply := func(body string, lists bool, wantErr error) importer.Report {
		t.Helper()
		args := []string{"pressprout", "--engine", os.Getenv("PRESSPROUT_TEST_ENGINE"), "--dsn-file", dsn, "import", "wordpress", "apply", "--site-id", site.String(),
			"--host-id", host.String(), "--actor-id", actor.String(), "--mapping", mapping, "--wxr", wx(body), "--publish"}
		if lists {
			args = append(args, "--lists")
		}
		var out bytes.Buffer
		if err := Run(ctx, args, &out); !errors.Is(err, wantErr) {
			t.Fatalf("apply: got %v, want %v; receipt %s", err, wantErr, out.Bytes())
		}
		var report importer.Report
		check(json.Unmarshal(out.Bytes(), &report))
		return report
	}
	snapshot := func() storage.Snapshot {
		t.Helper()
		status, err := store.ContentStatus(ctx, site, id)
		check(err)
		snap, err := store.GetRevision(ctx, id, kind, status.DraftRevision)
		check(err)
		return snap
	}
	reader := func() http.Handler {
		t.Helper()
		h, err := siteHandler(ctx, site, host, store, siteConfig{public: origin, themesDir: dir})
		check(err)
		return h
	}
	first, second := reader(), reader()
	page := func(h http.Handler) string {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, origin+path, nil).WithContext(ctx))
		if w.Code != http.StatusOK {
			t.Fatalf("public article returned %d", w.Code)
		}
		return w.Body.String()
	}
	search := func(word string, present bool) {
		t.Helper()
		rows, err := store.SearchPublished(ctx, storage.ArchiveQuery{SiteID: site, HostID: host, Locale: "en", Limit: 10}, word)
		check(err)
		if (len(rows) == 1 && rows[0].ContentID == id) != present || len(rows) > 1 {
			t.Fatalf("unexpected public search membership for %q: %d rows", word, len(rows))
		}
	}
	var output bytes.Buffer
	check(Run(ctx, []string{"pressprout", "import", "wordpress", "inventory", "--wxr", wx(markup), "--lists"}, &output))
	var inventory importer.Inventory
	check(json.Unmarshal(output.Bytes(), &inventory))
	if inventory.Blocks["converted_lists"] != 1 {
		t.Fatal("offline inventory missed the convertible list")
	}
	if report := apply(markup, false, nil); report.Published != 1 || strings.Contains(page(first), "rosemary") || strings.Contains(page(second), "rosemary") {
		t.Fatal("legacy import did not keep the unconverted list in the source alone")
	}
	search("rosemary", false)
	if report := apply(markup, true, nil); report.Outcomes["updated"] != 1 || report.Published != 1 {
		t.Fatal("opt-in failed to update the original article", report)
	}
	selected := snapshot()
	blocks, _, err := content.ParseBlocks(selected.Body)
	check(err)
	if len(blocks) != 3 || blocks[1].List == nil || len(blocks[1].List.Items) != 2 {
		t.Fatal("expected an editable list between the original paragraphs")
	}
	for _, h := range []http.Handler{first, second} {
		raw := page(h)
		root, err := html.Parse(strings.NewReader(raw))
		check(err)
		var semanticList bool
		for node := range root.Descendants() {
			if node.Data != "ol" {
				continue
			}
			attrs := make(map[string]string)
			for _, attr := range node.Attr {
				attrs[attr.Key] = attr.Val
			}
			if attrs["id"] == blocks[1].ID {
				_, reversed := attrs["reversed"]
				semanticList = reversed && attrs["start"] == "9" && attrs["type"] == "I"
			}
		}
		if !semanticList || !strings.Contains(raw, "<strong>rosemary</strong>") || !strings.Contains(raw, `<a href="/guide">guide</a>`) ||
			strings.Contains(raw, "<!-- wp:list") {
			t.Fatal("published list lost its numbering or inline content")
		}
	}
	search("rosemary", true)
	if report := apply(markup, true, nil); report.Outcomes["unchanged"] != 1 || report.Published != 0 || selected.Revision != snapshot().Revision {
		t.Fatal("identical replay changed the selected revision")
	}
	bad := strings.Replace(markup, `href="/guide"`, `href="mailto:private@example.invalid"`, 1)
	held := apply(bad, true, importer.ErrUnreconciled)
	if held.ListsPublicationHeld != 1 || !slices.Equal(held.ListsPublicationHeldIDs, []int64{sourceID}) || held.Published != 0 ||
		held.Inventory.Unsupported["lists_unconverted"] != 1 || !strings.Contains(page(second), "<strong>rosemary</strong>") {
		t.Fatal("unsafe or unsupported list replaced the last good publication", held)
	}
	group := "<!-- wp:group --><div>" + markup + "</div><!-- /wp:group -->"
	if report := apply(group, true, importer.ErrUnreconciled); report.ListsPublicationHeld != 1 ||
		report.Inventory.Unsupported["lists_unconverted"] != 1 || report.Published != 0 {
		t.Fatal("a list inside an unsupported container bypassed the publication hold")
	}
	pending := snapshot()
	if report := apply(bad, false, importer.ErrUnreconciled); report.Outcomes["conflict"] != 1 || len(report.Details) != 1 ||
		!strings.Contains(report.Details[0].Reason, "--lists") || pending.Revision != snapshot().Revision {
		t.Fatal("missing selector bypassed the publication hold")
	}
	corrected := strings.Replace(markup, "rosemary", "oregano", 1)
	profile.ConvertLists = true
	writeMapping()
	if report := apply(corrected, false, nil); report.Published != 1 || report.ListsPublicationHeld != 0 {
		t.Fatal("corrected list failed to publish", report)
	}
	search("rosemary", false)
	search("oregano", true)
	revised := snapshot()
	updated, _, err := content.ParseBlocks(revised.Body)
	check(err)
	if len(updated) != 3 || updated[1].List == nil || updated[1].ID != blocks[1].ID || updated[1].List.Items[0].ID != blocks[1].List.Items[0].ID {
		t.Fatal("text correction replaced the list or its first item identity")
	}
	// Gutenberg serializes no item UUIDs. Moving an unchanged source row must
	// keep its own public anchor, including the child attached to a moved parent.
	const tail = "<!-- wp:list-item --><li>Store bundles</li><!-- /wp:list-item -->"
	reordered := strings.Replace(corrected, tail, "", 1)
	reordered = strings.Replace(reordered, `class="wp-block-list">`, `class="wp-block-list">`+tail, 1)
	if report := apply(reordered, true, nil); report.Published != 1 {
		t.Fatal("source reorder did not publish")
	}
	moved := snapshot()
	movedBlocks, _, err := content.ParseBlocks(moved.Body)
	check(err)
	before, after := updated[1].List.Items, movedBlocks[1].List.Items
	if len(after) != 2 || after[0].ID != before[1].ID || after[1].ID != before[0].ID ||
		after[1].List == nil || after[1].List.Items[0].ID != before[0].List.Items[0].ID {
		t.Fatal("source reorder reassigned an existing list item anchor")
	}
	// An explicit complete removal retires fragment IDs. A later addition
	// with the same source markup must not repurpose those public links.
	if report := apply("<!-- wp:paragraph --><p>Temporarily removed</p><!-- /wp:paragraph -->", true, nil); report.Published != 1 {
		t.Fatal("list removal did not publish")
	}
	search("oregano", false)
	if report := apply(reordered, true, nil); report.Published != 1 {
		t.Fatal("reintroduced list did not publish")
	}
	restored := snapshot()
	reintroduced, _, err := content.ParseBlocks(restored.Body)
	check(err)
	if len(reintroduced) != 3 || reintroduced[1].List == nil || reintroduced[1].ID == movedBlocks[1].ID ||
		reintroduced[1].List.Items[0].ID == after[0].ID || reintroduced[1].List.Items[1].List.Items[0].ID == after[1].List.Items[0].ID {
		t.Fatal("reintroducing a removed list reused retired public fragments")
	}
	state, err := store.ContentStatus(ctx, site, id)
	check(err)
	local, err := store.SaveDraft(ctx, storage.SaveDraftInput{TypeID: kind, ContentID: id, EditorID: actor, ExpectedVersion: state.Version,
		Title: "Local editing", Slug: restored.Slug, Body: restored.Body, Values: restored.Values})
	check(err)
	if report := apply(markup, true, importer.ErrUnreconciled); report.Outcomes["conflict"] != 1 || snapshot().Revision != local.Revision ||
		!strings.Contains(page(first), "<strong>oregano</strong>") {
		t.Fatal("source replay replaced a local edit or the public revision")
	}
}
