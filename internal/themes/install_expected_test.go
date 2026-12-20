package themes

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/rendering"
)

const installExpectedManifest = `{"id":"studio.reviewed","version":"1.0.0","theme_api":"^1.0.0","entrypoints":["single"],"assets":{"site":"assets/site.css"},"tokens":{"accent":{"type":"color","label":"Accent","value":"#123456"}}}`

func TestInspectAndLoadLargeThemeCatalog(t *testing.T) {
	messages := make(map[string]string)
	for i := range 513 {
		messages[fmt.Sprintf("article.title%d", i)] = strings.Repeat("x", 520)
	}
	messages["article.title512"] = "Останній заголовок"
	raw, err := json.Marshal(messages)
	if err != nil {
		t.Fatal(err)
	}
	source := writePackage(t, map[string]string{
		"theme.json":            `{"id":"studio.translated","version":"1.0.0","theme_api":"1.0.0","default_locale":"uk"}`,
		"templates/single.html": `{{t .Locale "article.title512"}}`,
		"locales/en.json":       `{"article.title512":"Last title"}`,
		"locales/uk.json":       string(raw),
	})
	repo := newTestRepository(t)
	if _, err := repo.Inspect(source); err != nil {
		t.Fatal(err)
	}
	release, err := repo.Install(source)
	if err != nil {
		t.Fatal(err)
	}
	for _, load := range []func() (*rendering.Renderer, error){
		func() (*rendering.Renderer, error) { return repo.Load(release.Reference) },
		func() (*rendering.Renderer, error) { return rendering.Load(source) },
	} {
		r, err := load()
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		if err := r.Render(&out, rendering.Page{Locale: "uk"}); err != nil || out.String() != messages["article.title512"] {
			t.Fatalf("rendered %q: %v", out.String(), err)
		}
	}
}

func expectedSource(t *testing.T) string {
	t.Helper()
	return writePackage(t, map[string]string{
		"theme.json":            installExpectedManifest,
		"templates/single.html": `<link href="{{asset "site"}}" rel="stylesheet"><link href="{{asset "tokens"}}" rel="stylesheet"><h1>{{.Content.Title}}</h1><p>{{t .Locale "install.message"}}</p>`,
		"assets/site.css":       "h1{color:var(--theme-accent)}",
		"locales/en.json":       `{"install.message":"Reviewed edition"}`,
	})
}

