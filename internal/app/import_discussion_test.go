package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Exercise ordinary CLI entry points. In particular, a valid first article
// followed by a broken reply in a second must leave the first one untouched.
func TestWordPressDiscussionCLIContract(t *testing.T) {
	ctx, db, _ := restoreDB(t, true)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	write := func(name, value string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		must(os.WriteFile(path, []byte(value), 0600))
		return path
	}
	const source = "discussion-trial"
	site, kind, actor := uuid.New(), uuid.New(), uuid.New()
	must(db.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Key: "notes", Namespace: "trial", Label: "Notes"}))
	base := []string{"pressprout", "--engine", os.Getenv("PRESSPROUT_TEST_ENGINE"), "--dsn-file", write("db", os.Getenv("PRESSPROUT_TEST_DSN")), "import", "wordpress"}
	run := func(wantErr error, args ...string) []byte {
		t.Helper()
		var out bytes.Buffer
		err := Run(ctx, append(append([]string{}, base...), args...), &out)
		if !errors.Is(err, wantErr) {
			t.Fatalf("%s: expected %v, got %v", args[0], wantErr, err)
		}
		return out.Bytes()
	}
	entry := func(id, parent int, status, kind, body string) string {
		return fmt.Sprintf(`<wp:comment><wp:comment_id>%d</wp:comment_id><wp:comment_parent>%d</wp:comment_parent>
			<wp:comment_author>Reader</wp:comment_author><wp:comment_author_email>private@example.invalid</wp:comment_author_email>
			<wp:comment_date_gmt>2018-03-04 12:00:00</wp:comment_date_gmt><wp:comment_approved>%s</wp:comment_approved>
			<wp:comment_type>%s</wp:comment_type><wp:comment_content>%s</wp:comment_content></wp:comment>`, id, parent, status, kind, body)
	}
	item := func(id int, status, comments string) string {
		return fmt.Sprintf(`<item><title>Note %d</title><wp:post_name>note-%d</wp:post_name><wp:post_type>post</wp:post_type>
			<wp:post_id>%d</wp:post_id><wp:status>draft</wp:status><wp:comment_status>%s</wp:comment_status>%s</item>`, id, id, id, status, comments)
	}
	export := func(items ...string) string {
		return `<rss xmlns:wp="http://wordpress.org/export/1.2/"><channel><wp:wxr_version>1.2</wp:wxr_version>` + strings.Join(items, "") + `</channel></rss>`
	}
	first := item(42, "open", entry(7, 6, "0", "comment", "Pending reply")+entry(6, 0, "1", "comment", "Original comment"))
	closed := item(73, "closed", entry(80, 0, "1", "pingback", "Imported pingback")+entry(81, 0, "1", "trackback", "Imported trackback"))
	file := write("discussion.xml", export(first, closed))
	mapping := write("mapping.json", fmt.Sprintf(`{"source_key":%q,"types":{"post":{"type_id":%q,"locale":"en"}}}`, source, kind))
	articles := func() importer.Report {
		t.Helper()
		var report importer.Report
		must(json.Unmarshal(run(nil, "apply", "--wxr", file, "--mapping", mapping, "--site-id", site.String(), "--actor-id", actor.String()), &report))
		return report
	}
	if report := articles(); report.Outcomes["created"] != 2 {
		t.Fatalf("article outcomes %v", report.Outcomes)
	}
	apply := func(file, key string, expected error) discussionReceipt {
		t.Helper()
		raw := run(expected, "discussion", "--wxr", file, "--apply", "--source-key", key, "--site-id", site.String())
		if bytes.Contains(raw, []byte("private@example")) || bytes.Contains(raw, []byte("Pending reply")) {
			t.Fatal("receipt contains source author details or body")
		}
		var receipt discussionReceipt
		must(json.Unmarshal(raw, &receipt))
		return receipt
	}
	var preview discussionReceipt
	must(json.Unmarshal(run(nil, "discussion", "--wxr", file), &preview))
	if preview.Comments != 4 || preview.Open != 1 || preview.Closed != 1 || preview.AppliedArticles != 0 {
		t.Fatalf("unexpected offline preview %+v", preview)
	}
	contentID := storage.WordPressContentID(site, source, 42)
	query := storage.DiscussionQuery{SiteID: site, ContentID: contentID}
	broken := write("broken.xml", export(first, item(73, "closed", entry(81, 900, "1", "comment", "Missing parent"))))
	var out bytes.Buffer
	err := Run(ctx, append(base, "discussion", "--wxr", broken, "--apply", "--source-key", source, "--site-id", site.String()), &out)
	var issue *importer.WordPressDiscussionError
	if !errors.As(err, &issue) || issue.Code != "missing_parent" || out.Len() != 0 {
		t.Fatalf("invalid WXR preflight %v, receipt bytes %d", err, out.Len())
	}
	page, err := db.ListDiscussion(ctx, query)
	must(err)
	open, err := db.DiscussionOpen(ctx, site, contentID)
	must(err)
	if len(page.Comments) != 0 || open {
		t.Fatal("later invalid article left earlier comments or policy committed")
	}
	if missing := apply(file, "different-source", importer.ErrUnreconciled); missing.UnmappedArticles != 2 || missing.UnmappedComments != 4 {
		t.Fatalf("incorrect missing article receipt %+v", missing)
	}
	created := apply(file, source, nil)
	if created.Created != 4 || created.AppliedArticles != 2 {
		t.Fatalf("first import %+v", created)
	}
	query.Status = storage.DiscussionPending
	page, err = db.ListDiscussion(ctx, query)
	must(err)
	if len(page.Comments) != 1 || page.Comments[0].ParentID == uuid.Nil {
		t.Fatal("forward reply lost its parent or moderation state")
	}
	reply := page.Comments[0]
	if report := articles(); report.Outcomes["unchanged"] != 2 {
		t.Fatalf("discussion changed article checkpoints: %v", report.Outcomes)
	}
	replay := func() {
		if receipt := apply(file, source, nil); receipt.Unchanged != 4 || receipt.Created+receipt.Updated != 0 {
			t.Fatalf("unchanged replay %+v", receipt)
		}
	}
	changed := func() {
		path := write("changed.xml", export(strings.Replace(first, "Pending reply", "Changed source reply", 1), closed))
		if receipt := apply(path, source, nil); receipt.Preserved != 1 || receipt.Unchanged != 3 {
			t.Fatalf("moderation overwritten on changed source: %+v", receipt)
		}
	}
	verifyPublishedDiscussion(t, ctx, db, site, contentID, actor, storage.WordPressContentID(site, source, 73), reply, replay, changed)
}

