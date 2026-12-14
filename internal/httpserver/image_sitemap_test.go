package httpserver

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type imageDiscoveryReader struct {
	discoveryReader
	imageAnchors []uuid.UUID
	imageRows    []storage.ImageSitemapEntry
	bounds       [][2]uuid.UUID
	imageErr     error
}

func (r *imageDiscoveryReader) ImageSitemapAnchors(context.Context, uuid.UUID, uuid.UUID) ([]uuid.UUID, error) {
	return r.imageAnchors, r.imageErr
}

func (r *imageDiscoveryReader) ImageSitemapEntries(_ context.Context, _, _, start, end uuid.UUID) ([]storage.ImageSitemapEntry, error) {
	r.bounds = append(r.bounds, [2]uuid.UUID{start, end})
	return r.imageRows, r.imageErr
}

func TestPublicImageSitemapDiscovery(t *testing.T) {
	const origin = "https://public.example:8443"
	const indexPath = "/sitemap-images.xml"
	const imageNS = "http://www.google.com/schemas/sitemap-image/1.1"
	one, two := uuid.UUID{1}, uuid.UUID{0xab}
	featured, inline, gallery := content.FeaturedImagePath(one, two, content.JPEGRendition), content.InlineImagePath(one, two, content.JPEGRendition), content.GalleryImagePath(one, two, content.JPEGRendition)
	reader := &imageDiscoveryReader{
		discoveryReader: discoveryReader{
			lookupPublicFunc: func(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicPage, error) {
				t.Fatal("discovery fell through to page lookup")
				return storage.PublicPage{}, storage.ErrNotFound
			},
		},
		imageAnchors: []uuid.UUID{one, two},
		imageRows: []storage.ImageSitemapEntry{
			{Path: "/en/café & tea", Images: []string{featured, inline, inline, gallery, "//foreign.invalid/file.jpg", "/download/private.jpg"}},
			{Path: "/en/no-images"},
			{Path: "//foreign.invalid", Images: []string{featured}},
		},
	}
	handler := newTestPublic(t, one, two, reader)
	robots := publicRequest(handler, http.MethodGet, "/robots.txt", nil)
	wantRobots := "User-agent: *\nDisallow:\n\nSitemap: " + origin + "/sitemap.xml\nSitemap: " + origin + indexPath + "\n"
	if robots.Code != 200 || robots.Body.String() != wantRobots {
		t.Fatalf("bad robots response: HTTP %d %q", robots.Code, robots.Body.String())
	}
	index := publicRequest(handler, http.MethodGet, indexPath, nil)
	var doc struct {
		XMLName xml.Name `xml:"sitemapindex"`
		Entries []struct {
			Location string `xml:"loc"`
		} `xml:"sitemap"`
	}
	if err := xml.Unmarshal(index.Body.Bytes(), &doc); err != nil || index.Code != 200 || len(doc.Entries) != 2 {
		t.Fatalf("bad index: HTTP %d %q, %v", index.Code, index.Body.String(), err)
	}
	first := "/sitemap-images-" + uuid.Nil.String() + "." + two.String() + ".xml"
	last := "/sitemap-images-" + two.String() + "." + uuid.Nil.String() + ".xml"
	if doc.Entries[0].Location != origin+first || doc.Entries[1].Location != origin+last {
		t.Fatalf("unexpected range links: %+v", doc.Entries)
	}
	shard := publicRequest(handler, http.MethodGet, first, nil)
	var urls struct {
		XMLName xml.Name `xml:"urlset"`
		Entries []struct {
			Location string `xml:"loc"`
			Images   []struct {
				Location string `xml:"http://www.google.com/schemas/sitemap-image/1.1 loc"`
			} `xml:"http://www.google.com/schemas/sitemap-image/1.1 image"`
		} `xml:"url"`
	}
	if err := xml.Unmarshal(shard.Body.Bytes(), &urls); err != nil || shard.Code != 200 || len(urls.Entries) != 1 {
		t.Fatalf("bad shard: HTTP %d %q, %v", shard.Code, shard.Body.String(), err)
	}
	row := urls.Entries[0]
	if row.Location != origin+"/en/caf%C3%A9%20&%20tea" || len(row.Images) != 3 ||
		!strings.Contains(shard.Body.String(), "%20&amp;%20") || !strings.Contains(shard.Body.String(), `xmlns:image="`+imageNS+`"`) {
		t.Fatalf("bad image entry: %q", shard.Body.String())
	}
	for i, path := range []string{featured, inline, gallery} {
		if row.Images[i].Location != origin+path {
			t.Fatalf("image %d: got %q, want %q", i, row.Images[i].Location, origin+path)
		}
	}
	for _, target := range []string{indexPath, first} {
		get := publicRequest(handler, http.MethodGet, target, nil)
		head := publicRequest(handler, http.MethodHead, target, nil)
		if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Length") != get.Header().Get("Content-Length") ||
			head.Header().Get("Cache-Control") != "private, no-store" || head.Header().Get("Content-Type") != "application/xml; charset=utf-8" {
			t.Fatalf("bad HEAD %s: HTTP %d %v %q", target, head.Code, head.Header(), head.Body.String())
		}
	}
	if len(reader.bounds) != 3 || reader.bounds[0] != [2]uuid.UUID{uuid.Nil, two} {
		t.Fatalf("bad storage bounds: %v", reader.bounds)
	}
	wrongHost := publicRequest(handler, http.MethodGet, "http://alternate.invalid"+indexPath, nil)
	post := publicRequest(handler, http.MethodPost, indexPath, nil)
	if wrongHost.Code != 404 || post.Code != 405 || post.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("bad authority/method responses: HTTP %d, HTTP %d", wrongHost.Code, post.Code)
	}
	for _, target := range []string{strings.ToUpper(two.String()) + "." + uuid.Nil.String(), two.String() + "." + one.String(), "malformed"} {
		response := publicRequest(handler, http.MethodHead, "/sitemap-images-"+target+".xml", nil)
		if response.Code != 404 || response.Body.Len() != 0 {
			t.Fatalf("bad malformed shard response: HTTP %d %q", response.Code, response.Body.String())
		}
	}
}

