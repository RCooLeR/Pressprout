package importer

import (
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func feedTestWXR(items ...string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0" xmlns:wp="https://wordpress.org/export/1.2/"><channel><wp:wxr_version>1.2</wp:wxr_version>` +
		strings.Join(items, "") + "</channel></rss>"
}

func feedTestWXRPost(id, link, kind, status, password string) string {
	return "<item><title>Same title</title><link>" + link + "</link><guid>Wrong identity</guid><wp:post_id>" + id +
		"</wp:post_id><wp:post_type>" + kind + "</wp:post_type><wp:status>" + status +
		"</wp:status><wp:post_password>" + password + "</wp:post_password></item>"
}

func feedTestRSS(items ...string) string {
	return `<rss version="2.0"><channel>` + strings.Join(items, "") + "</channel></rss>"
}

func feedTestRSSItem(link, id, attributes string) string {
	return "<item><title>Same title</title><link>" + link + "</link><guid" + attributes + ">" + id + "</guid></item>"
}

func feedTestAtom(items ...string) string {
	return `<feed xmlns="http://www.w3.org/2005/Atom"><id>https://Origin.test/Feed/Atom</id>` +
		strings.Join(items, "") + "</feed>"
}

func feedTestAtomEntry(link, id string) string {
	return `<entry><link rel="replies" href="https://origin.test/comments"/><link rel="alternate" type="text/html" href="` + link +
		`" /><id>` + id + "</id></entry>"
}

func TestReadWordPressFeedsJoinsPermalinksAndKeepsIdentities(t *testing.T) {
	plain := "https://origin.test/?p=41&amp;lang=en"
	protected := "https://origin.test/protected/"
	wxr := feedTestWXR(
		feedTestWXRPost("99", protected, "post", "publish", "<![CDATA[password]]>"),
		feedTestWXRPost("41", plain, "post", "publish", ""),
		feedTestWXRPost("410", "https://origin.test/other", "page", "publish", ""),
		feedTestWXRPost("42", "https://origin.test/Caf%c3%a9/%7e?one=1&#038;two=2", "post", "publish", ""),
	)
	rss := feedTestRSS(
		feedTestRSSItem(plain, "https://origin.test/Original-41", ""),
		feedTestRSSItem(protected, "https://origin.test/Original-99", ` isPermaLink="true"`),
		feedTestRSSItem("https://origin.test/Caf%C3%A9/~?one=1&amp;two=2", "<![CDATA[RSS-42&Label]]>", ` isPermaLink="false"`),
	)
	atom := feedTestAtom(
		feedTestAtomEntry("https://ORIGIN.test/Café/~?one=1&amp;two=2", "tag:wp.example,2026:ITEM-42"),
		feedTestAtomEntry(plain, "https://origin.test/Atom-ID?x=UPPER&amp;y=%7e"),
		feedTestAtomEntry(protected, "https://origin.test/Atom-99"),
	)
	feedID, items, receipt, err := ReadWordPressFeeds(t.Context(), strings.NewReader(wxr), strings.NewReader(rss), strings.NewReader(atom))
	if err != nil {
		t.Fatal(err)
	}
	if feedID != "https://Origin.test/Feed/Atom" || receipt != (WordPressFeedReceipt{RSSEntries: 3, AtomEntries: 3, MatchedPosts: 2, SkippedProtected: 1}) {
		t.Fatalf("feed ID = %q, receipt = %+v", feedID, receipt)
	}
	wantFirst := storage.WordPressFeedIdentity{ExternalID: 41, RSSGUID: "https://origin.test/Original-41", RSSPermalink: true, AtomID: "https://origin.test/Atom-ID?x=UPPER&y=%7e"}
	wantSecond := storage.WordPressFeedIdentity{ExternalID: 42, RSSGUID: "RSS-42&Label", RSSPermalink: false, AtomID: "tag:wp.example,2026:ITEM-42"}
	if len(items) != 2 || items[0] != wantFirst || items[1] != wantSecond {
		t.Fatalf("items = %#v", items)
	}
}

func TestReadWordPressFeedsRejectsUnsafeReconciliation(t *testing.T) {
	link := "https://origin.test/published"
	other := "https://origin.test/other"
	post := feedTestWXRPost("10", link, "post", "publish", "")
	rssItem := feedTestRSSItem(link, "https://id.test/RSS", "")
	atomEntry := feedTestAtomEntry(link, "https://id.test/Atom")
	for _, test := range []struct {
		name, wxr, rss, atom, reason string
	}{
		{"different captures", feedTestWXR(post), feedTestRSS(rssItem), feedTestAtom(), "same post permalink set"},
		{"different same-sized captures", feedTestWXR(post), feedTestRSS(rssItem), feedTestAtom(feedTestAtomEntry(other, "urn:source:another")), "missing from the Atom"},
		{"unmatched", feedTestWXR(feedTestWXRPost("10", other, "post", "publish", "")), feedTestRSS(rssItem), feedTestAtom(atomEntry), "no matching WXR"},
		{"ambiguous", feedTestWXR(post, feedTestWXRPost("11", link, "page", "publish", "")), feedTestRSS(rssItem), feedTestAtom(atomEntry), "matches WXR post IDs"},
		{"private", feedTestWXR(feedTestWXRPost("10", link, "post", "private", "")), feedTestRSS(rssItem), feedTestAtom(atomEntry), "outside the published Post feed"},
		{"page", feedTestWXR(feedTestWXRPost("10", link, "page", "publish", "")), feedTestRSS(rssItem), feedTestAtom(atomEntry), "outside the published Post feed"},
		{"duplicate WXR post ID", feedTestWXR(post, feedTestWXRPost("10", other, "post", "publish", "")), feedTestRSS(rssItem), feedTestAtom(atomEntry), "repeated WXR post ID"},
		{"duplicate WXR password", feedTestWXR(strings.Replace(post, "</item>", "<wp:post_password>password</wp:post_password></item>", 1)), feedTestRSS(rssItem), feedTestAtom(atomEntry), "repeated XML field"},
		{"WXR as RSS", feedTestWXR(post), feedTestWXR(post), feedTestAtom(atomEntry), "captured RSS feed"},
		{"duplicate RSS GUID", feedTestWXR(post), feedTestRSS(rssItem, feedTestRSSItem(other, "https://id.test/RSS", "")), feedTestAtom(atomEntry), "repeated entry identity"},
		{"invalid RSS flag", feedTestWXR(post), feedTestRSS(feedTestRSSItem(link, "opaque", ` isPermaLink="TRUE"`)), feedTestAtom(atomEntry), "invalid RSS isPermaLink"},
		{"duplicate RSS flag", feedTestWXR(post), feedTestRSS(feedTestRSSItem(link, "opaque", ` isPermaLink="true" isPermaLink="false"`)), feedTestAtom(atomEntry), "malformed XML"},
		{"RSS field markup", feedTestWXR(post), feedTestRSS(feedTestRSSItem(link, "<inner/>", "")), feedTestAtom(atomEntry), "malformed XML"},
		{"repeated Atom alternate", feedTestWXR(post), feedTestRSS(rssItem), feedTestAtom(strings.Replace(atomEntry, "</entry>", `<link href="`+link+`"/></entry>`, 1)), "repeated alternate Atom link"},
		{"repeated Atom feed ID", feedTestWXR(post), feedTestRSS(rssItem), feedTestAtom(atomEntry, "<id>urn:source:another</id>"), "repeated XML field"},
		{"feed and entry share an Atom ID", feedTestWXR(post), feedTestRSS(rssItem), feedTestAtom(feedTestAtomEntry(link, "https://Origin.test/Feed/Atom")), "feed and entry share an ID"},
		{"repeated Atom entry ID", feedTestWXR(post), feedTestRSS(rssItem), feedTestAtom(atomEntry, feedTestAtomEntry(other, "https://id.test/Atom")), "repeated entry identity"},
		{"repeated Atom permalink", feedTestWXR(post), feedTestRSS(rssItem), feedTestAtom(atomEntry, feedTestAtomEntry("https://origin.test/%70ublished", "urn:source:another")), "repeated post permalink"},
		{"relative link", feedTestWXR(post), feedTestRSS(rssItem), feedTestAtom(feedTestAtomEntry("/published", "urn:source:another")), "absolute HTTP(S) post permalink"},
		{"trailing text", feedTestWXR(post), feedTestRSS(rssItem), feedTestAtom(atomEntry) + "trailing", "malformed XML"},
		{"trailing root", feedTestWXR(post), feedTestRSS(rssItem) + "<unexpected/>", feedTestAtom(atomEntry), "malformed XML"},
		{"forbidden directive", feedTestWXR(post), feedTestRSS(rssItem), `<!DOCTYPE feed SYSTEM "https://origin.test/dtd">` + feedTestAtom(atomEntry), "malformed XML"},
		{"undeclared namespace", feedTestWXR(post), feedTestRSS(rssItem), feedTestAtom(atomEntry, "<x:extension/>"), "malformed XML"},
		{"overdeep ignored subtree", feedTestWXR(post), feedTestRSS(rssItem), feedTestAtom(atomEntry, strings.Repeat("<x>", 64)+strings.Repeat("</x>", 64)), "exceeds import limits"},
	} {
		t.Run(test.name, func(t *testing.T) {
			feedID, items, _, err := ReadWordPressFeeds(t.Context(), strings.NewReader(test.wxr), strings.NewReader(test.rss), strings.NewReader(test.atom))
			if err == nil || !strings.Contains(err.Error(), test.reason) || feedID != "" || items != nil {
				t.Fatalf("expected %q and no import data, got ID %q, data %v, error %v", test.reason, feedID, items, err)
			}
		})
	}
}

func TestWordPressFeedPermalinksRetainMeaningfulDifferences(t *testing.T) {
	for _, links := range [][2]string{
		{"https://origin.test/published/a", "https://origin.test/published%2Fa"},
		{"https://origin.test/published", "https://origin.test/Published"},
		{"https://origin.test/published", "https://origin.test/published/"},
		{"https://origin.test/published?a=1&b=2", "https://origin.test/published?b=2&a=1"},
		{"https://origin.test/published?a=1&b=2", "https://origin.test/published?a=1%26b=2"},
		{"https://origin.test/published?a=a+b", "https://origin.test/published?a=a%2Bb"},
		{"http://origin.test/published", "https://origin.test/published"},
	} {
		left, leftErr := feedPermalinkKey(links[0])
		right, rightErr := feedPermalinkKey(links[1])
		if leftErr != nil || rightErr != nil || left == right {
			t.Errorf("expected distinct valid permalinks for %q: %q, %q, %v, %v", links, left, right, leftErr, rightErr)
		}
	}
}
