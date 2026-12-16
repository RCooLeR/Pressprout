package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type typedArchiveFixture struct {
	collectionFixture
	listType func(storage.ArchiveQuery, string, string) (string, []storage.PublishedItem, error)
}

func (f typedArchiveFixture) ListPublishedType(_ context.Context, q storage.ArchiveQuery, namespace, key string) (string, []storage.PublishedItem, error) {
	return f.listType(q, namespace, key)
}

func TestPublicTypeLabelsInArchivesAndBreadcrumbs(t *testing.T) {
	for _, tc := range []struct {
		name, locale, namespace, key, label, want, archiveTitle string
	}{
		{"seeded post", "uk", "core", "post", "Post", "Допис", "Опубліковані статті"},
		{"seeded page in regional locale", "uk-UA", "core", "page", "Page", "Сторінка", "Опубліковані статті"},
		{"seeded post in English", "en", "core", "post", "Post", "Post", "Published articles"},
		{"renamed core post", "uk", "core", "post", "Field note", "Field note", "Опубліковані статті"},
		{"custom namespace with seed label", "uk", "library", "post", "Post", "Post", "Опубліковані статті"},
		{"custom core key with seed label", "uk", "core", "guide", "Page", "Page", "Опубліковані статті"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := "/" + tc.locale + "/guide"
			archivePath := "/_pressprout/" + tc.locale + "/archive/" + tc.namespace + "/" + tc.key
			archiveURL := "https://public.example:8443" + archivePath
			reader := typedArchiveFixture{
				collectionFixture: collectionFixture{lookupPublicFunc: func(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicPage, error) {
					return storage.PublicPage{
						PublishedArticle: storage.PublishedArticle{PublishedItem: storage.PublishedItem{
							Locale: tc.locale, Title: "Guide", Path: path, Revision: 1,
						}},
						TypeNamespace: tc.namespace, TypeKey: tc.key, TypeLabel: tc.label,
					}, nil
				}},
				listType: func(storage.ArchiveQuery, string, string) (string, []storage.PublishedItem, error) {
					return tc.label, nil, nil
				},
			}
			handler := newTestPublic(t, uuid.New(), uuid.New(), reader)
			article := publicRequest(handler, http.MethodGet, path, nil)
			html := article.Body.String()
			if article.Code != http.StatusOK || !strings.Contains(html, `<a href="`+archiveURL+`">`+tc.want+`</a>`) {
				t.Fatalf("HTTP %d, missing breadcrumb for %q: %s", article.Code, tc.want, html)
			}
			_, script, _ := strings.Cut(html, `<script type="application/ld+json">`)
			data, _, _ := strings.Cut(script, "</script>")
			var graph struct {
				Nodes []struct {
					Type  string `json:"@type"`
					Items []struct {
						Name string `json:"name"`
						Item string `json:"item"`
					} `json:"itemListElement"`
				} `json:"@graph"`
			}
			if err := json.Unmarshal([]byte(data), &graph); err != nil {
				t.Fatal(err)
			}
			found := false
			for _, node := range graph.Nodes {
				if node.Type == "BreadcrumbList" && len(node.Items) == 3 {
					found = node.Items[1].Name == tc.want && node.Items[1].Item == archiveURL
				}
			}
			if !found {
				t.Fatalf("missing structured breadcrumb %q for %s: %s", tc.want, archiveURL, data)
			}
			archive := publicRequest(handler, http.MethodGet, archivePath, nil)
			for _, kind := range []string{"feed.atom", "feed.rss"} {
				path := strings.Replace(archivePath, "/archive/", "/"+kind+"/", 1)
				if !strings.Contains(archive.Body.String(), path) {
					t.Fatalf("no discovery for %s", path)
				}
				feed := publicRequest(handler, http.MethodGet, path, nil)
				if feed.Code != 200 || !strings.Contains(feed.Body.String(), tc.want) || kind == "feed.atom" && !strings.Contains(feed.Body.String(), "<id>https://public.example:8443"+path+"</id>") {
					t.Fatalf("invalid localized feed %s: %s", path, feed.Body.String())
				}
			}
			title := tc.archiveTitle + ": " + tc.want
			if archive.Code != http.StatusOK || !strings.Contains(archive.Body.String(), "<h1>"+title+"</h1>") ||
				!strings.Contains(archive.Body.String(), "<title>"+title+"</title>") {
				t.Fatalf("HTTP %d, missing type archive title %q: %s", archive.Code, title, archive.Body.String())
			}
		})
	}
}