func expectedTree(t *testing.T, directory string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(directory, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(directory, name)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			files[relative+"/"] = ""
			return nil
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		files[relative] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func expectedRepository(t *testing.T) *Repository {
	t.Helper()
	repo, err := Open(filepath.Join(t.TempDir(), "not-created", "repository"))
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func TestInstallExpectedUsesInspectionAndGeneratedTokens(t *testing.T) {
	repo := expectedRepository(t)
	source := expectedSource(t)
	before := expectedTree(t, source)
	report, err := repo.Inspect(source)
	if err != nil {
		t.Fatal(err)
	}
	installed, err := repo.InstallExpected(source, report.Release.Digest)
	if err != nil || !reflect.DeepEqual(installed, report.Release) {
		t.Fatalf("install %+v: %v; want %+v", installed, err, report.Release)
	}
	repeated, err := repo.InstallExpected(source, report.Release.Digest)
	if err != nil || repeated.Reference != installed.Reference {
		t.Fatalf("idempotent install: %+v %v", repeated, err)
	}
	if !reflect.DeepEqual(before, expectedTree(t, source)) {
		t.Fatal("inspection or pinned installation modified source")
	}
	renderer, err := repo.Load(installed.Reference)
	if err != nil {
		t.Fatal(err)
	}
	var html strings.Builder
	if err := renderer.Render(&html, rendering.Page{Locale: "en", Title: "Reviewed content"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"site", TokensAsset} {
		url := assetURL(installed.Reference, name)
		if !strings.Contains(html.String(), url) {
			t.Fatalf("render lacks reviewed asset %s", url)
		}
		code, body := serveAsset(t, repo, url)
		if code != http.StatusOK || body == "" {
			t.Fatalf("reviewed asset %s: %d %q", name, code, body)
		}
		if name == TokensAsset && !strings.Contains(body, "--theme-accent: #123456;") {
			t.Fatal("generated token CSS differs")
		}
	}
}

func TestInstallExpectedRejectsBeforeFilesystemEffects(t *testing.T) {
	for _, expected := range []string{"", strings.Repeat("a", 63), strings.Repeat("A", 64), strings.Repeat("g", 64), strings.Repeat("a", 64) + "\n"} {
		t.Run("invalid-"+expected, func(t *testing.T) {
			repo := expectedRepository(t)
			if _, err := repo.InstallExpected("source-does-not-exist", expected); err == nil || !strings.Contains(err.Error(), "expected-digest") {
				t.Fatalf("invalid pin: %v", err)
			}
			if _, err := repo.InstallStarterExpected(expected); err == nil || !strings.Contains(err.Error(), "expected-digest") {
				t.Fatalf("invalid starter pin: %v", err)
			}
			if _, err := os.Stat(filepath.Dir(repo.dir)); !os.IsNotExist(err) {
				t.Fatal("invalid pin created repository parent")
			}
		})
	}
	for _, file := range []string{"theme.json", "templates/single.html", "assets/site.css", "locales/en.json", "token"} {
		t.Run(file, func(t *testing.T) {
			repo := expectedRepository(t)
			source := expectedSource(t)
			report, err := repo.Inspect(source)
			if err != nil {
				t.Fatal(err)
			}
			name := file
			if file == "token" {
				name = "theme.json"
			}
			data, err := os.ReadFile(filepath.Join(source, name))
			if err != nil {
				t.Fatal(err)
			}
			if file == "token" {
				data = []byte(strings.ReplaceAll(string(data), "#123456", "#654321"))
			} else {
				data = append(data, '\n')
			}
			if err := os.WriteFile(filepath.Join(source, name), data, 0600); err != nil {
				t.Fatal(err)
			}
			before := expectedTree(t, source)
			if _, err := repo.InstallExpected(source, report.Release.Digest); !errors.Is(err, ErrExpectedDigestMismatch) {
				t.Fatalf("changed %s: %v", file, err)
			}
			if _, err := os.Stat(filepath.Dir(repo.dir)); !os.IsNotExist(err) {
				t.Fatal("mismatch created repository parent")
			}
			if !reflect.DeepEqual(before, expectedTree(t, source)) {
				t.Fatal("mismatch changed source")
			}
		})
	}
	t.Run("template-validation", func(t *testing.T) {
		repo := expectedRepository(t)
		source := expectedSource(t)
		if err := os.WriteFile(filepath.Join(source, "templates/single.html"), []byte(`{{unknownHelper}}`), 0600); err != nil {
			t.Fatal(err)
		}
		prepared, err := repo.preparedSnapshot(source)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := repo.InstallExpected(source, prepared.release.Digest); err == nil || !strings.Contains(err.Error(), "validate theme templates") {
			t.Fatalf("invalid template: %v", err)
		}
		if _, err := os.Stat(filepath.Dir(repo.dir)); !os.IsNotExist(err) {
			t.Fatal("invalid template created repository")
		}
	})
}

func TestInstallExpectedPinsParentClosure(t *testing.T) {
	parent := func(css string) string {
		return writePackage(t, map[string]string{
			"theme.json":            `{"id":"studio.parent","version":"1.0.0","theme_api":"^1.0.0","entrypoints":["single"],"assets":{"site":"assets/site.css"}}`,
			"templates/single.html": `<h1>{{.Content.Title}}</h1><link href="{{asset "site"}}" rel="stylesheet">`,
			"assets/site.css":       css,
		})
	}
	child := writePackage(t, map[string]string{"theme.json": `{"id":"studio.child","version":"1.0.0","theme_api":"^1.0.0","parent":{"id":"studio.parent","version":"1.0.0"}}`})
	first := newTestRepository(t)
	a, err := first.Install(parent("h1{color:red}"))
	if err != nil {
		t.Fatal(err)
	}
	report, err := first.Inspect(child)
	if err != nil || len(report.Parents) != 1 || report.Parents[0].Reference != a.Reference {
		t.Fatalf("parent report: %+v %v", report, err)
	}
	installed, err := first.InstallExpected(child, report.Release.Digest)
	if err != nil || installed.Reference != report.Release.Reference {
		t.Fatalf("child: %+v %v", installed, err)
	}
	second := newTestRepository(t)
	b, err := second.Install(parent("h1{color:blue}"))
	if err != nil || a.Digest == b.Digest {
		t.Fatalf("distinct parents: %+v %v", b, err)
	}
	before := expectedTree(t, second.dir)
	if _, err := second.InstallExpected(child, report.Release.Digest); !errors.Is(err, ErrExpectedDigestMismatch) {
		t.Fatalf("different verified parent: %v", err)
	}
	if !reflect.DeepEqual(before, expectedTree(t, second.dir)) {
		t.Fatal("parent mismatch changed repository")
	}
	missing := expectedRepository(t)
	if _, err := missing.InstallExpected(child, report.Release.Digest); err == nil {
		t.Fatal("missing parent accepted")
	}
	if _, err := os.Stat(filepath.Dir(missing.dir)); !os.IsNotExist(err) {
		t.Fatal("missing parent created repository")
	}
	corrupt := filepath.Join(second.dir, b.ID, b.Version, "package", "assets", "site.css")
	if err := os.WriteFile(corrupt, []byte("h1{color:pink}"), 0600); err != nil {
		t.Fatal(err)
	}
	before = expectedTree(t, second.dir)
	if _, err := second.InstallExpected(child, report.Release.Digest); err == nil {
		t.Fatal("corrupt parent accepted")
	}
	if !reflect.DeepEqual(before, expectedTree(t, second.dir)) {
		t.Fatal("corrupt parent rejection changed repository")
	}
}

func TestInstallExpectedPublishesOnlyPreparedMemory(t *testing.T) {
	repo := expectedRepository(t)
	source := expectedSource(t)
	prepared, err := repo.preparedSnapshot(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "assets/site.css"), []byte("changed after the validated snapshot was read"), 0600); err != nil {
		t.Fatal(err)
	}
	installed, err := repo.installExpectedSnapshot(prepared, prepared.release.Digest)
	if err != nil {
		t.Fatal(err)
	}
	code, body := serveAsset(t, repo, assetURL(installed.Reference, "site"))
	if code != 200 || body != "h1{color:var(--theme-accent)}" {
		t.Fatalf("installation reread source: %d %q", code, body)
	}
	// Even the new source's own pin cannot replace an installed immutable identity.
	current, err := repo.preparedSnapshot(source)
	if err != nil {
		t.Fatal(err)
	}
	before := expectedTree(t, repo.dir)
	if _, err := repo.InstallExpected(source, current.release.Digest); err == nil || !strings.Contains(err.Error(), "a different package is already installed") {
		t.Fatalf("immutable identity conflict: %v", err)
	}
	if !reflect.DeepEqual(before, expectedTree(t, repo.dir)) {
		t.Fatal("identity conflict changed installed bytes")
	}
}

func TestInstallStarterExpectedMatchesSourceInspection(t *testing.T) {
	repo := expectedRepository(t)
	report, err := repo.Inspect(filepath.Join("..", "..", "themes", "starter-1.4.0"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.InstallStarterExpected(strings.Repeat("0", 64)); !errors.Is(err, ErrExpectedDigestMismatch) {
		t.Fatalf("starter mismatch: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(repo.dir)); !os.IsNotExist(err) {
		t.Fatal("starter mismatch created repository")
	}
	installed, err := repo.InstallStarterExpected(report.Release.Digest)
	if err != nil || installed.Reference != report.Release.Reference {
		t.Fatalf("starter pin: %+v %v", installed, err)
	}
	if _, err := repo.InstallStarterExpected(report.Release.Digest); err != nil {
		t.Fatal(err)
	}
}