func TestPublicImageSitemapEmptyDisabledAndOverflow(t *testing.T) {
	const imageIndex = "/sitemap-images.xml"
	reader := &imageDiscoveryReader{}
	handler := newTestPublic(t, uuid.UUID{1}, uuid.UUID{2}, reader)
	empty := publicRequest(handler, http.MethodGet, imageIndex, nil)
	article := publicRequest(handler, http.MethodGet, "/sitemap.xml", nil)
	if empty.Code != 200 || !strings.Contains(empty.Body.String(), "<urlset ") || strings.Contains(empty.Body.String(), "<url>") ||
		article.Code != 200 || !strings.Contains(article.Body.String(), "<urlset ") || strings.Contains(article.Body.String(), "xmlns:image") {
		t.Fatalf("bad empty sitemaps: image HTTP %d %q, article HTTP %d %q", empty.Code, empty.Body.String(), article.Code, article.Body.String())
	}
	disabled, err := newPublicHandler(uuid.UUID{1}, uuid.UUID{2}, "https://public.example:8443", reader, PublicPageOptions{OmitArticleImages: true})
	if err != nil {
		t.Fatal(err)
	}
	robots := publicRequest(disabled, http.MethodGet, "/robots.txt", nil)
	unavailable := publicRequest(disabled, http.MethodGet, imageIndex, nil)
	if robots.Code != 200 || strings.Contains(robots.Body.String(), imageIndex) ||
		!strings.Contains(robots.Body.String(), "/sitemap.xml") || unavailable.Code != 404 {
		t.Fatalf("bad disabled discovery: HTTP %d %q, HTTP %d", robots.Code, robots.Body.String(), unavailable.Code)
	}
	shardPath := "/sitemap-images-" + uuid.Nil.String() + "." + uuid.Nil.String() + ".xml"
	reader.imageRows = make([]storage.ImageSitemapEntry, storage.MaxImageSitemapRows+1)
	overflow := publicRequest(handler, http.MethodGet, shardPath, nil)
	if overflow.Code != 503 || strings.Contains(overflow.Body.String(), "<?xml") {
		t.Fatalf("overflow published partial XML: HTTP %d %q", overflow.Code, overflow.Body.String())
	}
	reader.imageErr = errors.New("discovery fixture error")
	for _, target := range []string{imageIndex, shardPath} {
		failed := publicRequest(handler, http.MethodHead, target, nil)
		if failed.Code != 503 || failed.Body.Len() != 0 {
			t.Fatalf("bad dependency failure: HTTP %d %q", failed.Code, failed.Body.String())
		}
	}
}

func TestPublicImageSitemapCapsEachArticlesImages(t *testing.T) {
	article := uuid.UUID{1}
	row := storage.ImageSitemapEntry{Path: "/en/photos"}
	for i := 1; i <= storage.MaxImageSitemapImages+1; i++ {
		version := uuid.MustParse(fmt.Sprintf("00000000-0000-0000-0000-%012x", i))
		row.Images = append(row.Images, content.GalleryImagePath(article, version, content.JPEGRendition))
	}
	reader := &imageDiscoveryReader{imageRows: []storage.ImageSitemapEntry{row}}
	handler := newTestPublic(t, article, uuid.UUID{2}, reader)
	shard := publicRequest(handler, http.MethodGet, "/sitemap-images-"+uuid.Nil.String()+"."+uuid.Nil.String()+".xml", nil)
	if count := strings.Count(shard.Body.String(), "<image:image>"); shard.Code != 200 || count != storage.MaxImageSitemapImages {
		t.Fatalf("image cap: HTTP %d, %d images", shard.Code, count)
	}
}