func TestTypedArchiveHTTP(t *testing.T) {
	const path = "/_pressprout/uk/archive/notes/guide"
	site, host := uuid.New(), uuid.New()
	rows := make([]storage.PublishedItem, archivePageSize+1)
	for i := range rows {
		rows[i] = storage.PublishedItem{ContentID: uuid.New(), Title: "Guide", Path: "/uk/guide",
			PublishedAt: time.UnixMicro(20_000_000 - int64(i)).UTC()}
	}
	rows[archivePageSize].Title = "Final guide"
	previous := rows[archivePageSize-1]
	cursor := encodeArchiveCursor(previous)
	var typeCalls, generalCalls int
	withdrawn := false
	reader := typedArchiveFixture{
		collectionFixture: collectionFixture{list: func(q storage.ArchiveQuery) ([]storage.PublishedItem, error) {
			generalCalls++
			return nil, nil
		}},
		listType: func(q storage.ArchiveQuery, namespace, key string) (string, []storage.PublishedItem, error) {
			typeCalls++
			if namespace != "notes" || q.SiteID != site || q.HostID != host || q.Locale != "uk" || q.Limit != archivePageSize+1 {
				t.Fatalf("bad type archive route scope: %+v", q)
			}
			if key != "guide" || withdrawn {
				return "", nil, storage.ErrNotFound
			}
			if q.After != nil {
				if q.After.ContentID != previous.ContentID || !q.After.PublishedAt.Equal(previous.PublishedAt) {
					t.Fatalf("wrong type archive cursor: %+v", q.After)
				}
				return "Путівники", rows[archivePageSize:], nil
			}
			return "Путівники", rows, nil
		},
	}
	theme, err := rendering.LoadEntries(map[string]string{
		"archive-guide.html": `{{with .Archive}}{{.Namespace}}/{{.TypeKey}} {{.Title}} <a href="{{.CanonicalURL}}">Canonical</a>{{if .Next}}<a href="{{.Next}}">{{.NextLabel}}</a>{{end}}{{range .Items}} {{.Title}}{{end}}{{end}}`,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewPublic(site, host, "https://public.example:8443", reader, theme)
	if err != nil {
		t.Fatal(err)
	}
	first := publicRequest(handler, http.MethodGet, path, nil)
	tag := first.Header().Get("ETag")
	if first.Code != 200 || tag == "" || first.Header().Get("Content-Language") != "uk" ||
		!strings.Contains(first.Body.String(), "notes/guide Опубліковані статті: Путівники") ||
		!strings.Contains(first.Body.String(), path+"?after="+cursor) || strings.Contains(first.Body.String(), "Final guide") {
		t.Fatalf("wrong first type archive: %d %v %q", first.Code, first.Header(), first.Body.String())
	}
	tail := publicRequest(handler, http.MethodGet, path+"?after="+cursor, nil)
	if !strings.Contains(tail.Body.String(), path+"?after="+cursor+`">Canonical</a>`) {
		t.Fatal("type archive continuation linked to the first page as canonical")
	}
	if tail.Code != 200 || !strings.Contains(tail.Body.String(), "Final guide") || tail.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("invalid type archive continuation: %d %q", tail.Code, tail.Body.String())
	}
	for _, malformed := range []string{path + "/", path + "/extra", "/_pressprout/uk/archive/no%2Ftes/guide", "/_pressprout/uk/archive/%6Eotes/guide"} {
		if got := publicRequest(handler, http.MethodGet, malformed, nil); got.Code != 404 {
			t.Fatalf("invalid type route returned %d", got.Code)
		}
	}
	if typeCalls != 2 || generalCalls != 0 {
		t.Fatal("unsupported routes reached the archive query")
	}
	withdrawn = true
	gone := publicRequest(handler, http.MethodGet, path, http.Header{"If-None-Match": {tag}})
	if gone.Code != 404 || gone.Header().Get("ETag") != "" || gone.Header().Get("Cache-Control") != "private, no-store" ||
		strings.Contains(gone.Body.String(), "Путівники") {
		t.Fatalf("withdrawn scope leaked through an old validator: %d %v %q", gone.Code, gone.Header(), gone.Body.String())
	}
	feed := publicRequest(handler, http.MethodGet, "/_pressprout/uk/feed.rss", nil)
	if feed.Code != 200 || generalCalls != 1 || typeCalls != 3 {
		t.Fatalf("general feed routing changed: %d", feed.Code)
	}
}
