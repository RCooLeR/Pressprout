package storage_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// A caption set in the media library after an article's revision was published
// appears on the cached article page and its archive card without republishing:
// the texts are read from the media version at render time, not from the revision.
func TestCoverCaptionAfterPublicationHTTPContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || engine == "" || dsn == "" {
		t.Skip("cover caption contract requires a disposable SQL database")
	}
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	site, host, typ := uuid.New(), uuid.New(), uuid.New()
	actor, err := store.CreateSiteUser(ctx, site, "caption-owner", "fixture-verifier", storage.UserGrant{Role: "admin"}, true)
	must(err)
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "captions", Key: "post", Label: "Post"}))
	cover, err := store.RegisterPrivateFileVersion(ctx, site, storage.PrivateFileVersion{Checksum: strings.Repeat("a", 64), Size: 123, ContentType: "image/jpeg", Name: "hero-dog.jpg"})
	must(err)
	must(store.SetMediaEditorial(ctx, site, cover.ID, true))
	must(store.SetFeaturedRendition(ctx, site, cover.ID, &storage.FeaturedRendition{Checksum: strings.Repeat("b", 64), Size: 32, Width: 8, Height: 4, MediaType: "image/jpeg"}))
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Morning walk",
		Body: []byte(`[]`), FeaturedImageVersionID: &cover.ID, ReferenceScope: &storage.EditorialScope{SiteID: site, Reach: storage.LocaleReach("en")}})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version},
		HostID: host, Revision: draft.Revision, Path: "/en/walk", Visibility: "public"})
	must(err)
	_, err = store.SavePermalinkBases(ctx, site, 0, storage.PermalinkBases{TrailingSlash: new(false)})
	must(err)
	theme, err := rendering.LoadEntries(map[string]string{
		"single.html":  `<img alt="{{.Content.FeaturedImageAlt}}"><figcaption>{{.Content.FeaturedImageCaption}}</figcaption>`,
		"archive.html": `{{range .Archive.Items}}<p data-caption="{{.FeaturedImageCaption}}">{{.Title}}</p>{{end}}`,
	}, nil)
	must(err)
	handler, err := httpserver.NewCachedPublic(site, host, "https://public.example", store, func(_ context.Context, _ *storage.ThemeReference) (*rendering.Renderer, error) {
		return theme, nil
	}, httpserver.PublicCacheOptions{})
	must(err)
	server := httptest.NewServer(handler)
	defer server.Close()
	get := func(path string) (string, string) {
		t.Helper()
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+path, nil)
		must(err)
		request.Host = "public.example"
		response, err := server.Client().Do(request)
		must(err)
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		must(err)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("%s: HTTP %d", path, response.StatusCode)
		}
		return string(body), response.Header.Get("Cache-Status")
	}
	if body, _ := get("/en/walk"); body != `<img alt=""><figcaption></figcaption>` {
		t.Fatalf("before the caption: %q", body)
	}
	if body, status := get("/en/walk"); status != "Pressprout; hit" || !strings.Contains(body, "<figcaption></figcaption>") {
		t.Fatalf("the page was not cached: %q %q", status, body)
	}
	_, err = store.SetMediaTexts(ctx, site, cover.ID, "en", 0, "A dog on the porch", "Max after the morning walk")
	must(err)
	if body, status := get("/en/walk"); status == "Pressprout; hit" || body != `<img alt="A dog on the porch"><figcaption>Max after the morning walk</figcaption>` {
		t.Fatalf("after the caption: %q %q", status, body)
	}
	if body, _ := get("/_pressprout/en/archive/captions/post"); !strings.Contains(body, `data-caption="Max after the morning walk"`) {
		t.Fatalf("archive card: %q", body)
	}
}
