package httpserver

import (
	"context"
	"encoding/xml"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type newsDiscoveryReader struct {
	discoveryReader
	site, host, start, end uuid.UUID
	anchors                []uuid.UUID
	rows                   []storage.NewsSitemapEntry
	err                    error
}

func (n *newsDiscoveryReader) NewsSitemapAnchors(_ context.Context, site, host uuid.UUID) ([]uuid.UUID, error) {
	n.site, n.host = site, host
	return n.anchors, n.err
}

func (n *newsDiscoveryReader) NewsSitemapEntries(_ context.Context, site, host, start, end uuid.UUID) ([]storage.NewsSitemapEntry, error) {
	n.site, n.host, n.start, n.end = site, host, start, end
	return n.rows, n.err
}

func TestPublicNewsSitemap(t *testing.T) {
	const origin = "https://public.example:8443"
	const name = "Газета & News"
	const index = "/sitemap-news.xml"
	site, host, boundary := uuid.UUID{1}, uuid.UUID{2}, uuid.UUID{3}
	when := time.Date(2026, 11, 4, 13, 15, 0, 0, time.FixedZone("EET", 2*60*60))
	reader := &newsDiscoveryReader{anchors: []uuid.UUID{{1}, boundary}, rows: []storage.NewsSitemapEntry{
		{Path: "/uk/новини", Title: "Ціни < 10 & попит", Locale: "uk-UA", PublishedAt: when},
	}}
	handler, err := newPublicHandler(site, host, origin, reader, PublicPageOptions{NewsPublicationName: name})
	if err != nil {
		t.Fatal(err)
	}
	robots := publicRequest(handler, http.MethodGet, "/robots.txt", nil)
	if !strings.Contains(robots.Body.String(), "Sitemap: "+origin+index+"\n") {
		t.Fatalf("missing news discovery: %s", robots.Body)
	}
	shard := "/sitemap-news-" + uuid.Nil.String() + "." + boundary.String() + ".xml"
	indexed := publicRequest(handler, http.MethodGet, index, nil)
	if indexed.Code != 200 || !strings.Contains(indexed.Body.String(), origin+shard) || reader.site != site || reader.host != host {
		t.Fatalf("bad news index: %d %s", indexed.Code, indexed.Body)
	}
	get := publicRequest(handler, http.MethodGet, shard, nil)
	var parsed struct {
		URLs []struct {
			Location string `xml:"loc"`
			News     struct {
				Publication struct {
					Name string `xml:"http://www.google.com/schemas/sitemap-news/0.9 name"`
					Lang string `xml:"http://www.google.com/schemas/sitemap-news/0.9 language"`
				} `xml:"http://www.google.com/schemas/sitemap-news/0.9 publication"`
				Date  string `xml:"http://www.google.com/schemas/sitemap-news/0.9 publication_date"`
				Title string `xml:"http://www.google.com/schemas/sitemap-news/0.9 title"`
			} `xml:"http://www.google.com/schemas/sitemap-news/0.9 news"`
		} `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 url"`
	}
	if err := xml.Unmarshal(get.Body.Bytes(), &parsed); err != nil || get.Code != 200 || len(parsed.URLs) != 1 {
		t.Fatalf("bad news XML: HTTP %d, %v, %s", get.Code, err, get.Body)
	}
	row := parsed.URLs[0]
	if reader.start != uuid.Nil || reader.end != boundary || row.Location != origin+"/uk/%D0%BD%D0%BE%D0%B2%D0%B8%D0%BD%D0%B8" ||
		row.News.Publication.Name != name || row.News.Publication.Lang != "uk" || row.News.Title != reader.rows[0].Title || row.News.Date != "2026-11-04T11:15:00Z" {
		t.Fatalf("unexpected article or range: %+v, %s to %s", row, reader.start, reader.end)
	}
	head := publicRequest(handler, http.MethodHead, shard, nil)
	if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Length") != get.Header().Get("Content-Length") {
		t.Fatalf("unexpected HEAD response: %d %v", head.Code, head.Header())
	}
	reader.rows = make([]storage.NewsSitemapEntry, storage.MaxNewsSitemapRows+1)
	if overflow := publicRequest(handler, http.MethodGet, shard, nil); overflow.Code != 503 || strings.Contains(overflow.Body.String(), "<urlset") {
		t.Fatalf("overflow returned partial sitemap: %d", overflow.Code)
	}
	reader.anchors = nil
	if empty := publicRequest(handler, http.MethodGet, index, nil); empty.Code != 200 || !strings.Contains(empty.Body.String(), "<urlset") {
		t.Fatalf("expected a valid empty news sitemap: %d %s", empty.Code, empty.Body)
	}
	reader.err = errors.New("news storage unavailable")
	if failed := publicRequest(handler, http.MethodGet, index, nil); failed.Code != 503 {
		t.Fatalf("expected unavailable news index, got %d", failed.Code)
	}
	disabled, err := newPublicHandler(site, host, origin, reader, PublicPageOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(publicRequest(disabled, http.MethodGet, "/robots.txt", nil).Body.String(), index) ||
		publicRequest(disabled, http.MethodGet, index, nil).Code != 404 || publicRequest(disabled, http.MethodHead, shard, nil).Code != 404 {
		t.Fatal("news discovery should require a configured publication")
	}
	for _, invalid := range []string{" Leading space", "Paper\nName", strings.Repeat("x", 201)} {
		if _, err := newPublicHandler(site, host, origin, reader, PublicPageOptions{NewsPublicationName: invalid}); err == nil {
			t.Fatalf("accepted publication %q", invalid)
		}
	}
}
