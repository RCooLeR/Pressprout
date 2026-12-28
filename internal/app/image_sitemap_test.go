package app

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"image/jpeg"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestImageSitemapPublicationContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || engine == "" || dsn == "" {
		t.Skip("image sitemap acceptance requires a disposable SQL database")
	}
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(storage.Migrate(ctx, engine, dsn))
	open := func() *storage.Store {
		t.Helper()
		store, err := storage.Open(ctx, engine, dsn)
		check(err)
		t.Cleanup(func() { _ = store.Close() })
		return store
	}
	writer, reader := open(), open()
	site, host, otherHost, kind, actor, gallery := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	check(writer.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "library", Key: "guide", Label: "Guide",
		Fields: []storage.FieldDefinition{{ID: gallery, Key: "photos", Kind: "reference", ReferenceEditor: "image", ReferenceList: true, Public: true}}}))
	withoutClosingSlash(t, writer, site)
	const origin = "https://images.example.test"
	const otherOrigin = "https://other-images.example.test"
	const adminOrigin = "https://image-desk.example.test"
	const previewOrigin = "https://image-preview.example.test"
	dir := t.TempDir()
	start := func(store *storage.Store, hostID uuid.UUID, public, files string) *httptest.Server {
		t.Helper()
		handler, err := siteHandler(ctx, site, hostID, store, siteConfig{public: public, admin: adminOrigin, preview: previewOrigin,
			themesDir: t.TempDir(), privateFiles: files, cacheEpoch: uuid.NewString()})
		check(err)
		server := httptest.NewServer(handler)
		t.Cleanup(server.Close)
		return server
	}
	first, second := start(writer, host, origin, dir), start(reader, host, origin, dir)
	other := start(reader, otherHost, otherOrigin, dir)
	request := func(server *httptest.Server, method, address, tag string, status int) (http.Header, []byte) {
		t.Helper()
		parsed, err := url.Parse(address)
		check(err)
		req, err := http.NewRequestWithContext(ctx, method, server.URL+parsed.RequestURI(), nil)
		check(err)
		req.Host = parsed.Host
		if tag != "" {
			req.Header.Set("If-None-Match", tag)
		}
		client := *server.Client()
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		resp, err := client.Do(req)
		check(err)
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		check(err)
		if resp.StatusCode != status {
			t.Fatalf("%s %s returned %d, want %d", method, address, resp.StatusCode, status)
		}
		return resp.Header, body
	}
	const sitemapNS = "http://www.sitemaps.org/schemas/sitemap/0.9"
	const indexPath = "/sitemap-images.xml"
	_, robots := request(first, http.MethodGet, origin+"/robots.txt", "", http.StatusOK)
	var indexURL string
	for _, line := range strings.Split(string(robots), "\n") {
		if line == "Sitemap: "+origin+indexPath {
			indexURL = strings.TrimPrefix(line, "Sitemap: ")
		}
	}
	if indexURL == "" {
		t.Fatal("robots.txt does not advertise the canonical image sitemap index")
	}
	type sitemap struct {
		XMLName xml.Name
		Shards  []struct {
			Location string `xml:"loc"`
		} `xml:"sitemap"`
		Pages []struct {
			Location string `xml:"loc"`
			Images   []struct {
				Location string `xml:"http://www.google.com/schemas/sitemap-image/1.1 loc"`
			} `xml:"http://www.google.com/schemas/sitemap-image/1.1 image"`
		} `xml:"url"`
	}
	read := func(server *httptest.Server, address string) sitemap {
		t.Helper()
		// A stale validator must never hide a withdrawal or a revocation.
		head, raw := request(server, http.MethodGet, address, `"stale"`, http.StatusOK)
		if !strings.HasPrefix(head.Get("Content-Type"), "application/xml") ||
			!strings.Contains(head.Get("Cache-Control"), "no-store") || head.Get("ETag") != "" {
			t.Fatalf("unexpected XML response headers for %s: %v", address, head)
		}
		var result sitemap
		check(xml.Unmarshal(raw, &result))
		if result.XMLName.Space != sitemapNS {
			t.Fatalf("unexpected XML namespace for %s: %v", address, result.XMLName)
		}
		return result
	}
	assertSitemap := func(server *httptest.Server, public string, expected map[string][]string) []string {
		t.Helper()
		index := read(server, public+strings.TrimPrefix(indexURL, origin))
		if len(expected) == 0 {
			if index.XMLName.Local != "urlset" || len(index.Shards) != 0 || len(index.Pages) != 0 {
				t.Fatalf("expected an empty image sitemap, got %+v", index)
			}
			return nil
		}
		if index.XMLName.Local != "sitemapindex" || len(index.Shards) == 0 || len(index.Pages) != 0 {
			t.Fatalf("expected a shard index, got %+v", index)
		}
		actual := make(map[string][]string)
		var links []string
		for _, shard := range index.Shards {
			if !strings.HasPrefix(shard.Location, public+"/sitemap-images-") {
				t.Fatalf("unexpected shard location %s", shard.Location)
			}
			links = append(links, shard.Location)
			result := read(server, shard.Location)
			if result.XMLName.Local != "urlset" || len(result.Pages) == 0 {
				t.Fatalf("expected an image URL set at %s", shard.Location)
			}
			for _, page := range result.Pages {
				if _, seen := actual[page.Location]; seen {
					t.Fatalf("duplicate page %s in the sitemap", page.Location)
				}
				if len(page.Images) == 0 {
					t.Fatalf("page %s has no sitemap images", page.Location)
				}
				for _, image := range page.Images {
					actual[page.Location] = append(actual[page.Location], image.Location)
				}
				slices.Sort(actual[page.Location])
			}
		}
		if !maps.EqualFunc(actual, expected, func(got, want []string) bool {
			ordered := slices.Clone(want)
			slices.Sort(ordered)
			return slices.Equal(got, ordered)
		}) {
			t.Fatalf("image sitemap lists %v, want %v", actual, expected)
		}
		return links
	}
	head, body := request(first, http.MethodHead, indexURL, "", http.StatusOK)
	if len(body) != 0 || !strings.HasPrefix(head.Get("Content-Type"), "application/xml") {
		t.Fatal("image sitemap HEAD did not preserve XML headers and omit the body")
	}
	for _, private := range []string{adminOrigin, previewOrigin} {
		request(first, http.MethodGet, private+indexPath, "", http.StatusNotFound)
	}

	cover := importTestCover(t, ctx, writer, dir, site, uuid.Nil, 48, 24)
	inline := importTestCover(t, ctx, writer, dir, site, uuid.Nil, 32, 16)
	photo := importTestCover(t, ctx, writer, dir, site, uuid.Nil, 24, 12)
	next := importTestCover(t, ctx, writer, dir, site, uuid.Nil, 60, 30)
	for _, version := range []uuid.UUID{cover.ID, next.ID} {
		check(downloads.PrepareFeaturedImage(ctx, dir, writer, site, version))
	}
	for _, version := range []uuid.UUID{inline.ID, photo.ID} {
		check(downloads.PrepareInlineImage(ctx, dir, writer, site, version))
	}
	bodyFor := func(policy string) []byte {
		return fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[{"type":"core.image","id":"%s","version":1,"attrs":{"version_id":"%s","alt":"A field photograph","caption":"Field work"}}],"seo":%s}`,
			uuid.New(), inline.ID, policy)
	}
	values := func() []storage.FieldValue {
		return []storage.FieldValue{{ID: uuid.New(), FieldID: gallery, Kind: "reference", State: "scalar", Reference: &photo.ID}}
	}
	create := func(slug, policy string) storage.Snapshot {
		t.Helper()
		draft, err := writer.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
			Locale: "en", Title: slug, Slug: slug, Body: bodyFor(policy), Values: values(),
			FeaturedImageVersionID: &cover.ID, CanSelectPrivateMedia: true})
		check(err)
		return draft
	}
	publish := func(draft storage.Snapshot, hostID uuid.UUID, path, visibility string) {
		t.Helper()
		_, err := writer.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site,
			ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}, HostID: hostID, Revision: draft.Revision, Path: path, Visibility: visibility})
		check(err)
	}
	const original, moved = "/en/first-edition", "/en/second-edition"
	draft := create("original", "{}")
	featuredURL := origin + content.FeaturedImagePath(draft.ContentID, cover.ID, content.JPEGRendition)
	inlineURL := origin + content.InlineImagePath(draft.ContentID, inline.ID, content.JPEGRendition)
	galleryURL := origin + content.GalleryImagePath(draft.ContentID, photo.ID, content.JPEGRendition)
	newURL := origin + content.FeaturedImagePath(draft.ContentID, next.ID, content.JPEGRendition)
	assertSitemap(second, origin, nil)
	request(second, http.MethodGet, featuredURL, "", http.StatusNotFound)
	publish(create("private", "{}"), host, "/en/private", "private")
	publish(create("noindex", `{"noindex":true}`), host, "/en/no-index", "public")
	publish(create("noimageindex", `{"noimageindex":true}`), host, "/en/no-image-index", "public")
	foreign := create("foreign", "{}")
	publish(foreign, otherHost, "/en/other-host", "public")
	assertSitemap(second, origin, nil)
	assertSitemap(other, otherOrigin, map[string][]string{otherOrigin + "/en/other-host": {
		otherOrigin + content.FeaturedImagePath(foreign.ContentID, cover.ID, content.JPEGRendition), otherOrigin + content.InlineImagePath(foreign.ContentID, inline.ID, content.JPEGRendition),
		otherOrigin + content.GalleryImagePath(foreign.ContentID, photo.ID, content.JPEGRendition)}})
	head, _ = request(second, http.MethodGet, origin+"/en/no-image-index", "", http.StatusOK)
	if !strings.Contains(head.Get("X-Robots-Tag"), "noimageindex") {
		t.Fatal("public article lost its image indexing directive")
	}

	publish(draft, host, original, "public")
	assertSitemap(second, origin, map[string][]string{origin + original: {featuredURL, inlineURL, galleryURL}})
	textOnly := start(reader, host, origin, "")
	_, robots = request(textOnly, http.MethodGet, origin+"/robots.txt", "", http.StatusOK)
	if strings.Contains(string(robots), indexPath) {
		t.Fatal("server without a private file store advertised an image sitemap")
	}
	request(textOnly, http.MethodGet, indexURL, "", http.StatusNotFound)
	imageTags := make(map[string]string)
	for _, address := range []string{featuredURL, inlineURL, galleryURL} {
		head, body := request(second, http.MethodGet, address, "", http.StatusOK)
		_, err := jpeg.DecodeConfig(bytes.NewReader(body))
		check(err)
		if head.Get("Content-Type") != "image/jpeg" || head.Get("ETag") == "" || bytes.Contains(body, []byte(featuredSourceMarker)) {
			t.Fatalf("discovered URL %s did not serve the approved JPEG", address)
		}
		imageTags[address] = head.Get("ETag")
	}
	status, err := writer.ContentStatus(ctx, site, draft.ContentID)
	check(err)
	edit, err := writer.SaveDraft(ctx, storage.SaveDraftInput{ContentID: draft.ContentID, TypeID: kind, EditorID: actor,
		ExpectedVersion: status.Version, Title: "Second edition", Slug: "second-edition", Body: bodyFor("{}"), Values: values(),
		FeaturedImageVersionID: &next.ID, CanSelectPrivateMedia: true})
	check(err)
	assertSitemap(second, origin, map[string][]string{origin + original: {featuredURL, inlineURL, galleryURL}})
	request(second, http.MethodGet, newURL, "", http.StatusNotFound)
	publish(edit, host, moved, "public")
	head, _ = request(second, http.MethodGet, origin+original, "", http.StatusPermanentRedirect)
	if head.Get("Location") != origin+moved {
		t.Fatalf("renamed page redirected to %s", head.Get("Location"))
	}
	movedImages := map[string][]string{origin + moved: {newURL, inlineURL, galleryURL}}
	assertSitemap(second, origin, movedImages)
	request(second, http.MethodGet, featuredURL, imageTags[featuredURL], http.StatusNotFound)
	head, _ = request(second, http.MethodGet, newURL, "", http.StatusOK)
	newTag := head.Get("ETag")
	assertPageSitemap := func() {
		t.Helper()
		index := read(second, origin+"/sitemap.xml")
		for _, shard := range index.Shards {
			for _, page := range read(second, shard.Location).Pages {
				if page.Location == origin+moved {
					return
				}
			}
		}
		t.Fatal("ordinary sitemap lost the live page")
	}
	setImagePolicy := func(policy string) storage.Snapshot {
		t.Helper()
		current, err := writer.ContentStatus(ctx, site, draft.ContentID)
		check(err)
		updated, err := writer.SaveDraft(ctx, storage.SaveDraftInput{ContentID: draft.ContentID, TypeID: kind, EditorID: actor,
			ExpectedVersion: current.Version, Title: "Second edition", Slug: "second-edition", Body: bodyFor(policy),
			Values: values(), FeaturedImageVersionID: &next.ID, CanSelectPrivateMedia: true})
		check(err)
		return updated
	}
	// A policy change takes effect with the published revision and only changes image discovery.
	restricted := setImagePolicy(`{"noimageindex":true}`)
	assertSitemap(second, origin, movedImages)
	assertPageSitemap()
	publish(restricted, host, moved, "public")
	assertSitemap(second, origin, nil)
	assertPageSitemap()
	request(second, http.MethodGet, newURL, "", http.StatusOK)
	cleared := setImagePolicy("{}")
	assertSitemap(second, origin, nil)
	assertPageSitemap()
	publish(cleared, host, moved, "public")
	links := assertSitemap(second, origin, movedImages)
	assertPageSitemap()

	check(writer.SetInlineRendition(ctx, site, photo.ID, nil))
	request(second, http.MethodGet, galleryURL, imageTags[galleryURL], http.StatusNotFound)
	assertSitemap(second, origin, map[string][]string{origin + moved: {newURL, inlineURL}})
	status, err = writer.ContentStatus(ctx, site, draft.ContentID)
	check(err)
	check(writer.Unpublish(ctx, storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: status.Version}))
	assertSitemap(second, origin, nil)
	for _, link := range links {
		if stale := read(second, link); len(stale.Pages) != 0 {
			t.Fatalf("previously discovered shard %s retained withdrawn URLs", link)
		}
	}
	request(second, http.MethodGet, newURL, newTag, http.StatusNotFound)
	request(second, http.MethodGet, inlineURL, imageTags[inlineURL], http.StatusNotFound)
	request(second, http.MethodGet, origin+moved, "", http.StatusNotFound)
}
