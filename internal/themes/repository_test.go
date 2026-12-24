package themes

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
)

func TestManifestRejectsAmbiguousRelease(t *testing.T) {
	for _, body := range []string{
		`{"id":"one","id":"two","version":"1.0.0","theme_api":"1.0.0"}`,
		`{"ID":"one","version":"1.0.0","theme_api":"1.0.0"}`,
		`{"id":"one","version":"1.0.0","theme_api":"1.0.0"}{}`,
	} {
		if _, err := parseManifest(map[string][]byte{"theme.json": []byte(body)}); err == nil {
			t.Fatal("accepted ambiguous theme release")
		}
	}
}

func TestStarterRelease(t *testing.T) {
	repo := newTestRepository(t)
	parentSource := filepath.Join("..", "..", "themes", "starter")
	childSource := filepath.Join("..", "..", "themes", "starter-child")
	if _, err := repo.Install(childSource); err == nil {
		t.Fatal("installed a child without its exact parent")
	}
	parent, err := repo.Install(parentSource)
	if err != nil {
		t.Fatal(err)
	}
	child, err := repo.Install(childSource)
	if err != nil {
		t.Fatal(err)
	}
	if child.Parent == nil || *child.Parent != parent.Reference {
		t.Fatalf("got parent %v, want %+v", child.Parent, parent.Reference)
	}
	r, err := repo.Load(child.Reference)
	if err != nil {
		t.Fatal(err)
	}
	var html bytes.Buffer
	err = r.Render(&html, rendering.Page{
		Title: "Польовий довідник", TypeKey: "resource", Locale: "uk",
		Body: []byte(`[{"type":"paragraph","text":"Текст статті"}]`),
	})
	if err != nil {
		t.Fatal(err)
	}
	cssURL := assetURL(parent.Reference, "reading-css")
	for _, part := range []string{`<html lang="uk">`, `<main class="resource">`, "Польовий довідник", "Текст статті", cssURL} {
		if !strings.Contains(html.String(), part) {
			t.Errorf("page lacks %q", part)
		}
	}

	// Both the type override and the generic entry must preserve the native
	// article structure when a site switches to the starter child.
	image := uuid.New()
	for _, typeKey := range []string{"resource", "book"} {
		html.Reset()
		err := r.Render(&html, rendering.Page{
			Title: "Notes", TypeKey: typeKey, Locale: "en", FeaturedImageURL: "/media/cover.jpg",
			PreparedBlocks: []content.Block{
				{Type: "list", List: &content.List{ID: "notes", Ordered: true, Items: []content.ListItem{
					{ID: "first", Runs: []content.Run{{Text: "First", Bold: true}}},
				}}},
				{ID: "photo", Type: "image", ImageVersionID: image, Alt: "A heron", Caption: "Wetland"},
				{ID: "module", Type: "library.resource-summary", URL: "/en/guide", Text: "Guide"},
			},
			InlineImages: map[uuid.UUID]content.BlockImage{image: {URL: "/media/heron.jpg", Width: 1280, Height: 800}},
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{`<ol id="notes">`, `<li id="first"><strong>First</strong>`, `src="/media/cover.jpg"`,
			`src="/media/heron.jpg" alt="A heron"`, "<figcaption>Wetland</figcaption>", `<a href="/en/guide">Guide</a>`} {
			if !strings.Contains(html.String(), want) {
				t.Errorf("%s starter page lost %s", typeKey, want)
			}
		}
	}

	assets := repo.AssetHandler()
	req := httptest.NewRequest(http.MethodGet, cssURL, nil)
	res := httptest.NewRecorder()
	assets.ServeHTTP(res, req)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), ".resource") ||
		res.Header().Get("Content-Type") != "text/css; charset=utf-8" ||
		res.Header().Get("X-Robots-Tag") != "noindex" ||
		!strings.Contains(res.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("invalid CSS response: %d %v %s", res.Code, res.Header(), res.Body.String())
	}
	for _, invalid := range []string{
		assetURL(child.Reference, "reading-css"),
		assetURL(parent.Reference, "reading.css"),
		assetURL(parent.Reference, "../theme.json"),
		assetURL(parent.Reference, "..%2ftheme.json"),
		strings.Replace(cssURL, parent.Digest, strings.Repeat("0", 64), 1),
	} {
		res := httptest.NewRecorder()
		assets.ServeHTTP(res, httptest.NewRequest(http.MethodGet, invalid, nil))
		if res.Code != http.StatusNotFound {
			t.Errorf("request %q returned %d", invalid, res.Code)
		}
	}
}

