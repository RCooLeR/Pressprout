package httpserver

import (
	"context"
	"encoding/xml"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type collectionFixture struct {
	lookupPublicFunc
	list func(storage.ArchiveQuery) ([]storage.PublishedItem, error)
}

type profiledArchiveFixture struct {
	collectionFixture
	presentation func(uuid.UUID, uuid.UUID, string) storage.SiteProfile
}

func (f profiledArchiveFixture) ArchivePresentation(_ context.Context, site, host uuid.UUID, locale string) (int, storage.SiteProfile, error) {
	return 20, f.presentation(site, host, locale), nil
}

func TestArchiveSiteProfileUsesTheRequestedHostAndLocale(t *testing.T) {
	site, firstHost, secondHost := uuid.New(), uuid.New(), uuid.New()
	profiles := map[uuid.UUID]map[string]storage.SiteProfile{
		firstHost: {
			"en": {SiteTitle: "Stories & <News>", Tagline: `Editorial "notes"`},
			"uk": {SiteTitle: "Видання", Tagline: "Українські новини"},
		},
		secondHost: {"en": {SiteTitle: "Second site"}},
	}
	reader := profiledArchiveFixture{
		collectionFixture: collectionFixture{list: func(storage.ArchiveQuery) ([]storage.PublishedItem, error) { return nil, nil }},
		presentation: func(requestedSite, host uuid.UUID, locale string) storage.SiteProfile {
			if requestedSite != site {
				t.Fatal("archive requested branding from a different site")
			}
			return profiles[host][locale]
		},
	}
	first := newTestPublic(t, site, firstHost, reader)
	second := newTestPublic(t, site, secondHost, reader)
	checks := []struct {
		handler   http.Handler
		locale    string
		wantTitle string
	}{
		{first, "en", "Stories &amp; &lt;News&gt;"},
		{first, "uk", "Видання"},
		{second, "en", "Second site"},
		{second, "uk", "Опубліковані статті"},
	}
	var firstTag string
	for _, check := range checks {
		response := publicRequest(check.handler, http.MethodGet, "/_pressprout/"+check.locale+"/archive", nil)
		body := response.Body.String()
		if response.Code != http.StatusOK || !strings.Contains(body, "<h1>"+check.wantTitle+"</h1>") {
			t.Fatalf("archive for %s rendered the wrong title: %d %s", check.locale, response.Code, body)
		}
		if check.handler == first && check.locale == "en" {
			firstTag = response.Header().Get("ETag")
			for _, want := range []string{
				`<title>Stories &amp; &lt;News&gt;</title>`,
				`<meta name="description" content="Editorial &#34;notes&#34;">`,
				`<p>Editorial &#34;notes&#34;</p>`,
				`property="og:site_name" content="Stories &amp; &lt;News&gt;"`,
				`"@type":"WebSite"`,
			} {
				if !strings.Contains(body, want) {
					t.Fatalf("configured archive lacks %s: %s", want, body)
				}
			}
		} else if strings.Contains(body, "Editorial") || strings.Contains(body, "Stories") {
			t.Fatalf("profile leaked to another host or locale: %s", body)
		}
	}
	delete(profiles[firstHost], "en")
	cleared := publicRequest(first, http.MethodGet, "/_pressprout/en/archive", http.Header{"If-None-Match": {firstTag}})
	if firstTag == "" || cleared.Code != http.StatusOK || cleared.Header().Get("ETag") == firstTag ||
		!strings.Contains(cleared.Body.String(), "<h1>Published articles</h1>") || strings.Contains(cleared.Body.String(), "og:site_name") {
		t.Fatalf("cleared profile left stale public branding: %d %s", cleared.Code, cleared.Body)
	}
}

func TestArticleHeadAdvertisesLocalizedCollections(t *testing.T) {
	page := storage.PublicPage{PublishedArticle: storage.PublishedArticle{
		PublishedItem: storage.PublishedItem{Locale: "uk", Title: "Guide", Path: "/uk/guide", Revision: 1},
	}}
	reader := collectionFixture{
		lookupPublicFunc: func(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicPage, error) {
			return page, nil
		},
		list: func(storage.ArchiveQuery) ([]storage.PublishedItem, error) {
			t.Fatal("article head loaded collection rows")
			return nil, nil
		},
	}
	result := publicRequest(newTestPublic(t, uuid.New(), uuid.New(), reader), http.MethodGet, page.Path, nil)
	for _, look := range []string{
		`rel="collection" href="https://public.example:8443/_pressprout/uk/archive"`,
		`type="application/rss+xml" href="https://public.example:8443/_pressprout/uk/feed.rss"`,
		`type="application/atom+xml" href="https://public.example:8443/_pressprout/uk/feed.atom"`,
	} {
		if result.Code != 200 || !strings.Contains(result.Body.String(), look) {
			t.Fatalf("article head lacks %q", look)
		}
	}
}

func (f collectionFixture) ListPublished(_ context.Context, q storage.ArchiveQuery) ([]storage.PublishedItem, error) {
	return f.list(q)
}

func TestCollectionFeedsRevalidateCanonicalPublicLinks(t *testing.T) {
	site, host, id := uuid.New(), uuid.New(), uuid.New()
	rows := []storage.PublishedItem{{
		ContentID: id, HostID: host, SiteID: site, Locale: "uk", Title: "<example> & notes",
		Path: "/uk/café & tea", PublishedAt: time.Date(2026, 3, 10, 4, 5, 6, 0, time.UTC),
	}}
	f := collectionFixture{
		lookupPublicFunc: func(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicPage, error) {
			return storage.PublicPage{}, storage.ErrNotFound
		},
		list: func(q storage.ArchiveQuery) ([]storage.PublishedItem, error) {
			if q.SiteID != site || q.HostID != host || q.Locale != "uk" || q.Limit < 20 || q.Limit > 21 || q.After != nil {
				t.Fatalf("wrong collection scope: %+v", q)
			}
			return rows, nil
		},
	}
	handler := newTestPublic(t, site, host, f)
	for _, spec := range []struct{ route, mime, root string }{
		{"archive", "text/html", ""},
		{"feed.rss", "application/rss+xml", "rss"},
		{"feed.atom", "application/atom+xml", "feed"},
	} {
		t.Run(spec.route, func(t *testing.T) {
			path := "/_pressprout/uk/" + spec.route
			body := publicRequest(handler, http.MethodGet, path, nil)
			tag := body.Header().Get("ETag")
			if body.Code != 200 || tag == "" || !strings.HasPrefix(body.Header().Get("Content-Type"), spec.mime) ||
				body.Header().Get("Content-Language") != "uk" || strings.Contains(body.Body.String(), "<example>") ||
				!strings.Contains(body.Body.String(), "/uk/caf%C3%A9%20&amp;%20tea") {
				t.Fatalf("invalid collection response %d %v %s", body.Code, body.Header(), body.Body.String())
			}
			if spec.root != "" {
				var document struct{ XMLName xml.Name }
				if err := xml.Unmarshal(body.Body.Bytes(), &document); err != nil || document.XMLName.Local != spec.root ||
					!strings.Contains(body.Body.String(), "urn:uuid:"+id.String()) {
					t.Fatalf("invalid syndication document: %v", err)
				}
			}
			fresh := publicRequest(handler, http.MethodHead, path, http.Header{"If-None-Match": {tag}})
			if fresh.Code != 304 || fresh.Body.Len() != 0 {
				t.Fatalf("HEAD conditional should retain the same validator: %d", fresh.Code)
			}
			rows[0].Path = "/uk/moved"
			moved := publicRequest(handler, http.MethodGet, path, http.Header{"If-None-Match": {tag}})
			if moved.Code != 200 || moved.Header().Get("ETag") == tag || !strings.Contains(moved.Body.String(), "/uk/moved") ||
				strings.Contains(moved.Body.String(), "caf%C3%A9") {
				t.Fatal("canonical move did not replace the old link and validator")
			}
			previous := rows
			rows = nil
			withdrawal := publicRequest(handler, http.MethodGet, path, http.Header{"If-None-Match": {moved.Header().Get("ETag")}})
			if withdrawal.Code != 200 || strings.Contains(withdrawal.Body.String(), "/uk/moved") {
				t.Fatal("withdrawal left a stale feed or archive link")
			}
			rows = previous
			rows[0].Path = "/uk/café & tea"
		})
	}
}

func TestCollectionFeedsUsePublicationAndUpdateClocks(t *testing.T) {
	original := []time.Time{time.Unix(-600, 0), time.Unix(-900, 0), time.Unix(-1200, 0)}
	updates := []time.Time{time.Unix(-300, 0), time.Unix(-60, 0), time.Unix(-120, 0)}
	rows := []storage.PublishedItem{
		{ContentID: uuid.New(), Title: "First", Path: "/en/first", PublishedAt: original[0], UpdatedAt: updates[0]},
		{ContentID: uuid.New(), Title: "Second", Path: "/en/second", PublishedAt: original[1], UpdatedAt: updates[1]},
		{ContentID: uuid.New(), Title: "Third", Path: "/en/third", PublishedAt: original[2], UpdatedAt: updates[2]},
	}
	handler := newTestPublic(t, uuid.New(), uuid.New(), collectionFixture{
		list: func(storage.ArchiveQuery) ([]storage.PublishedItem, error) { return rows, nil },
	})
	atomResponse := publicRequest(handler, http.MethodGet, "/_pressprout/en/feed.atom", nil)
	var atom atomFeed
	if err := xml.Unmarshal(atomResponse.Body.Bytes(), &atom); atomResponse.Code != http.StatusOK || err != nil {
		t.Fatalf("Atom feed returned HTTP %d: %v", atomResponse.Code, err)
	}
	if len(atom.Entries) != len(rows) || atom.Updated != updates[1].UTC().Format(time.RFC3339) {
		t.Fatalf("Atom feed did not use the latest update across the archive: %+v", atom)
	}
	rssResponse := publicRequest(handler, http.MethodGet, "/_pressprout/en/feed.rss", nil)
	var rss rssFeed
	if err := xml.Unmarshal(rssResponse.Body.Bytes(), &rss); rssResponse.Code != http.StatusOK || err != nil {
		t.Fatalf("RSS feed returned HTTP %d: %v", rssResponse.Code, err)
	}
	if len(rss.Channel.Items) != len(rows) {
		t.Fatalf("RSS feed returned %d items, expected %d", len(rss.Channel.Items), len(rows))
	}
	for i, row := range rows {
		if entry := atom.Entries[i]; entry.Title != row.Title || entry.Published != original[i].UTC().Format(time.RFC3339) ||
			entry.Updated != updates[i].UTC().Format(time.RFC3339) {
			t.Fatalf("Atom entry %d has the wrong order or clocks: %+v", i, entry)
		}
		if item := rss.Channel.Items[i]; item.Title != row.Title || item.PubDate != original[i].UTC().Format(time.RFC1123Z) {
			t.Fatalf("RSS item %d has the wrong order or publication clock: %+v", i, item)
		}
	}
}

func TestCollectionArchiveUsesOneBoundedKeysetPage(t *testing.T) {
	const route = "/_pressprout/en/archive"
	var rows []storage.PublishedItem
	for i := 0; i <= archivePageSize; i++ {
		rows = append(rows, storage.PublishedItem{
			ContentID: uuid.New(), Title: "Visible", Path: "/en/a",
			PublishedAt: time.UnixMicro(20_000_000 - int64(i)).UTC(),
		})
	}
	rows[archivePageSize].Title = "Look-ahead only"
	rows[archivePageSize-1].Sticky = true
	boundary := rows[archivePageSize-1]
	cursor := encodeArchiveCursorWithOrder(boundary, true)
	legacy := encodeArchiveCursor(boundary)
	if _, ok := readArchiveCursor("after="+cursor, true); ok {
		t.Fatal("a chronological archive accepted a sticky boundary")
	}
	if after, ok := readArchiveCursorWithOrder("after="+legacy, true, true); !ok || after == nil || after.Sticky {
		t.Fatal("a sticky archive did not accept the legacy chronological cursor")
	}
	queries := 0
	f := collectionFixture{list: func(q storage.ArchiveQuery) ([]storage.PublishedItem, error) {
		queries++
		if q.Limit != archivePageSize+1 || !q.StickyFirst {
			t.Fatalf("wrong archive query %+v", q)
		}
		if q.After != nil {
			want := rows[archivePageSize-1]
			if q.After.ContentID != want.ContentID || !q.After.PublishedAt.Equal(want.PublishedAt) || !q.After.Sticky {
				t.Fatal("cursor did not preserve publication order")
			}
			return rows[archivePageSize:], nil
		}
		return rows, nil
	}}
	handler := newTestPublic(t, uuid.New(), uuid.New(), f)
	first := publicRequest(handler, http.MethodGet, route, nil)
	if first.Code != 200 || !strings.Contains(first.Body.String(), "?after="+cursor) || strings.Contains(first.Body.String(), "Look-ahead only") {
		t.Fatalf("invalid first page: %d", first.Code)
	}
	second := publicRequest(handler, http.MethodGet, route+"?after="+cursor, nil)
	if !strings.Contains(second.Body.String(), `rel="canonical" href="https://public.example:8443`+route+"?after="+cursor+`"`) {
		t.Fatal("a paginated archive must identify its own canonical URL")
	}
	if second.Code != 200 || !strings.Contains(second.Body.String(), "Look-ahead only") || second.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("invalid keyset continuation: %d %v", second.Code, second.Header())
	}
	bad := publicRequest(handler, http.MethodGet, route+"?after="+cursor+"&after="+cursor, nil)
	if bad.Code != 400 || queries != 2 {
		t.Fatal("invalid cursor reached storage")
	}
	for _, page := range []string{"", "after=" + cursor} {
		tracked := publicRequest(handler, http.MethodGet, route+"?utm_source=homepage&"+page, nil)
		canonical := "https://public.example:8443" + route
		if page != "" {
			canonical += "?" + page
		}
		if tracked.Code != 200 || strings.Contains(tracked.Body.String(), "utm_source") ||
			!strings.Contains(tracked.Body.String(), `rel="canonical" href="`+canonical+`"`) {
			t.Fatal("campaign parameters changed the archive canonical or pagination")
		}
	}
}
