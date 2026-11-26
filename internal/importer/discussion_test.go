package importer

import (
	"bytes"
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestWordPressDiscussionInventory(t *testing.T) {
	const source = `<rss xmlns:wp="https://wordpress.org/export/1.2/" xmlns:legacy="http://wordpress.org/export/1.2/" xmlns:foreign="urn:untrusted"><channel>
	<wp:wxr_version>1.2</wp:wxr_version>
	<item><wp:post_id>1</wp:post_id><wp:post_type>post</wp:post_type><wp:status>publish</wp:status><wp:comment_status>open</wp:comment_status>
		<wp:comment><wp:comment_approved>1</wp:comment_approved><wp:comment_type>comment</wp:comment_type><legacy:comment_parent>0</legacy:comment_parent><wp:comment_content>private-discussion-text</wp:comment_content><wp:comment_author_email>private-author@example.invalid</wp:comment_author_email><wp:commentmeta><wp:meta_key>private-metafield</wp:meta_key></wp:commentmeta></wp:comment>
		<legacy:comment><wp:comment_approved>0</wp:comment_approved><wp:comment_type><![CDATA[]]></wp:comment_type><wp:comment_parent>15</wp:comment_parent></legacy:comment>
		<wp:comment><wp:comment_approved>trash</wp:comment_approved><wp:comment_type>pingback</wp:comment_type><wp:comment_parent>15</wp:comment_parent><wp:comment_id>15</wp:comment_id></wp:comment>
		<wp:comment><wp:comment_approved>spam</wp:comment_approved><wp:comment_type>trackback</wp:comment_type><wp:comment_parent>-1</wp:comment_parent></wp:comment>
		<wp:comment><wp:comment_approved>post-trashed</wp:comment_approved><wp:comment_type>private-custom-type</wp:comment_type></wp:comment>
		<wp:comment><wp:comment_approved>private-custom-approval</wp:comment_approved><wp:comment_parent>16</wp:comment_parent></wp:comment>
		<wp:comment><foreign:comment_approved>1</foreign:comment_approved><foreign:comment_type>pingback</foreign:comment_type><foreign:comment_parent>0</foreign:comment_parent></wp:comment>
		<wp:comment><wp:comment_approved>1</wp:comment_approved><wp:comment_approved>1</wp:comment_approved><wp:comment_type>comment<foreign:nested/></wp:comment_type><wp:comment_parent>0</wp:comment_parent><wp:comment_parent>0</wp:comment_parent></wp:comment>
		<wp:comment><wp:comment_approved><foreign:nested>1</foreign:nested></wp:comment_approved><wp:comment_type>trackback</wp:comment_type><wp:comment_type>trackback</wp:comment_type><wp:comment_parent>9223372036854775808</wp:comment_parent></wp:comment>
		<foreign:comment><wp:comment_approved>1</wp:comment_approved></foreign:comment>
	</item>
	<item><wp:post_id>2</wp:post_id><wp:post_type>page</wp:post_type><wp:comment_status>closed</wp:comment_status></item>
	<item><wp:post_id>3</wp:post_id><wp:post_type>attachment</wp:post_type><wp:comment_status>open</wp:comment_status><wp:comment_status>open</wp:comment_status></item>
	<item><wp:post_id>4</wp:post_id><wp:post_type>post</wp:post_type><foreign:comment_status>open</foreign:comment_status></item>
	<item><wp:post_id>5</wp:post_id><wp:post_type>post</wp:post_type><wp:comment_status>private-custom-status</wp:comment_status></item>
	</channel></rss>`
	report, err := Inspect(strings.NewReader(source), nil)
	if err != nil {
		t.Fatal(err)
	}
	discussion := report.Discussion
	if discussion == nil || discussion.Comments != 9 || discussion.ItemsWithComments != 1 || report.Unsupported["comments"] != 9 ||
		!maps.Equal(discussion.Approval, map[string]int{"approved": 1, "pending": 1, "trash": 1, "spam": 1, "post_trashed": 1, "ambiguous": 4}) ||
		!maps.Equal(discussion.Types, map[string]int{"comment": 3, "pingback": 1, "trackback": 1, "other": 4}) ||
		!maps.Equal(discussion.Parents, map[string]int{"root": 1, "reply": 2, "invalid": 6}) ||
		!maps.Equal(discussion.CommentStatus, map[string]int{"open": 1, "closed": 1, "unrecognized": 2, "unspecified": 1}) {
		t.Fatalf("unexpected discussion inventory: %+v", discussion)
	}
	encoded, err := json.Marshal(report)
	if err != nil || bytes.Contains(encoded, []byte("private-")) {
		t.Fatal("inventory retained private discussion data")
	}
}

func TestWordPressDiscussionLargeItem(t *testing.T) {
	const count = 3_000
	record := `<wp:comment><wp:comment_approved>1</wp:comment_approved><wp:comment_parent>0</wp:comment_parent></wp:comment>`
	largeScalar := `<wp:comment><wp:comment_type>` + strings.Repeat("x", 4_096) + `</wp:comment_type></wp:comment>`
	export := offlineWXR(offlineItem(1, "post", strings.Repeat(record, count)+largeScalar))
	report, err := Inspect(strings.NewReader(export), nil)
	if err != nil {
		t.Fatal(err)
	}
	discussion := report.Discussion
	if discussion == nil || discussion.Comments != count+1 || discussion.Approval["approved"] != count ||
		discussion.Types["other"] != 1 || discussion.Parents["root"] != count || discussion.Parents["invalid"] != 1 {
		t.Fatalf("unexpected large discussion inventory: %+v", discussion)
	}
}

func TestWordPressDiscussionDoesNotChangeArticleReplay(t *testing.T) {
	wxr, acf, mapping := fixture(t)
	target := newFakeTarget(mapping)
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New(), HostID: uuid.New()}
	apply := func(source []byte) Report {
		t.Helper()
		report, err := Apply(t.Context(), target, bytes.NewReader(source), bytes.NewReader(acf), mapping, opts)
		if err != nil {
			t.Fatal(err)
		}
		return report
	}
	first := apply(wxr)
	prior := target.items[100].Fingerprint
	edit := bytes.Replace(wxr, []byte("</wp:comment>"), []byte("<wp:comment_approved>1</wp:comment_approved></wp:comment><wp:comment/>"), 1)
	replayed := apply(edit)
	if first.FileSHA256 == replayed.FileSHA256 || replayed.Outcomes["unchanged"] != 3 || target.items[100].Fingerprint != prior ||
		replayed.Inventory.Discussion.Approval["approved"] != 1 || replayed.Inventory.Unsupported["comments"] != 2 {
		t.Fatal("discussion-only source changes were lost from the inventory or changed article replay")
	}
}
