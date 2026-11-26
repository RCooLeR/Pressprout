package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/importer"
	"pressprout/internal/storage"
)

// A site upgraded from the previous release can recover an overlooked WordPress
// pin by replaying its original WXR. This exercises both packaged binaries:
// new draft, unchanged retry, explicit publication, and public archive order.
func seedPreviousReleaseSticky(t *testing.T, previous string, actor, host uuid.UUID, engine storage.Engine, credential string,
	run func(string, ...string) []byte, write func(string, any) string) func(string) {
	t.Helper()
	const source, older, newer = "pinned-news", "/de/older-news", "/de/newer-news"
	site, kind := demoType.SiteID, uuid.New()
	run(previous, "migrate", "--type-file", write("sticky-type.json", storage.TypeDefinition{
		SiteID: site, TypeID: kind, Namespace: "core", Key: "post", Label: "Post",
	}))
	const wxr = `<rss version="2.0" xmlns:wp="http://wordpress.org/export/1.2/"><channel><wp:wxr_version>1.2</wp:wxr_version>
	<item><title>Older news</title><wp:post_id>21</wp:post_id><wp:post_type>post</wp:post_type><wp:post_name>older-news</wp:post_name>
	<wp:status>publish</wp:status><wp:post_date_gmt>2020-01-03 09:00:00</wp:post_date_gmt><wp:is_sticky>1</wp:is_sticky></item>
	<item><title>Newer news</title><wp:post_id>22</wp:post_id><wp:post_type>post</wp:post_type><wp:post_name>newer-news</wp:post_name>
	<wp:status>publish</wp:status><wp:post_date_gmt>2020-02-03 09:00:00</wp:post_date_gmt><wp:is_sticky>0</wp:is_sticky></item></channel></rss>`
	wxfile := filepath.Join(t.TempDir(), "pinned.xml")
	if err := os.WriteFile(wxfile, []byte(wxr), 0600); err != nil {
		t.Fatal(err)
	}
	mapping := write("sticky-map.json", importer.Mapping{SourceKey: source, Types: map[string]importer.TypeMapping{"post": {TypeID: kind, Locale: "de"}},
		Items: map[string]importer.ItemMapping{"21": {PublishPath: older}, "22": {PublishPath: newer}}})
	apply := func(binary string, publish bool) importer.Report {
		t.Helper()
		args := []string{"import", "wordpress", "apply", "--site-id", site.String(), "--actor-id", actor.String(), "--host-id", host.String(),
			"--wxr", wxfile, "--mapping", mapping}
		if publish {
			args = append(args, "--publish")
		}
		var report importer.Report
		if err := json.Unmarshal(run(binary, args...), &report); err != nil {
			t.Fatal(err)
		}
		return report
	}
	checkOrder := func(t *testing.T, binary, first, second string) {
		t.Helper()
		request := releaseDesk(t, binary, engine, credential, host, "")
		_, html := request("GET", "public.example", "/_pressprout/de/archive", "", "", "", 200)
		a, b := bytes.Index(html, []byte(first)), bytes.Index(html, []byte(second))
		if a < 0 || b < 0 || a >= b {
			t.Fatalf("public archive should list %s ahead of %s", first, second)
		}
		wantBadge := first == older
		if bytes.Contains(html, []byte(`class="sticky"`)) != wantBadge || bytes.Contains(html, []byte(">Pinned</span>")) != wantBadge {
			t.Fatal("public archive did not identify its pinned Post")
		}
	}
	if report := apply(previous, true); report.Published != 2 {
		t.Fatal("previous binary did not publish both WordPress records")
	}
	t.Run("previous_release_orders_posts_by_date", func(t *testing.T) { checkOrder(t, previous, newer, older) })
	return func(candidate string) {
		t.Run("upgraded_site_preserves_order_before_replay", func(t *testing.T) { checkOrder(t, candidate, newer, older) })
		if report := apply(candidate, false); report.Outcomes["updated"] != 1 || report.Outcomes["unchanged"] != 1 || report.Published != 0 {
			t.Fatal("WXR replay must change only the sticky Post draft")
		}
		if report := apply(candidate, false); report.Outcomes["unchanged"] != 2 {
			t.Fatal("repeated WXR replay changed an already imported sticky Post")
		}
		t.Run("sticky_draft_keeps_previous_public_order", func(t *testing.T) { checkOrder(t, candidate, newer, older) })
		if report := apply(candidate, true); report.Published != 1 {
			t.Fatal("explicit publication should release only the newly pinned revision")
		}
		t.Run("older_imported_post_pinned_on_publication", func(t *testing.T) { checkOrder(t, candidate, older, newer) })
	}
}