// Readers and moderators use independent database connections. Warm article
// responses must lose their discussion link as soon as the last approved
// comment in a closed discussion is hidden.
func verifyPublishedDiscussion(t *testing.T, ctx context.Context, writer *storage.Store, site, id, actor, held uuid.UUID,
	reply storage.DiscussionComment, replay, changed func()) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	other, err := storage.Open(ctx, storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN"))
	must(err)
	t.Cleanup(func() { _ = other.Close() })
	const origin, path = "https://discussion-reading.example", "/en/discussion-note"
	host := plainSite(t, writer, site)
	handler, err := siteHandler(ctx, site, host, other, siteConfig{public: origin, themesDir: t.TempDir()})
	must(err)
	url := "/_pressprout/discussion/" + id.String()
	read := func(target string, want int, etag string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, origin+target, nil).WithContext(ctx)
		if etag != "" {
			r.Header.Set("If-None-Match", etag)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("read %s: expected %d, got %d", target, want, w.Code)
		}
		return w
	}
	feed := func() string {
		t.Helper()
		response := read("/_pressprout/discussion/feed.rss", http.StatusOK, "")
		if !strings.HasPrefix(response.Header().Get("Content-Type"), "application/rss+xml") {
			t.Fatal("aggregate discussion feed did not return RSS")
		}
		return response.Body.String()
	}
	set := func(commentID uuid.UUID, version int64, decision storage.DiscussionStatus) {
		t.Helper()
		_, err := writer.ModerateDiscussion(ctx, storage.DiscussionModeration{SiteID: site, ContentID: id, ActorID: actor, ID: commentID, ExpectedVersion: version, Status: decision})
		must(err)
	}
	replyPath := url + "/comments/" + reply.ID.String()
	read(url, http.StatusNotFound, "")
	if draftFeed := feed(); strings.Contains(draftFeed, "Original comment") || strings.Contains(draftFeed, "Imported pingback") ||
		strings.Contains(draftFeed, "Imported trackback") {
		t.Fatal("aggregate feed exposed approved comments on draft articles")
	}
	status, err := writer.ContentStatus(ctx, site, id)
	must(err)
	_, err = writer.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{
		SiteID: site, ContentID: id, ActorID: actor, ExpectedVersion: status.Version,
	}, Revision: status.DraftRevision, HostID: host, Path: path, Visibility: "public"})
	must(err)
	before := feed()
	if !strings.Contains(before, "Original comment") || strings.Contains(before, "Pending reply") || strings.Contains(before, reply.ID.String()) ||
		strings.Contains(before, "Imported pingback") || strings.Contains(before, "Imported trackback") || strings.Contains(before, "private@example.invalid") {
		t.Fatal("aggregate feed did not isolate approved public WXR comments")
	}
	read(replyPath, http.StatusNotFound, "")
	replay()
	if feed() != before {
		t.Fatal("an unchanged WXR replay changed the aggregate feed")
	}
	read(replyPath, http.StatusNotFound, "")
	set(reply.ID, reply.Version, storage.DiscussionApproved)
	approved := feed()
	if !strings.Contains(approved, "Pending reply") || !strings.Contains(approved, origin+replyPath) {
		t.Fatal("aggregate feed missed the newly approved WXR reply or its permalink")
	}
	read(replyPath, http.StatusOK, "")
	changed()
	if feed() != approved || !strings.Contains(read(replyPath, http.StatusOK, "").Body.String(), "Pending reply") {
		t.Fatal("changed WXR replay changed the moderated reply in the feed or at its permalink")
	}
	heldStatus, err := writer.ContentStatus(ctx, site, held)
	must(err)
	heldPublication := storage.PublicationChange{SiteID: site, ContentID: held, ActorID: actor, ExpectedVersion: heldStatus.Version}
	_, err = writer.Publish(ctx, storage.PublishInput{PublicationChange: heldPublication,
		Revision: heldStatus.DraftRevision, HostID: host, Path: "/en/restored-linkbacks", Visibility: "public"})
	must(err)
	if public := feed(); !strings.Contains(public, "Imported pingback") || !strings.Contains(public, "Imported trackback") {
		t.Fatal("aggregate feed missed approved public WXR pingbacks or trackbacks")
	}
	heldPublication.ExpectedVersion++
	must(writer.Unpublish(ctx, heldPublication))
	if feed() != approved {
		t.Fatal("unpublishing the WXR article left its pingbacks or trackbacks in the feed")
	}
	// Closed threads keep their approved history. Changing the policy also
	// exercises replay with an empty comment set.
	_, err = writer.ImportDiscussion(ctx, storage.DiscussionSnapshot{
		SiteID: site, SourceKey: "discussion-trial", ExternalID: 42, CommentStatus: "closed",
	})
	must(err)
	for _, scope := range [][2]uuid.UUID{{uuid.New(), host}, {site, uuid.New()}} {
		if _, err := other.ReadPublicDiscussion(ctx, scope[0], scope[1], id, nil, 20); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("foreign discussion returned %v", err)
		}
	}
	first, err := other.ReadPublicDiscussion(ctx, site, host, id, nil, 1)
	must(err)
	if first.Open || first.Next == nil || len(first.Comments) != 1 {
		t.Fatal("expected a cursor from the closed, two-comment thread")
	}
	second, err := other.ReadPublicDiscussion(ctx, site, host, id, first.Next, 1)
	must(err)
	if len(second.Comments) != 1 || second.Next != nil || second.Comments[0].ID == first.Comments[0].ID {
		t.Fatal("continued discussion repeated or lost a comment with an equal timestamp")
	}
	full := read(url, http.StatusOK, "")
	if !strings.Contains(full.Body.String(), "Pending reply") || !strings.Contains(full.Body.String(), "Original comment") ||
		!strings.Contains(full.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("approved discussion body or private-cache policy missing")
	}
	article := read(path, http.StatusOK, "")
	tag := article.Header().Get("ETag")
	if tag == "" || !strings.Contains(article.Body.String(), url) {
		t.Fatal("published article omitted its discussion URL or ETag")
	}
	read(path, http.StatusNotModified, tag)
	set(reply.ParentID, 1, storage.DiscussionTrash)
	visible, err := other.ReadPublicDiscussion(ctx, site, host, id, nil, 20)
	must(err)
	if len(visible.Comments) != 1 || visible.Comments[0].ParentID != uuid.Nil || visible.Comments[0].ParentAuthor != "" {
		t.Fatal("approved reply exposed its hidden parent")
	}
	remainder := read(url, http.StatusOK, "")
	if strings.Contains(remainder.Body.String(), "Original comment") || strings.Contains(remainder.Body.String(), reply.ParentID.String()) {
		t.Fatal("hidden parent escaped through the public presentation")
	}
	set(reply.ID, reply.Version+1, storage.DiscussionSpam)
	read(url, http.StatusNotFound, "")
	read(replyPath, http.StatusNotFound, "")
	if hidden := feed(); strings.Contains(hidden, reply.ID.String()) || strings.Contains(hidden, reply.ParentID.String()) {
		t.Fatal("aggregate feed exposed hidden WXR comments")
	}
	without := read(path, http.StatusOK, tag)
	if strings.Contains(without.Body.String(), url) || without.Header().Get("ETag") == tag {
		t.Fatal("article retained a cached link to its hidden discussion")
	}
	_, err = writer.ImportDiscussion(ctx, storage.DiscussionSnapshot{SiteID: site, SourceKey: "discussion-trial", ExternalID: 42, CommentStatus: "open"})
	must(err)
	read(url, http.StatusOK, "")
	status, err = writer.ContentStatus(ctx, site, id)
	must(err)
	must(writer.Unpublish(ctx, storage.PublicationChange{SiteID: site, ContentID: id, ActorID: actor, ExpectedVersion: status.Version}))
	read(url, http.StatusNotFound, "")
	// Bound the rendered and editorial response sizes even when all 20 row
	// slots could be filled with heavily escapable but valid source text.
	longThread := storage.DiscussionSnapshot{SiteID: site, SourceKey: "discussion-trial", ExternalID: 42}
	for sourceID := int64(100); sourceID < 104; sourceID++ {
		longThread.Comments = append(longThread.Comments, storage.DiscussionSourceComment{
			ExternalID: sourceID, AuthorName: "Reader", Body: strings.Repeat("&", 300<<10), CreatedAt: reply.CreatedAt,
			Status: storage.DiscussionApproved, Kind: storage.DiscussionCommentKind,
		})
	}
	_, err = writer.ImportDiscussion(ctx, longThread)
	must(err)
	status, err = writer.ContentStatus(ctx, site, id)
	must(err)
	_, err = writer.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{
		SiteID: site, ContentID: id, ActorID: actor, ExpectedVersion: status.Version,
	}, Revision: status.DraftRevision, HostID: host, Path: path, Visibility: "public"})
	must(err)
	longFirst, err := other.ReadPublicDiscussion(ctx, site, host, id, nil, 20)
	must(err)
	if len(longFirst.Comments) != 3 || longFirst.Next == nil {
		t.Fatal("public discussion did not paginate by response size")
	}
	longLast, err := other.ReadPublicDiscussion(ctx, site, host, id, longFirst.Next, 20)
	must(err)
	if len(longLast.Comments) != 1 || longLast.Next != nil {
		t.Fatal("public discussion lost its last long comment")
	}
	editorPage, err := writer.ListDiscussion(ctx, storage.DiscussionQuery{SiteID: site, ContentID: id, Status: storage.DiscussionApproved, Limit: 20})
	must(err)
	if len(editorPage.Comments) != 3 || editorPage.Next == nil || *editorPage.Next != *longFirst.Next {
		t.Fatal("editorial pagination lost the response-size boundary")
	}
	escaped := read(url, http.StatusOK, "")
	if !bytes.Contains(escaped.Body.Bytes(), []byte("&amp;&amp;")) {
		t.Fatal("public theme failed to escape long native comments")
	}
}
