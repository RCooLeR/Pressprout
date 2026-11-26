package app

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/storage"
)

func seedPreviousReleasePostsPage(t *testing.T, db *sql.DB, previous string, engine storage.Engine, credential string,
	actor, host, ukrainianHome uuid.UUID, operatorSession string, from int64, run func(string, ...string) []byte) func(string) {
	t.Helper()
	const route, publicPath = "/api/v1/site/reading", "/uk/posts"
	hasPostsPage := from == 167
	work := t.TempDir()
	write := func(name string, input any) string {
		t.Helper()
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(work, name)
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	pageType, postsPage := uuid.New(), uuid.New()
	postType := uuid.New()
	run(previous, "migrate", "--type-file", write("page-type.json", storage.TypeDefinition{
		SiteID: demoType.SiteID, TypeID: pageType, Namespace: "core", Key: "page", Label: "Pages",
	}))
	run(previous, "content", "create", "--file", write("posts-draft.json", storage.CreateDraftInput{
		SiteID: demoType.SiteID, TypeID: pageType, ContentID: postsPage, OwnerID: actor, EditorID: actor,
		Locale: "uk", Slug: "posts", Title: "Сторінка дописів", Body: json.RawMessage(`[]`),
	}))
	run(previous, "content", "publish", "--file", write("posts-publication.json", storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: demoType.SiteID, ContentID: postsPage, ActorID: actor, ExpectedVersion: 1},
		HostID:            host, Revision: 1, Path: publicPath, Visibility: "public",
	}))
	const postTitle, postPath = "Retained index fixture post", "/uk/index-fixture-post"
	const postLead = "Retained syndication fixture body"
	const postTail = "Unique retained full-content ending"
	postText := postLead
	if hasPostsPage {
		postText += strings.Repeat(" Read a longer passage from the retained published article.", 12) + " " + postTail
	}
	const olderTitle = "Older syndication fixture post"
	run(previous, "migrate", "--type-file", write("post-type.json", storage.TypeDefinition{
		SiteID: demoType.SiteID, TypeID: postType, Namespace: "core", Key: "post", Label: "Posts",
	}))
	publishPost := func(post uuid.UUID, title, slug, path, text string) {
		t.Helper()
		run(previous, "content", "create", "--file", write(slug+"-draft.json", storage.CreateDraftInput{
			SiteID: demoType.SiteID, TypeID: postType, ContentID: post, OwnerID: actor, EditorID: actor,
			Locale: "uk", Slug: slug, Title: title,
			Body: json.RawMessage(`[{"type":"paragraph","text":"` + text + `"}]`),
		}))
		run(previous, "content", "publish", "--file", write(slug+"-publication.json", storage.PublishInput{
			PublicationChange: storage.PublicationChange{SiteID: demoType.SiteID, ContentID: post, ActorID: actor, ExpectedVersion: 1},
			HostID:            host, Revision: 1, Path: path, Visibility: "public",
		}))
	}
	older, latest := uuid.New(), uuid.New()
	if hasPostsPage {
		publishPost(older, olderTitle, "older-feed-post", "/uk/older-feed-post", "Older fixture body")
	}
	publishPost(latest, postTitle, "index-fixture-post", postPath, postText)
	if hasPostsPage {
		pinFixtureFeedOrder(t, db, engine, older, latest)
	}
	locales := `[{"locale":"en"},{"locale":"uk","content_id":"` + ukrainianHome.String() + `"}]`
	oldInput := `{"default_locale":"uk","locales":` + locales + `}`
	selected := `{"default_locale":"uk","posts_per_page":8,"locales":[{"locale":"en"},{"locale":"uk","content_id":"` +
		ukrainianHome.String() + `","posts_page_id":"` + postsPage.String() + `"}]}`
	if hasPostsPage {
		oldInput = selected
	}
	if !t.Run("prior_configures_multilingual_reading", func(t *testing.T) {
		call := releaseDesk(t, previous, engine, credential, host, operatorSession)
		header, body := call(http.MethodPut, "desk.example", route, oldInput, `"0"`, "", http.StatusOK)
		if header.Get("ETag") != `"1"` || bytes.Contains(body, []byte("posts_per_page")) != hasPostsPage ||
			bytes.Contains(body, []byte("posts_page_id")) != hasPostsPage || bytes.Contains(body, []byte("feed_items")) ||
			bytes.Contains(body, []byte("feed_content")) {
			t.Fatal("retained release did not save the old settings shape")
		}
		if hasPostsPage {
			checkPackagedPostFeeds(t, call, postTitle, postPath, postText, postTail, olderTitle, false)
		}
	}) {
		t.FailNow()
	}
	return func(current string) {
		if !t.Run("candidate_migrates_reading_and_merges_old_requests", func(t *testing.T) {
			call := releaseDesk(t, current, engine, credential, host, operatorSession)
			check := func(raw []byte, version int64, size int, assigned bool, fallback string) {
				t.Helper()
				var settings storage.ReadingSettings
				if err := json.Unmarshal(raw, &settings); err != nil || settings.Version != version ||
					settings.DefaultLocale != fallback || settings.PostsPerPage != size || len(settings.Locales) != 2 {
					t.Fatal("reading settings did not retain the expected locale, version and page size")
				}
				en, uk := settings.Locales[0], settings.Locales[1]
				if en.Locale != "en" || en.ContentID != nil || en.PostsPageID != nil || uk.Locale != "uk" ||
					uk.ContentID == nil || *uk.ContentID != ukrainianHome || (uk.PostsPageID != nil) != assigned ||
					assigned && *uk.PostsPageID != postsPage {
					t.Fatal("locale settings did not retain the expected homepage and posts page")
				}
			}
			header, raw := call(http.MethodGet, "desk.example", route, "", "", "", http.StatusOK)
			if header.Get("ETag") != `"1"` {
				t.Fatal("migration advanced the reading settings version")
			}
			if hasPostsPage {
				check(raw, 1, 8, true, "uk")
				checkFeedSettings(t, raw, 20, "links")
				checkPackagedPostFeeds(t, call, postTitle, postPath, postText, postTail, olderTitle, false)
				selected = `{"feed_items":1,"feed_content":"full",` + selected[1:]
			} else {
				check(raw, 1, 20, false, "uk")
			}
			header, raw = call(http.MethodPut, "desk.example", route, selected, `"1"`, "", http.StatusOK)
			if header.Get("ETag") != `"2"` {
				t.Fatal("first reading settings edit did not advance its version")
			}
			check(raw, 2, 8, true, "uk")
			call(http.MethodPut, "desk.example", route, oldInput, `"1"`, "", http.StatusConflict)
			legacyEdit := `{"default_locale":"en","locales":` + locales + `}`
			header, raw = call(http.MethodPut, "desk.example", route, legacyEdit, `"2"`, "", http.StatusOK)
			if header.Get("ETag") != `"3"` {
				t.Fatal("old wire client's default change did not advance the version")
			}
			check(raw, 3, 8, true, "en")
			_, raw = call(http.MethodPut, "desk.example", route, legacyEdit, `"3"`, "", http.StatusOK)
			check(raw, 3, 8, true, "en")
			if hasPostsPage {
				checkFeedSettings(t, raw, 1, "full")
				checkPackagedPostFeeds(t, call, postTitle, postPath, postText, postTail, olderTitle, true)
			}
			_, raw = call(http.MethodGet, "public.example", publicPath, "", "", "", http.StatusOK)
			if !bytes.Contains(raw, []byte(postTitle)) || !bytes.Contains(raw, []byte(postPath)) {
				t.Fatal("the posts page lost its pre-migration Post after an old-client save")
			}
		}) {
			t.FailNow()
		}
	}
}

