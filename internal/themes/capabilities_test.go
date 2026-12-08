package themes

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/rendering"
)

func TestThemeRequiredCapabilities(t *testing.T) {
	for _, required := range []string{
		`["content.translations","content.translations"]`, `["CONTENT.TRANSLATIONS"]`,
		`["unknown.contract"]`, `[""]`, `[null]`, `"content.fields"`,
	} {
		source := writePackage(t, map[string]string{"theme.json": `{"id":"requires","version":"1.0.0","theme_api":"1.0.0","requires":` + required + `}`})
		if _, err := newTestRepository(t).Install(source); err == nil {
			t.Fatalf("accepted unsupported or ambiguous capabilities: %s", required)
		}
	}
	capabilities := Capabilities()
	capabilities[0].ID = "modified"
	if err := validateRequirements([]string{"measurement.ga4-consent"}); err != nil {
		t.Fatal(err)
	}
	if err := validateRequirements([]string{"content.fields"}); err != nil {
		t.Fatal("caller modified host capabilities")
	}
}

func TestThemeInspectPreservesSourceAndRepository(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "not-created")
	repository, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	source := writePackage(t, map[string]string{
		"theme.json":            `{"id":"prepared","version":"1.0.0","theme_api":"1.0.0","requires":["design.tokens","content.translations"],"tokens":{"accent":{"type":"color","label":"Accent","value":"#123456"}}}`,
		"templates/single.html": `<html><body>{{range .Content.Translations}}<a lang="{{.Locale}}" href="{{.URL}}">{{.Label}}</a>{{end}}</body></html>`,
	})
	before, err := os.ReadFile(filepath.Join(source, "theme.json"))
	if err != nil {
		t.Fatal(err)
	}
	report, err := repository.Inspect(source)
	if err != nil || report.Installed || len(report.Parents) != 0 {
		t.Fatalf("inspect: %+v %v", report, err)
	}
	if _, err := os.Stat(directory); !os.IsNotExist(err) {
		t.Fatal("inspection created the repository")
	}
	if _, err := os.Stat(filepath.Join(source, TokensFile)); !os.IsNotExist(err) {
		t.Fatal("inspection wrote generated assets into source")
	}
	after, err := os.ReadFile(filepath.Join(source, "theme.json"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("inspection modified source manifest")
	}
	installed, err := repository.Install(source)
	if err != nil || !reflect.DeepEqual(installed, report.Release) {
		t.Fatalf("installation diverged from inspected source: %+v %v", installed, err)
	}
	report, err = repository.Inspect(source)
	if err != nil || !report.Installed {
		t.Fatalf("identical installed package: %+v %v", report, err)
	}
	renderer, err := repository.Load(installed.Reference)
	if err != nil {
		t.Fatal(err)
	}
	var html bytes.Buffer
	if err := renderer.Render(&html, rendering.Page{Locale: "en", Title: "Guide", Translations: []rendering.ArticleTranslation{{Locale: "uk", URL: "/uk/guide", Label: "Українська"}}}); err != nil || !strings.Contains(html.String(), `href="/uk/guide"`) {
		t.Fatalf("declared translation capability failed: %s %v", &html, err)
	}
	if err := os.WriteFile(filepath.Join(source, "templates", "single.html"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Inspect(source); err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatal("inspection accepted a conflicting immutable release")
	}
}

func TestThemeInspectExactParentsAndRequirements(t *testing.T) {
	repository := newTestRepository(t)
	parent, err := repository.Install(writePackage(t, map[string]string{
		"theme.json": `{"id":"parent","version":"1.0.0","theme_api":"1.0.0","requires":["content.translations","content.fields"]}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	source := writePackage(t, map[string]string{
		"theme.json": `{"id":"child","version":"1.0.0","theme_api":"1.0.0","requires":["content.translations","template.layouts"],"parent":{"id":"parent","version":"1.0.0"}}`,
	})
	report, err := repository.Inspect(source)
	if err != nil || len(report.Parents) != 1 || report.Parents[0].Reference != parent.Reference ||
		!reflect.DeepEqual(report.Release.Requires, []string{"content.fields", "content.translations", "template.layouts"}) {
		t.Fatalf("parent closure: %+v %v", report, err)
	}
	if _, err := repository.Validate(Reference{ID: "child", Version: "1.0.0"}); err == nil {
		t.Fatal("inspection installed child")
	}
	other := newTestRepository(t)
	if _, err := other.Inspect(source); err == nil {
		t.Fatal("inspection ignored missing exact parent")
	}
	// A retained parent's bytes are verified on each inspection, including its
	// own capabilities. A child cannot hide altered or unsupported parent data.
	file := filepath.Join(repository.dir, "parent", "1.0.0", "package", "theme.json")
	body, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, bytes.ReplaceAll(body, []byte("content.fields"), []byte("future.feature")), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Inspect(source); err == nil {
		t.Fatal("inspection ignored altered parent")
	}
}