func TestAssetHandlerRobotsTag(t *testing.T) {
	repo := newTestRepository(t)
	release, err := repo.Install(writePackage(t, map[string]string{
		"theme.json": `{"id":"studio.robots","version":"1.0.0","theme_api":"1.0.0","assets":{"style":"assets/site.css","sprite":"assets/views.svg","card":"assets/card.jpg"}}`,
		"assets/site.css":  "body{}",
		"assets/views.svg": `<svg xmlns="http://www.w3.org/2000/svg"></svg>`,
		"assets/card.jpg":  "\xff\xd8\xff\xd9",
	}))
	if err != nil {
		t.Fatal(err)
	}
	assets := repo.AssetHandler()
	for _, tc := range []struct {
		name string
		want string
	}{
		{"style", "noindex"},
		{"sprite", "noindex"},
		{"card", ""},
	} {
		res := httptest.NewRecorder()
		assets.ServeHTTP(res, httptest.NewRequest(http.MethodGet, assetURL(release.Reference, tc.name), nil))
		if res.Code != http.StatusOK {
			t.Fatalf("%s: status %d", tc.name, res.Code)
		}
		if got := res.Header().Get("X-Robots-Tag"); got != tc.want {
			t.Errorf("%s: X-Robots-Tag = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSpecificityPrecedesInheritance(t *testing.T) {
	repo := newTestRepository(t)
	parent := writePackage(t, map[string]string{
		"theme.json":                     `{"id":"studio.parent","version":"1.0.0","theme_api":"1.0.0"}`,
		"templates/single-resource.html": "parent resource",
		"templates/single.html":          "parent single",
	})
	if _, err := repo.Install(parent); err != nil {
		t.Fatal(err)
	}
	child := writePackage(t, map[string]string{
		"theme.json":            `{"id":"studio.child","version":"1.0.0","theme_api":"^1.0.0","parent":{"id":"studio.parent","version":"1.0.0"}}`,
		"templates/single.html": "child single",
	})
	release, err := repo.Install(child)
	if err != nil {
		t.Fatal(err)
	}
	r, err := repo.Load(release.Reference)
	if err != nil {
		t.Fatal(err)
	}
	for typ, want := range map[string]string{"resource": "parent resource", "book": "child single"} {
		var html bytes.Buffer
		if err := r.Render(&html, rendering.Page{TypeKey: typ}); err != nil {
			t.Fatal(err)
		}
		if html.String() != want {
			t.Errorf("render %q produced %q, want %q", typ, html.String(), want)
		}
	}
	for typ, want := range map[string]string{
		"resource": "studio.parent@1.0.0/templates/single-resource.html",
		"book":     "studio.child@1.0.0/templates/single.html",
	} {
		if got := r.TemplateSource(r.TemplateName(typ)); got != want {
			t.Errorf("article source for %q: %q, want %q", typ, got, want)
		}
	}
}

func TestArchiveThemeInheritance(t *testing.T) {
	repo := newTestRepository(t)
	parent := writePackage(t, map[string]string{
		"theme.json": `{"id":"archive-parent","version":"1.0.0","theme_api":"1.0.0","entrypoints":["taxonomy-category-trails","archive"]}`,
		"templates/taxonomy-category-trails.html": `parent trails: {{template "partials/title.html" .}}`,
		"templates/taxonomy-tag.html":             "parent tag",
		"templates/archive.html":                  "parent archive",
		"partials/title.html":                     "{{.Archive.Title}}",
	})
	if _, err := repo.Install(parent); err != nil {
		t.Fatal(err)
	}
	child := writePackage(t, map[string]string{
		"theme.json":                       `{"id":"archive-child","version":"1.0.0","theme_api":"1.0.0","entrypoints":["taxonomy-category","archive"],"parent":{"id":"archive-parent","version":"1.0.0"}}`,
		"templates/taxonomy-category.html": "child category",
		"templates/archive.html":           "child archive",
		"partials/title.html":              "child {{.Content.Title}}",
	})
	release, err := repo.Install(child)
	if err != nil {
		t.Fatal(err)
	}
	r, err := repo.Load(release.Reference)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ kind, slug, want, source string }{
		{"category", "trails", "parent trails: child Journal", "archive-parent@1.0.0/templates/taxonomy-category-trails.html"},
		{"category", "woodland", "child category", "archive-child@1.0.0/templates/taxonomy-category.html"},
		{"tag", "trails", "parent tag", "archive-parent@1.0.0/templates/taxonomy-tag.html"},
		{"", "", "child archive", "archive-child@1.0.0/templates/archive.html"},
	} {
		var html bytes.Buffer
		page := rendering.ArchivePage{Title: "Journal", Taxonomy: test.kind, TermSlug: test.slug}
		err := r.RenderArchive(&html, page)
		if err != nil || html.String() != test.want {
			t.Errorf("render %q/%q produced %q, want %q, error %v", test.kind, test.slug, html.String(), test.want, err)
		}
		if got := r.TemplateSource(r.ArchiveTemplateName(page)); got != test.source {
			t.Errorf("archive source for %q/%q: %q, want %q", test.kind, test.slug, got, test.source)
		}
	}
}

func TestDiscussionThemeInheritance(t *testing.T) {
	repo := newTestRepository(t)
	parent := writePackage(t, map[string]string{
		"theme.json":                `{"id":"discussion-parent","version":"1.0.0","theme_api":"1.0.0","entrypoints":["discussion"]}`,
		"templates/discussion.html": `{{template "partials/title.html" .}} <a href="{{.Discussion.ArticleURL}}">Article</a>{{range .Discussion.Items}} <p>{{.Body}}</p>{{end}}`,
		"partials/title.html":       `Parent {{.Discussion.Title}}`,
	})
	if _, err := repo.Install(parent); err != nil {
		t.Fatal(err)
	}
	child := writePackage(t, map[string]string{
		"theme.json":          `{"id":"discussion-child","version":"1.0.0","theme_api":"1.0.0","parent":{"id":"discussion-parent","version":"1.0.0"}}`,
		"partials/title.html": `Child {{.Discussion.Title}}`,
	})
	release, err := repo.Install(child)
	if err != nil {
		t.Fatal(err)
	}
	theme, err := repo.Load(release.Reference)
	if err != nil {
		t.Fatal(err)
	}
	if got := theme.TemplateSource(theme.DiscussionTemplateName()); got != "discussion-parent@1.0.0/templates/discussion.html" {
		t.Fatalf("discussion template source = %q", got)
	}
	var rendered bytes.Buffer
	page := rendering.DiscussionPage{Locale: "en", Title: "Story", ArticleURL: "https://example.com/en/story",
		Items: []rendering.DiscussionItem{{Body: "<em>WordPress text</em>"}}}
	if err := theme.RenderDiscussion(&rendered, page); err != nil {
		t.Fatal(err)
	}
	const want = `Child Story <a href="https://example.com/en/story">Article</a> <p>&lt;em&gt;WordPress text&lt;/em&gt;</p>`
	if got := rendered.String(); got != want {
		t.Fatalf("discussion output = %q, want %q", got, want)
	}
}

func TestNotFoundThemeEntrypointOverlay(t *testing.T) {
	repo := newTestRepository(t)
	root, err := os.OpenRoot(repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	build := func(files map[string][]byte) snapshot {
		t.Helper()
		manifest, err := parseManifest(files)
		if err != nil {
			t.Fatal(err)
		}
		result, err := buildSnapshot(root, manifest, files, map[identity]bool{manifest.identity: true})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	parent := build(map[string][]byte{
		"theme.json":         []byte(`{"id":"missing-parent","version":"1.0.0","theme_api":"1.0.0","entrypoints":["404"]}`),
		"templates/404.html": []byte(`parent {{.NotFound.Title}}`),
	})
	if _, err := parent.compile(); err != nil {
		t.Fatal(err)
	}
	if err := repo.writeRelease(root, parent); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		"theme.json":           []byte(`{"id":"missing-child","version":"1.0.0","theme_api":"1.0.0","entrypoints":["404","index"],"parent":{"id":"missing-parent","version":"1.0.0"}}`),
		"templates/index.html": []byte("index"),
	}
	if !isPackageFile("templates/404.html") {
		t.Fatal("package reader does not accept the 404 entry")
	}
	for _, owner := range []string{"missing-parent", "missing-child"} {
		if owner == "missing-child" {
			files["templates/404.html"] = []byte(`child {{.Content.Title}}`)
		}
		child := build(files)
		r, err := child.compile()
		if err != nil {
			t.Fatal(err)
		}
		if source := r.TemplateSource(r.NotFoundTemplateName()); source != owner+"@1.0.0/templates/404.html" {
			t.Fatalf("wrong winning 404 source: %q", source)
		}
		var html bytes.Buffer
		if err := r.RenderNotFound(&html, "en", builtinmodules.Set{}); err != nil || html.String() != strings.TrimPrefix(owner, "missing-")+" Page not found" {
			t.Fatalf("wrong winning bytes for %s: %s, %v", owner, &html, err)
		}
	}
}

func TestManagedLegacyArticleIndex(t *testing.T) {
	repo := newTestRepository(t)
	release, err := repo.Install(writePackage(t, map[string]string{
		"theme.json":           `{"id":"legacy-index","version":"1.0.0","theme_api":"1.0.0","entrypoints":["index"]}`,
		"templates/index.html": `{{with index .Content.Blocks 0}}{{.Text}}{{end}}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	r, err := repo.Load(release.Reference)
	if err != nil {
		t.Fatal(err)
	}
	var html bytes.Buffer
	if err := r.Render(&html, rendering.Page{Body: []byte(`[{"type":"paragraph","text":"first"}]`)}); err != nil || html.String() != "first" {
		t.Fatalf("legacy index unavailable for articles: %q, %v", &html, err)
	}
	page := rendering.ArchivePage{Title: "Archive", Locale: "en", Items: []rendering.ArchiveItem{{Title: "first", URL: "https://example.com/first"}}}
	html.Reset()
	if err := r.RenderArchive(&html, page); err != nil || !strings.Contains(html.String(), "https://example.com/first") {
		t.Fatalf("archive fallback failed: %q, %v", &html, err)
	}
	html.Reset()
	if err := r.RenderNotFound(&html, "en", builtinmodules.Set{}); err != nil || !strings.Contains(html.String(), "Page not found") {
		t.Fatalf("404 fallback failed: %q, %v", &html, err)
	}
}

func TestInstallReusesIdenticalReleaseAndRejectsChanges(t *testing.T) {
	repo := newTestRepository(t)
	source := writePackage(t, map[string]string{
		"theme.json":            `{"id":"studio.example","version":"1.0.0","theme_api":"1.0.0"}`,
		"templates/single.html": "valid",
	})
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < cap(errs); i++ {
		wg.Go(func() {
			_, err := repo.Install(source)
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	ref := Reference{ID: "studio.example", Version: "1.0.0"}
	release, err := repo.Validate(ref)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "templates", "single.html"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Install(source); err == nil {
		t.Fatal("overwrote an installed release")
	}
	file := filepath.Join(repo.dir, ref.ID, ref.Version, "package", "templates", "single.html")
	if err := os.WriteFile(file, []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Load(release.Reference); err == nil {
		t.Fatal("loaded a tampered release")
	}
	if _, err := repo.Validate(ref); err == nil {
		t.Fatal("validated a tampered release without a caller-supplied digest")
	}
}

func TestInstallRejectsInvalidPackages(t *testing.T) {
	const valid = `{"id":"studio.example","version":"1.0.0","theme_api":"1.0.0"}`
	for _, tc := range []struct {
		name     string
		manifest string
		file     string
		body     string
	}{
		{"invalid id", `{"id":"../example","version":"1.0.0","theme_api":"1.0.0"}`, "", ""},
		{"incompatible API", `{"id":"studio.example","version":"1.0.0","theme_api":"^2.0.0"}`, "", ""},
		{"future caret minimum", `{"id":"studio.example","version":"1.0.0","theme_api":"^1.0.1"}`, "", ""},
		{"exact API mismatch", `{"id":"studio.example","version":"1.0.0","theme_api":"1.0.1"}`, "", ""},
		{"nonstable API", `{"id":"studio.example","version":"1.0.0","theme_api":"1.0.0+build"}`, "", ""},
		{"parent range", `{"id":"studio.example","version":"1.0.0","theme_api":"1.0.0","parent":{"id":"studio.parent","version":"^1.0.0"}}`, "", ""},
		{"self parent", `{"id":"studio.example","version":"1.0.0","theme_api":"1.0.0","parent":{"id":"studio.example","version":"1.0.0"}}`, "", ""},
		{"missing entrypoint", `{"id":"studio.example","version":"1.0.0","theme_api":"1.0.0","entrypoints":["index"]}`, "", ""},
		{"undeclared asset", valid, "assets/hidden.css", "body{}"},
		{"wrong checksum", `{"id":"studio.example","version":"1.0.0","theme_api":"1.0.0","checksums":{"templates/single.html":"wrong"}}`, "templates/single.html", "valid"},
		{"malformed template", valid, "templates/single.html", "{{if .Content.Title}}"},
		{"unknown asset helper", valid, "templates/single.html", `<link href="{{asset "missing"}}">`},
		{"oversized file", valid, "assets/large.css", strings.Repeat("x", maxFileBytes+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newTestRepository(t)
			files := map[string]string{"theme.json": tc.manifest}
			if tc.file != "" {
				files[tc.file] = tc.body
			}
			if _, err := repo.Install(writePackage(t, files)); err == nil {
				t.Fatal("installed an invalid package")
			}
		})
	}
}

func newTestRepository(t *testing.T) *Repository {
	t.Helper()
	repo, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func writePackage(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}