func pinFixtureFeedOrder(t *testing.T, db *sql.DB, engine storage.Engine, older, latest uuid.UUID) {
	t.Helper()
	ctx := t.Context()
	// The retained CLI owns publication. Set distinct timestamps on the two
	// disposable fixture rows so feed limits never depend on the host clock
	// or on how a database resolves a tie.
	var last time.Time
	if err := db.QueryRowContext(ctx, "SELECT MAX(published_at) FROM published_items").Scan(&last); err != nil {
		t.Fatal(err)
	}
	order := []uuid.UUID{older, latest}
	for offset, id := range order {
		when := last.UTC().Add(time.Duration(offset+1) * time.Minute)
		query := "UPDATE published_items SET published_at=?,updated_at=? WHERE content_id=?"
		args := []any{when, when, id[:]}
		if engine == storage.PostgreSQL {
			query = "UPDATE published_items SET published_at=$1,updated_at=$1 WHERE content_id=$2"
			args = []any{when, id.String()}
		}
		receipt, err := db.ExecContext(ctx, query, args...)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := receipt.RowsAffected(); err != nil || n != 1 {
			t.Fatal("expected exactly one fixture publication to be timestamped")
		}
	}
}

func checkFeedSettings(t *testing.T, raw []byte, items int, content string) {
	t.Helper()
	var settings storage.ReadingSettings
	if err := json.Unmarshal(raw, &settings); err != nil || settings.FeedItems != items || settings.FeedContent != content {
		t.Fatal("candidate did not retain the expected feed settings")
	}
}

func checkPackagedPostFeeds(t *testing.T, call func(string, string, string, string, string, string, int) (http.Header, []byte),
	title, path, text, tail, olderTitle string, full bool) {
	t.Helper()
	for _, format := range []struct{ extension, fullElement string }{
		{"rss", "<content:encoded>"},
		{"atom", `<content type="text">`},
	} {
		extension := format.extension
		header, raw := call(http.MethodGet, "public.example", "/_pressprout/uk/feed."+extension, "", "", "", http.StatusOK)
		titleFound := bytes.Contains(raw, []byte(title))
		linkFound := bytes.Contains(raw, []byte("https://public.example"+path))
		textFound := bytes.Contains(raw, []byte(text))
		fullFound := bytes.Contains(raw, []byte(format.fullElement))
		olderFound := bytes.Contains(raw, []byte(olderTitle))
		if !titleFound || !linkFound || !bytes.Contains([]byte(header.Get("Content-Type")), []byte("application/"+extension+"+xml")) ||
			textFound != full || fullFound != full || olderFound == full {
			t.Fatalf("%s feed (full=%t): title=%t link=%t text=%t full element=%t older post=%t",
				extension, full, titleFound, linkFound, textFound, fullFound, olderFound)
		}
		if full && extension == "atom" {
			type textNode struct {
				Type string `xml:"type,attr"`
				Text string `xml:",chardata"`
			}
			var feed struct {
				Entries []struct {
					Summary textNode `xml:"summary"`
					Content textNode `xml:"content"`
				} `xml:"entry"`
			}
			if err := xml.Unmarshal(raw, &feed); err != nil || len(feed.Entries) != 1 {
				t.Fatal("expected one well-formed Atom entry")
			}
			entry := feed.Entries[0]
			if entry.Summary.Type != "text" || entry.Content.Type != "text" || entry.Content.Text != text ||
				!strings.HasPrefix(text, strings.TrimSuffix(entry.Summary.Text, "…")) ||
				len(entry.Summary.Text) < 1 || len(entry.Summary.Text) >= len(text) || strings.Contains(entry.Summary.Text, tail) {
				t.Fatal("full Atom content did not include a separate short plaintext summary")
			}
		}
	}
}
