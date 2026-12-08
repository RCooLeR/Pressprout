package importer

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func discussionExport(items ...string) string {
	return `<rss xmlns:w="https://wordpress.org/export/1.2/" xmlns:foreign="urn:example"><channel>` +
		`<w:wxr_version>1.2</w:wxr_version>` + strings.Join(items, "") + `</channel></rss>`
}

func discussionItem(id int, xml string) string {
	return fmt.Sprintf(`<item><w:post_id>%d</w:post_id><w:post_type>custom</w:post_type>%s</item>`, id, xml)
}

func discussionEntry(id, parent int, approval, kind string) string {
	return fmt.Sprintf(`<w:comment><w:comment_id>%d</w:comment_id><w:comment_parent>%d</w:comment_parent>`+
		`<w:comment_approved>%s</w:comment_approved><w:comment_type>%s</w:comment_type>`+
		`<w:comment_date>2026-07-08 20:30:00</w:comment_date><w:comment_date_gmt>2026-07-08 17:30:00</w:comment_date_gmt>`+
		`<w:comment_author><![CDATA[Example Author]]></w:comment_author><w:comment_content><![CDATA[ Text <em>with markup</em> ]]></w:comment_content>`+
		`<w:comment_author_email>hidden@example.test</w:comment_author_email><w:comment_author_IP>192.0.2.3</w:comment_author_IP>`+
		`<w:comment_author_url>https://private.example.test</w:comment_author_url><w:comment_user_id>5</w:comment_user_id></w:comment>`, id, parent, approval, kind)
}

func TestReadWordPressDiscussion(t *testing.T) {
	input := discussionExport(
		discussionItem(10, `<w:comment_status>open</w:comment_status>`+
			discussionEntry(2, 1, "0", "")+discussionEntry(1, 0, "1", "comment")+
			discussionEntry(3, 0, "spam", "pingback")+discussionEntry(4, 0, "trash", "trackback")+
			discussionEntry(5, 0, "post-trashed", "comment")),
		discussionItem(11, `<w:comment_status>closed</w:comment_status>`), discussionItem(12, ""),
		discussionItem(13, discussionEntry(6, 0, "1", "comment")),
	)
	var articles []WordPressDiscussionArticle
	if err := ReadWordPressDiscussion(strings.NewReader(input), func(article WordPressDiscussionArticle) error {
		articles = append(articles, article)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(articles) != 3 || articles[0].PostID != 10 || articles[0].CommentStatus != "open" ||
		articles[1].PostID != 11 || articles[1].CommentStatus != "closed" || len(articles[1].Entries) != 0 ||
		articles[2].PostID != 13 || articles[2].CommentStatus != "" {
		t.Fatalf("unexpected articles: %+v", articles)
	}
	entries := articles[0].Entries
	if len(entries) != 5 {
		t.Fatalf("got %d entries, want 5", len(entries))
	}
	want := WordPressDiscussionEntry{
		ID: 2, ParentID: 1, Author: "Example Author", Body: " Text <em>with markup</em> ",
		Kind: "comment", Status: "pending", CreatedAt: time.Date(2026, 7, 8, 17, 30, 0, 0, time.UTC),
	}
	if entries[0] != want || entries[1].Status != "approved" ||
		entries[2].Kind != "pingback" || entries[2].Status != "spam" ||
		entries[3].Kind != "trackback" || entries[3].Status != "trash" || entries[4].Status != "post_trashed" {
		t.Fatalf("unexpected entries: %+v", entries)
	}
}

func TestReadWordPressDiscussionRejectsInvalidExport(t *testing.T) {
	valid := discussionEntry(1, 0, "1", "comment")
	for _, test := range []struct {
		name, code, field string
		items             []string
	}{
		{"duplicate comment", "duplicate_comment_id", "", []string{discussionItem(10, valid), discussionItem(11, valid)}},
		{"duplicate post", "duplicate_post_id", "", []string{discussionItem(10, valid), discussionItem(10, "")}},
		{"duplicate post field", "invalid_field", "post_id", []string{discussionItem(10, `<w:post_id>11</w:post_id>`)}},
		{"missing parent", "missing_parent", "", []string{discussionItem(10, discussionEntry(1, 2, "1", "comment"))}},
		{"different article", "parent_on_different_article", "", []string{discussionItem(10, discussionEntry(1, 2, "1", "comment")), discussionItem(11, discussionEntry(2, 0, "1", "comment"))}},
		{"cycle", "parent_cycle", "", []string{discussionItem(10, discussionEntry(1, 2, "1", "comment")+discussionEntry(2, 1, "1", "comment"))}},
		{"self parent", "parent_cycle", "", []string{discussionItem(10, discussionEntry(1, 1, "1", "comment"))}},
		{"unknown approval", "invalid_field", "comment_approved", []string{discussionItem(10, discussionEntry(1, 0, "private-value", "comment"))}},
		{"unknown kind", "invalid_field", "comment_type", []string{discussionItem(10, discussionEntry(1, 0, "1", "private-value"))}},
		{"unknown status", "invalid_field", "comment_status", []string{discussionItem(10, `<w:comment_status>private-value</w:comment_status>`)}},
		{"missing UTC date", "invalid_field", "comment_date_gmt", []string{discussionItem(10, strings.ReplaceAll(valid, "w:comment_date_gmt", "foreign:comment_date_gmt"))}},
		{"UTC date outside storage range", "invalid_field", "comment_date_gmt", []string{discussionItem(10, strings.Replace(valid, "2026-07-08 17:30:00", "0999-12-31 23:59:59", 1))}},
		{"author exceeds storage bytes", "invalid_field", "comment_author", []string{discussionItem(10, strings.Replace(valid, "Example Author", strings.Repeat("é", storage.MaxDiscussionAuthorBytes/2+1), 1))}},
		{"duplicate content", "invalid_field", "comment_content", []string{discussionItem(10, strings.Replace(valid, "</w:comment>", `<w:comment_content>private-value</w:comment_content></w:comment>`, 1))}},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := ReadWordPressDiscussion(strings.NewReader(discussionExport(test.items...)), nil)
			var issue *WordPressDiscussionError
			if !errors.As(err, &issue) || issue.Code != test.code || issue.Field != test.field {
				t.Fatalf("got %v, want %s for %s", err, test.code, test.field)
			}
			if strings.Contains(err.Error(), "private-value") {
				t.Fatalf("diagnostic exposed a source field value: %v", err)
			}
		})
	}
}

