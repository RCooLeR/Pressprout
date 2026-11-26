package app

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/importer"
	"pressprout/internal/storage"
)

type previousReleaseExcerptUpgrade struct {
	session string
	execute func(string, ...string) ([]byte, error)
}

// Keep the WXR import and its first public UUID on the predecessor. An
// operator can recover original subscriptions after the content already moved.
func seedPreviousReleaseFeedCutover(t *testing.T, previous string, engine storage.Engine, credential string,
	actor, host uuid.UUID, run func(string, ...string) []byte, excerptUpgrade *previousReleaseExcerptUpgrade) func(string) {
	t.Helper()
	dir := t.TempDir()
	write := func(name, data string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const source = "archived-press"
	const dest = "/uk/moved-post"
	const oldLink = "https://old.example/archive/7"
	const rssGUID = "https://first.example/?p=19"
	const atomID = "tag:old.example,2010:article-Seven"
	const feedID = "tag:old.example,2010:main-feed"
	kind := uuid.New()
	def, err := json.Marshal(storage.TypeDefinition{SiteID: demoType.SiteID, TypeID: kind, Namespace: "archive", Key: "post", Label: "Imported posts"})
	if err != nil {
		t.Fatal(err)
	}
	run(previous, "migrate", "--type-file", write("type.json", string(def)))
	const publicText = "Public source text."
	const authoredExcerpt = "Archived & selected excerpt."
	excerptXML := ""
	if excerptUpgrade != nil {
		excerptXML = `<excerpt:encoded><![CDATA[Archived &amp; <strong>selected</strong> excerpt.]]></excerpt:encoded>`
	}
	wxr := write("source.xml", `<rss version="2.0" xmlns:wp="http://wordpress.org/export/1.2/" xmlns:content="http://purl.org/rss/1.0/modules/content/" xmlns:excerpt="http://wordpress.org/export/1.2/excerpt/"><channel>
<wp:wxr_version>1.2</wp:wxr_version><item><title>Archived article</title><link>`+oldLink+`</link>
<wp:post_id>7</wp:post_id><wp:post_type>post</wp:post_type><wp:post_name>moved-post</wp:post_name><wp:status>publish</wp:status>
<content:encoded><![CDATA[<!-- wp:paragraph --><p>`+publicText+`</p><!-- /wp:paragraph -->]]></content:encoded>`+excerptXML+`</item></channel></rss>`)
	mapping := write("articles.json", fmt.Sprintf(`{"source_key":%q,"types":{"post":{"type_id":%q,"locale":"uk"}},"items":{"7":{"publish_path":%q}}}`, source, kind.String(), dest))
	draftArgs := []string{"import", "wordpress", "apply", "--wxr", wxr, "--mapping", mapping, "--site-id", demoType.SiteID.String(),
		"--actor-id", actor.String()}
	publishArgs := append(append([]string(nil), draftArgs...), "--publish", "--host-id", host.String())
	run(previous, publishArgs...)
	contentID := storage.WordPressContentID(demoType.SiteID, source, 7)
	nativeID := contentID.URN()
	const nativeFeed = "/_pressprout/uk/feed.atom"
	rss := write("rss.xml", `<rss version="2.0"><channel><item><link>`+oldLink+`</link><guid isPermaLink="false">`+rssGUID+`</guid></item></channel></rss>`)
	atom := write("atom.xml", `<feed xmlns="http://www.w3.org/2005/Atom"><id>`+feedID+`</id><entry><link rel="alternate" href="`+oldLink+`"/><id>`+atomID+`</id></entry></feed>`)
	feedArgs := []string{"import", "wordpress", "feeds", "--wxr", wxr, "--rss", rss, "--atom", atom, "--apply",
		"--site-id", demoType.SiteID.String(), "--host-id", host.String(), "--type-id", kind.String(), "--source-key", source}
	const readingPath = "/api/v1/site/reading"
	readingSettings := func(mode string) string {
		return fmt.Sprintf(`{"default_locale":"uk","feed_items":20,"feed_content":%q,"locales":[{"locale":"uk"}]}`, mode)
	}
	if excerptUpgrade != nil {
		run(previous, feedArgs...)
	}
	if !t.Run("predecessor_serves_imported_post_in_native_feed", func(t *testing.T) {
		if excerptUpgrade != nil {
			call := releaseDesk(t, previous, engine, credential, host, excerptUpgrade.session, "--wordpress-feed-source", source)
			header, raw := call(http.MethodPut, "desk.example", readingPath, readingSettings("full"), `"0"`, "", http.StatusOK)
			if header.Get("ETag") != `"1"` {
				t.Fatal("predecessor did not advance the reading settings version")
			}
			checkFeedSettings(t, raw, 20, "full")
			checkPreviousReleaseExcerptFeeds(t, call, dest, nativeID, rssGUID, atomID, feedID, publicText, publicText)
			return
		}
		call := releaseDesk(t, previous, engine, credential, host, "")
		_, raw := call(http.MethodGet, "public.example", nativeFeed, "", "", "", http.StatusOK)
		if !bytes.Contains(raw, []byte(nativeID)) || !bytes.Contains(raw, []byte(dest)) {
			t.Fatal("predecessor did not publish the WXR import")
		}
	}) {
		t.FailNow()
	}
	return func(current string) {
		if excerptUpgrade != nil {
			t.Run("candidate_refreshes_authored_excerpt_and_preserves_subscriptions", func(t *testing.T) {
				call := releaseDesk(t, current, engine, credential, host, excerptUpgrade.session, "--wordpress-feed-source", source)
				header, raw := call(http.MethodGet, "desk.example", readingPath, "", "", "", http.StatusOK)
				if header.Get("ETag") != `"1"` {
					t.Fatal("migration changed the reading settings version")
				}
				checkFeedSettings(t, raw, 20, "full")
				checkFeeds := func(summary, body string) {
					t.Helper()
					checkPreviousReleaseExcerptFeeds(t, call, dest, nativeID, rssGUID, atomID, feedID, summary, body)
				}
				receipt := func(raw []byte, outcome string, published int) importer.ItemResult {
					t.Helper()
					var report importer.Report
					if err := json.NewDecoder(bytes.NewReader(raw)).Decode(&report); err != nil || !report.Complete ||
						report.Outcomes[outcome] != 1 || len(report.Details) != 1 || report.Published != published ||
						report.Details[0].ExternalID != 7 {
						t.Fatalf("expected one %s WordPress receipt and %d publications: %v (%+v)", outcome, published, err, report.Outcomes)
					}
					if result := report.Details[0].Result; outcome != "conflict" && (result == nil || result.ContentID != contentID) {
						t.Fatal("WordPress refresh changed content identity")
					}
					return report.Details[0]
				}
				checkFeeds(publicText, publicText)
				staged := receipt(run(current, draftArgs...), "updated", 0).Result
				if !staged.PreviousPublic || staged.Revision != 2 {
					t.Fatal("excerpt refresh did not create a draft while retaining the original publication")
				}
				checkFeeds(publicText, publicText)
				published := receipt(run(current, publishArgs...), "unchanged", 1).Result
				repeated := receipt(run(current, publishArgs...), "unchanged", 0).Result
				if published.Revision != staged.Revision || repeated.Revision != published.Revision || repeated.Version != published.Version {
					t.Fatal("publication or repeat import changed the refreshed revision")
				}
				checkFeeds(authoredExcerpt, publicText)
				header, raw = call(http.MethodPut, "desk.example", readingPath, readingSettings("excerpt"), `"1"`, "", http.StatusOK)
				if header.Get("ETag") != `"2"` {
					t.Fatal("candidate did not advance the reading settings version")
				}
				checkFeedSettings(t, raw, 20, "excerpt")
				checkFeeds(authoredExcerpt, "")
				save := storage.SaveDraftInput{ContentID: contentID, TypeID: kind, EditorID: actor,
					ExpectedVersion: repeated.Version, Title: "Manual draft", Slug: "moved-post",
					Body: json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[],"excerpt":"Unpublished manual excerpt."}`)}
				raw, err := json.Marshal(save)
				if err != nil {
					t.Fatal(err)
				}
				run(current, "content", "save", "--file", write("manual-draft.json", string(raw)))
				statusArgs := []string{"content", "status", "--site-id", demoType.SiteID.String(), "--content-id", contentID.String()}
				before := run(current, statusArgs...)
				output, err := excerptUpgrade.execute(current, publishArgs...)
				if err == nil || receipt(output, "conflict", 0).Reason != "target was edited or the identity mapping changed since the previous import" ||
					!bytes.Equal(before, run(current, statusArgs...)) {
					t.Fatal("repeat import overwrote or failed to report the manual draft")
				}
				checkFeeds(authoredExcerpt, "")
			})
			return
		}
		t.Run("candidate_restores_original_subscription_ids", func(t *testing.T) {
			first := run(current, feedArgs...)
			if !bytes.Contains(first, []byte(`"matched_posts":1`)) || !bytes.Equal(first, run(current, feedArgs...)) {
				t.Fatal("applying the same feed capture twice changed the result")
			}
			call := releaseDesk(t, current, engine, credential, host, "", "--wordpress-feed-source", source)
			for _, test := range []struct{ target, id string }{
				{"/feed/", rssGUID}, {"/?feed=rss2", rssGUID}, {"/feed/atom/", atomID}, {"/?feed=atom", atomID}, {nativeFeed, nativeID},
			} {
				_, raw := call(http.MethodGet, "public.example", test.target, "", "", "", 200)
				if !bytes.Contains(raw, []byte(test.id)) || !bytes.Contains(raw, []byte("https://public.example"+dest)) ||
					(test.id == atomID && !bytes.Contains(raw, []byte(feedID))) ||
					(test.id != nativeID && bytes.Contains(raw, []byte(nativeID))) {
					t.Fatalf("lost subscription identity or current public link on %s", test.target)
				}
			}
		})
	}
}

func checkPreviousReleaseExcerptFeeds(t *testing.T, call func(string, string, string, string, string, string, int) (http.Header, []byte),
	path, nativeID, rssID, atomID, feedID, summary, body string) {
	t.Helper()
	link := "https://public.example" + path
	for _, check := range []struct {
		rss, atom, rssID, atomID, feedID string
	}{
		{"/_pressprout/uk/feed.rss", "/_pressprout/uk/feed.atom", nativeID, nativeID, ""},
		{"/feed/", "/feed/atom/", rssID, atomID, feedID},
		{"/?feed=rss2", "/?feed=atom", rssID, atomID, feedID},
	} {
		_, raw := call(http.MethodGet, "public.example", check.rss, "", "", "", http.StatusOK)
		var rss struct {
			Items []struct {
				GUID        string `xml:"guid"`
				Link        string `xml:"link"`
				Description string `xml:"description"`
				Content     string `xml:"http://purl.org/rss/1.0/modules/content/ encoded"`
			} `xml:"channel>item"`
		}
		rssBody := ""
		if body != "" {
			rssBody = "<p>" + body + "</p>"
		}
		if err := xml.Unmarshal(raw, &rss); err != nil {
			t.Fatalf("decode %s: %v", check.rss, err)
		}
		matches := 0
		for _, item := range rss.Items {
			if item.GUID == check.rssID {
				matches++
				if item.Link != link || html.UnescapeString(item.Description) != summary || item.Content != rssBody {
					t.Fatalf("%s lost the imported post's current link, excerpt or body: %+v", check.rss, item)
				}
			}
		}
		if matches != 1 {
			t.Fatalf("%s contains %d entries with GUID %s, want one", check.rss, matches, check.rssID)
		}
		_, raw = call(http.MethodGet, "public.example", check.atom, "", "", "", http.StatusOK)
		var atom struct {
			ID      string `xml:"id"`
			Entries []struct {
				ID   string `xml:"id"`
				Link struct {
					Href string `xml:"href,attr"`
				} `xml:"link"`
				Summary string `xml:"summary"`
				Content string `xml:"content"`
			} `xml:"entry"`
		}
		if err := xml.Unmarshal(raw, &atom); err != nil {
			t.Fatalf("decode %s: %v", check.atom, err)
		}
		if check.feedID != "" && atom.ID != check.feedID {
			t.Fatalf("%s changed its feed ID to %q, want %q", check.atom, atom.ID, check.feedID)
		}
		matches = 0
		for _, entry := range atom.Entries {
			if entry.ID == check.atomID {
				matches++
				if entry.Link.Href != link || entry.Summary != summary || entry.Content != body {
					t.Fatalf("%s lost the imported post's current link, excerpt or body: %+v", check.atom, entry)
				}
			}
		}
		if matches != 1 {
			t.Fatalf("%s contains %d entries with ID %s, want one", check.atom, matches, check.atomID)
		}
	}
}
