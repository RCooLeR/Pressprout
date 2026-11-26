package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/importer"
	"pressprout/internal/storage"
)

// Use identical WXR bytes on both binaries. The upgrade should populate the
// private desk fields without manufacturing a new revision or republishing.
func seedPreviousReleaseImportedFocus(t *testing.T, previous string, engine storage.Engine, credential string, host, actor uuid.UUID,
	session string, execute func(string, ...string) ([]byte, error), write func(string, any) string) func(string) {
	t.Helper()
	type article struct {
		provider, locale, path string
		meta                   string
		expected               storage.SEOFocusGroups
		id                     uuid.UUID
		args                   []string
	}
	meta := func(key, value string) string {
		return `<wp:postmeta><wp:meta_key>` + key + `</wp:meta_key><wp:meta_value><![CDATA[` + value + `]]></wp:meta_value></wp:postmeta>`
	}
	// Cover the long phrases and independently analyzed target lists found
	// in the original installations, using synthetic text for both fixtures.
	yoastPrimary := strings.Repeat("тема ", 18) + "кураторство"
	keywords := []string{"curation", "community", "preservation"}
	for i := len(keywords); i < 20; i++ {
		keywords = append(keywords, fmt.Sprintf("editorial topic %d", i))
	}
	rankFocus := storage.SEOFocusGroups{Phrases: keywords[:1]}
	for _, keyword := range keywords[1:] {
		rankFocus.Related = append(rankFocus.Related, []string{keyword})
	}
	articles := []article{
		{provider: "yoast", locale: "uk", expected: storage.SEOFocusGroups{Phrases: []string{yoastPrimary, "добір"}, Related: [][]string{{"громада", "спільнота"}}},
			meta: meta("_yoast_wpseo_focuskw", yoastPrimary) + meta("_yoast_wpseo_focuskeywords", `[{"keyword":"громада","score":"bad"}]`) + meta("_yoast_wpseo_keywordsynonyms", `["добір","спільнота"]`)},
		{provider: "rank-math", locale: "en", expected: rankFocus, meta: meta("rank_math_focus_keyword", strings.Join(keywords, ", "))},
	}
	const id = 179
	apply := func(t *testing.T, binary string, a article, wantConflict bool) importer.Report {
		t.Helper()
		data, err := execute(binary, a.args...)
		if (err != nil) != wantConflict {
			t.Fatalf("%s WXR apply: %v (expected conflict %t)", a.provider, err, wantConflict)
		}
		var result importer.Report
		// The CLI prints a reconciliation error on stderr after the JSON
		// report when an item conflicts. The fixture captures both streams.
		if err := json.NewDecoder(bytes.NewReader(data)).Decode(&result); err != nil || (result.Outcomes["conflict"] > 0) != wantConflict {
			t.Fatalf("%s WXR outcome %v: %v", a.provider, result.Outcomes, err)
		}
		return result
	}
	for i := range articles {
		a := &articles[i]
		source := "focus-" + a.provider
		a.id = storage.WordPressContentID(demoType.SiteID, source, id)
		a.path = "/" + a.locale + "/focus-rehearsal"
		wxr := filepath.Join(t.TempDir(), "focus.xml")
		data := fmt.Sprintf(`<rss version="2.0" xmlns:wp="http://wordpress.org/export/1.2/" xmlns:content="http://purl.org/rss/1.0/modules/content/"><channel>
		<wp:wxr_version>1.2</wp:wxr_version><item><title>Archive notes</title><wp:post_id>%d</wp:post_id><wp:post_type>post</wp:post_type>
		<wp:post_name>focus-rehearsal</wp:post_name><wp:status>publish</wp:status><content:encoded><![CDATA[<!-- wp:paragraph --><p>Library news.</p><!-- /wp:paragraph -->]]></content:encoded>%s</item></channel></rss>`, id, a.meta)
		if err := os.WriteFile(wxr, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		mapping := write(source+".json", importer.Mapping{SourceKey: source, Types: map[string]importer.TypeMapping{"post": {TypeID: demoType.TypeID, Locale: a.locale}},
			Items: map[string]importer.ItemMapping{strconv.Itoa(id): {PublishPath: a.path}}})
		a.args = []string{"import", "wordpress", "apply", "--wxr", wxr, "--mapping", mapping, "--site-id", demoType.SiteID.String(), "--actor-id", actor.String(),
			"--seo-provider", a.provider, "--publish", "--host-id", host.String()}
		if result := apply(t, previous, *a, false); result.Published != 1 || result.Outcomes["created"] != 1 {
			t.Fatalf("prior %s import did not publish one article", a.provider)
		}
	}
	// A real desk session from before the upgrade exercises both the old
	// response shape and the new optimistic version for imported focus data.
	readFocus := func(t *testing.T, raw []byte, tag string, version int64, groups storage.SEOFocusGroups) {
		t.Helper()
		var got storage.SEOFocus
		if err := json.Unmarshal(raw, &got); err != nil || got.Version != version || tag != fmt.Sprintf(`"%d"`, version) ||
			!slices.Equal(got.Phrases, groups.Phrases) || !slices.EqualFunc(got.Related, groups.Related, slices.Equal) {
			t.Fatalf("unexpected private focus version or groups: %+v, ETag %s", got, tag)
		}
	}
	if !t.Run("prior_release_retains_source_without_applying_focus", func(t *testing.T) {
		request := releaseDesk(t, previous, engine, credential, host, session)
		for _, a := range articles {
			h, raw := request(http.MethodGet, "desk.example", "/api/v1/content/"+a.id.String()+"/seo-focus", "", "", "", http.StatusOK)
			readFocus(t, raw, h.Get("ETag"), 0, storage.SEOFocusGroups{})
		}
	}) {
		t.FailNow()
	}
	return func(current string) {
		if !t.Run("reapply_vendor_focus_without_republishing_and_keep_editor_changes", func(t *testing.T) {
			request := releaseDesk(t, current, engine, credential, host, session)
			for _, a := range articles {
				for _, want := range []int{1, 0} {
					report := apply(t, current, a, false)
					if report.Outcomes["unchanged"] != 1 || report.Published != 0 || report.SEOFocusUpdated != want {
						t.Fatalf("%s replay: %#v, %d private updates, %d publications", a.provider, report.Outcomes, report.SEOFocusUpdated, report.Published)
					}
				}
				endpoint := "/api/v1/content/" + a.id.String() + "/seo-focus"
				h, raw := request(http.MethodGet, "desk.example", endpoint, "", "", "", http.StatusOK)
				readFocus(t, raw, h.Get("ETag"), 1, a.expected)
				_, page := request(http.MethodGet, "public.example", a.path, "", "", "", http.StatusOK)
				term := a.expected.Related[0][0]
				if strings.Contains(string(page), term) || !strings.Contains(string(page), "Library news.") {
					t.Fatalf("%s public page exposed a private term or lost its content", a.provider)
				}
				_, results := request(http.MethodGet, "public.example", "/_pressprout/"+a.locale+"/search?q="+url.QueryEscape(term), "", "", "", http.StatusOK)
				if strings.Contains(string(results), `href="https://public.example`+a.path+`"`) {
					t.Fatalf("%s public search indexed private focus", a.provider)
				}
				// A primary-only client keeps imported related phrases. Once it
				// edits the private record, the WXR can no longer overwrite it.
				manual := a.expected
				manual.Phrases = []string{"editor selection"}
				h, raw = request(http.MethodPut, "desk.example", endpoint, `{"phrases":["editor selection"]}`, h.Get("ETag"), "", http.StatusOK)
				readFocus(t, raw, h.Get("ETag"), 2, manual)
				apply(t, current, a, true)
				h, raw = request(http.MethodGet, "desk.example", endpoint, "", "", "", http.StatusOK)
				readFocus(t, raw, h.Get("ETag"), 2, manual)
			}
		}) {
			t.FailNow()
		}
	}
}