func TestWXRDiscussionThreadUsesSeparateCommentQuotas(t *testing.T) {
	const count = 1000
	body := strings.Repeat("x", 1200)
	var comments strings.Builder
	for id := 1; id <= count; id++ {
		comments.WriteString(strings.Replace(discussionEntry(id, id-1, "1", "comment"), " Text <em>with markup</em> ", body, 1))
	}
	input := discussionExport(discussionItem(10, `<w:comment_status>open</w:comment_status><title>Thread</title>`+comments.String()))
	if len(input) <= 1<<20 {
		t.Fatal("expected a discussion thread larger than one MiB")
	}
	info, err := Inspect(strings.NewReader(input), nil)
	if err != nil || info.Discussion == nil || info.Discussion.Comments != count || info.Unsupported["comments"] != count {
		t.Fatalf("unexpected inventory for a large thread: %v, %+v", err, info.Discussion)
	}
	var index wxrItemIndex
	if err := scanIndexedWXR(strings.NewReader(input), nil, nil, nil, &index); err != nil {
		t.Fatal(err)
	}
	item, err := index.read(strings.NewReader(input), 10)
	if err != nil || item.Title != "Thread" || item.Comments.total != count {
		t.Fatalf("indexed import lost article or counts: %v", err)
	}
	foreign := strings.NewReplacer("<w:comment>", "<z:comment>", "</w:comment>", "</z:comment>").Replace(input)
	if _, err := index.read(strings.NewReader(foreign), 10); err == nil {
		t.Fatal("indexed reread applied comment quotas to foreign elements")
	}
	if err := ReadWordPressDiscussion(strings.NewReader(input), func(article WordPressDiscussionArticle) error {
		if article.PostID != 10 || article.CommentStatus != "open" || len(article.Entries) != count ||
			article.Entries[count-1].ParentID != count-1 || article.Entries[count-1].Body != body {
			t.Fatal("detailed import lost the discussion thread")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestWXRDiscussionQuotasRejectOversizedFieldsAndForeignComments(t *testing.T) {
	valid := discussionEntry(1, 0, "1", "comment")
	oversized := strings.Repeat("x", maxItemBytes)
	bigComment := strings.Replace(valid, " Text <em>with markup</em> ", oversized, 1)
	half := `<title>` + oversized[:len(oversized)/2] + `</title>`
	for _, test := range []struct{ name, item string }{
		{"single comment", discussionItem(10, bigComment)},
		{"oversized closing comment tag", discussionItem(10, strings.Replace(valid, "</w:comment>", "</w:comment"+strings.Repeat(" ", maxItemBytes)+">", 1))},
		{"foreign namespace", discussionItem(10, strings.ReplaceAll(bigComment, "w:comment", "foreign:comment"))},
		{"nested comment", discussionItem(10, `<wrapper>`+bigComment+`</wrapper>`)},
		{"article fields around comments", discussionItem(10, half+valid+half)},
		{"item attributes", strings.Replace(discussionItem(10, valid), "<item>", `<item attr="`+oversized+`">`, 1)},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := discussionExport(test.item)
			if _, err := Inspect(strings.NewReader(input), nil); !errors.Is(err, errWXRSizeLimit) {
				t.Fatalf("ordinary inventory accepted oversized input: %v", err)
			}
			var issue *WordPressDiscussionError
			if err := ReadWordPressDiscussion(strings.NewReader(input), nil); !errors.As(err, &issue) || issue.Code != "size_limit" {
				t.Fatalf("detailed import accepted oversized input: %v", err)
			}
		})
	}
}
