package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestPublicSiteSEOContract renders a published article through the site
// handler with the desk SEO section's settings: per-type title and
// description, the default social image and its public route, the X account
// and the organization's profiles.
func TestPublicSiteSEOContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || engine == "" || dsn == "" {
		t.Skip("public site SEO requires a disposable SQL database")
	}
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	check(err)
	t.Cleanup(func() { store.Close() })
	site, host, guide, note := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	withoutClosingSlash(t, store, site)
	check(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: guide, Namespace: "library", Key: "guide", Label: "Guides"}))
	check(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: note, Namespace: "library", Key: "note", Label: "Notes"}))
	actor, err := access.New(store).CreateUser(ctx, site, "seo-section-admin", uuid.NewString(), access.Admin, "", true)
	check(err)

	files := t.TempDir()
	image := []byte("public social image rendition")
	sum := sha256.Sum256(image)
	digest := hex.EncodeToString(sum[:])
	check(os.WriteFile(filepath.Join(files, digest), image, 0o600))
	register := func(name string, public bool) uuid.UUID {
		t.Helper()
		version, err := store.RegisterPrivateFileVersion(ctx, site, storage.PrivateFileVersion{
			Name: name, Size: int64(len(image)), ContentType: "image/jpeg", Checksum: digest})
		check(err)
		if public {
			check(store.SetFeaturedRendition(ctx, site, version.ID,
				&storage.FeaturedRendition{Checksum: digest, Size: int64(len(image)), Width: 1200, Height: 630, MediaType: "image/jpeg"}))
		}
		return version.ID
	}
	social, private := register("share.jpg", true), register("private-logo.jpg", false)

	settings := content.SiteSEO{
		TitlePattern: "{title} | Library", Description: "Site default",
		Types:     map[string]content.TypeSEO{"guide": {TitlePattern: "{title} guide | Library", Description: "Guide default"}},
		XUsername: "library_news", SocialImage: social.String(),
		OrganizationName: "Library", OrganizationURL: "https://library.example/",
		OrganizationSameAs: []string{"https://social.example/library"},
	}
	logo := settings
	logo.OrganizationLogo = private.String()
	if _, err := store.SetSiteSEOSettings(ctx, site, 0, logo); !errors.Is(err, storage.ErrSiteSEOImageUnavailable) {
		t.Fatalf("an image without a public rendition was accepted: %v", err)
	}
	saved, err := store.SetSiteSEOSettings(ctx, site, 0, settings)
	check(err)
	normalized := settings
	normalized.Types = map[string]content.TypeSEO{"guide": settings.Types["guide"], "note": {}}
	if same, err := store.SetSiteSEOSettings(ctx, site, saved.Version, normalized); err != nil || same.Version != saved.Version {
		t.Fatalf("an empty type entry changed the settings: %+v, %v", same, err)
	}

	publish := func(kind uuid.UUID, title, slug, path string) {
		t.Helper()
		draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
			Locale: "en", Title: title, Slug: slug, Body: json.RawMessage(`[]`)})
		check(err)
		_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site,
			ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}, HostID: host,
			Revision: draft.Revision, Path: path, Visibility: "public"})
		check(err)
	}
	publish(guide, "Water", "water", "/en/guides/water")
	publish(note, "Stone", "stone", "/en/notes/stone")

	const public = "https://public.example"
	handler, err := siteHandler(ctx, site, host, store, siteConfig{public: public, admin: "https://desk.example",
		preview: "https://preview.example", themesDir: t.TempDir(), privateFiles: files})
	check(err)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	get := func(path string, want int) (http.Header, string) {
		t.Helper()
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+path, nil)
		check(err)
		request.Host = strings.TrimPrefix(public, "https://")
		response, err := server.Client().Do(request)
		check(err)
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		check(err)
		if response.StatusCode != want {
			t.Fatalf("GET %s: status %d, want %d", path, response.StatusCode, want)
		}
		return response.Header, string(body)
	}
	imageURL := public + content.SiteImagePath(social.String())
	_, water := get("/en/guides/water", http.StatusOK)
	for _, want := range []string{
		`<title>Water guide | Library</title>`, `name="description" content="Guide default"`,
		`property="og:image" content="` + imageURL + `"`, `name="twitter:card" content="summary_large_image"`,
		`name="twitter:site" content="@library_news"`, `"sameAs":["https://social.example/library"]`,
	} {
		if !strings.Contains(water, want) {
			t.Errorf("guide head lacks %s", want)
		}
	}
	_, stone := get("/en/notes/stone", http.StatusOK)
	if !strings.Contains(stone, `<title>Stone | Library</title>`) || !strings.Contains(stone, `name="description" content="Site default"`) {
		t.Error("a type without its own defaults did not use the site-wide ones")
	}
	header, served := get(content.SiteImagePath(social.String()), http.StatusOK)
	if served != string(image) || header.Get("Content-Type") != "image/jpeg" || header.Get("ETag") != `"`+digest+`"` {
		t.Fatal("the social image route did not serve the public rendition")
	}
	get(content.SiteImagePath(private.String()), http.StatusNotFound)
	get(content.SiteImagePath(strings.ToUpper(social.String())), http.StatusNotFound)

	cleared := settings
	cleared.SocialImage = ""
	_, err = store.SetSiteSEOSettings(ctx, site, saved.Version, cleared)
	check(err)
	get(content.SiteImagePath(social.String()), http.StatusNotFound)
	if _, water = get("/en/guides/water", http.StatusOK); strings.Contains(water, "og:image") || !strings.Contains(water, `name="twitter:card" content="summary"`) {
		t.Fatal("the page kept the removed social image")
	}

	// Per-type robots and schema, title placeholders, verification tags and
	// the site's robots.txt rules.
	typed := cleared
	typed.TitlePattern, typed.TitleSeparator = "{title} {sep} {site}", "|"
	typed.Types = map[string]content.TypeSEO{
		"guide": {Description: "Guide default", SchemaType: content.SchemaBlogPosting},
		"note":  {Robots: content.TypeRobots{NoIndex: true, NoArchive: true}},
	}
	typed.Verification = map[string]string{"google": "google-code_1", "bing": "BING0123"}
	typed.RobotsTxt = "User-agent: *\nDisallow: /drafts/"
	_, err = store.SetSiteSEOSettings(ctx, site, saved.Version+1, typed)
	check(err)
	header, stone = get("/en/notes/stone", http.StatusOK)
	if header.Get("X-Robots-Tag") != "noindex, follow, noarchive" || !strings.Contains(stone, `<meta name="robots" content="noindex, follow, noarchive">`) {
		t.Errorf("a noindex type lacks its directives: %q %s", header.Get("X-Robots-Tag"), stone)
	}
	header, water = get("/en/guides/water", http.StatusOK)
	for _, want := range []string{`<title>Water</title>`, `"@type":"BlogPosting"`,
		`<meta name="google-site-verification" content="google-code_1">`, `<meta name="msvalidate.01" content="BING0123">`} {
		if !strings.Contains(water, want) {
			t.Errorf("guide head lacks %s: %s", want, water)
		}
	}
	if header.Get("X-Robots-Tag") != "" {
		t.Errorf("an indexable type sent X-Robots-Tag %q", header.Get("X-Robots-Tag"))
	}
	if _, archive := get("/_pressprout/en/archive", http.StatusOK); !strings.Contains(archive, `<meta name="google-site-verification" content="google-code_1">`) {
		t.Errorf("the archive head lacks the verification tags: %s", archive)
	}
	_, robots := get("/robots.txt", http.StatusOK)
	if !strings.HasPrefix(robots, "User-agent: *\nDisallow: /drafts/\n\nSitemap: "+public+"/sitemap.xml\n") {
		t.Errorf("robots.txt does not start with the site's rules and the sitemap: %q", robots)
	}
	_, shard := get("/sitemap.xml", http.StatusOK)
	if strings.Contains(shard, "/en/notes/stone") {
		t.Errorf("the sitemap lists a noindex type: %s", shard)
	}
}
