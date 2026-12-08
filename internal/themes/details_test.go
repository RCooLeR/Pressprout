package themes

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/rendering"
)

// A minimal PNG signature with an empty body is enough: the host serves the
// declared bytes and never decodes them.
const fixturePNG = "\x89PNG\r\n\x1a\nfixture"

func TestReleaseDetailsDescribeChildThemes(t *testing.T) {
	repo := newTestRepository(t)
	parent, err := repo.Install(writePackage(t, map[string]string{
		"theme.json": `{"id":"studio.fieldnotes","version":"1.2.0","theme_api":"^1.0.0","name":"Field Notes","author":"Studio North",
			"description":"Calm pages for field journals.\nTwo columns on wide screens.","screenshot":"screenshot",
			"assets":{"screenshot":"assets/screenshot.png","site":"assets/site.css"},
			"layouts":{"brief":"Brief"},"navigation":{"single.html":"primary","archive.html":"primary"},
			"navigation_locations":{"primary":"Main menu","footer":"Footer links"}}`,
		"templates/single.html":       `<link href="{{asset "site"}}">single`,
		"templates/archive.html":      "archive",
		"templates/layout-brief.html": "brief",
		"partials/credits.html":       "credits",
		"locales/en.json":             `{}`,
		"assets/screenshot.png":       fixturePNG,
		"assets/site.css":             "body{}",
	}))
	if err != nil {
		t.Fatal(err)
	}
	child, err := repo.Install(writePackage(t, map[string]string{
		"theme.json": `{"id":"studio.fieldnotes-child","version":"1.0.0","theme_api":"^1.0.0","name":"Field Notes Child",
			"parent":{"id":"studio.fieldnotes","version":"1.2.0"},"entrypoints":["single-resource"],
			"navigation":{"single-resource.html":"trail-menu"},"navigation_locations":{"trail-menu":"Trail links","primary":"Site menu"}}`,
		"templates/single-resource.html": `{{template "partials/credits.html" .}}`,
		"locales/uk.json":                `{}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if child.Name != "Field Notes Child" || child.NavigationLocations["footer"] != "Footer links" || child.NavigationLocations["primary"] != "Site menu" {
		t.Fatalf("child release metadata: %+v", child)
	}

	details, err := repo.Details(child.Reference)
	if err != nil {
		t.Fatal(err)
	}
	if details.Name != "Field Notes Child" || details.Author != "" || details.Screenshot || details.Visual || details.DefaultLocale != "en" {
		t.Errorf("child description does not inherit identity: %+v", details)
	}
	if len(details.Parents) != 1 || details.Parents[0].Reference != parent.Reference || details.Parents[0].Name != "Field Notes" {
		t.Errorf("parents: %+v", details.Parents)
	}
	wantTemplates := []TemplateSource{
		{Name: "archive.html", Package: "studio.fieldnotes@1.2.0"},
		{Name: "layout-brief.html", Package: "studio.fieldnotes@1.2.0"},
		{Name: "single-resource.html", Package: "studio.fieldnotes-child@1.0.0"},
		{Name: "single.html", Package: "studio.fieldnotes@1.2.0"},
	}
	if !reflect.DeepEqual(details.Templates, wantTemplates) {
		t.Errorf("templates: %+v", details.Templates)
	}
	if !reflect.DeepEqual(details.Partials, []TemplateSource{{Name: "credits.html", Package: "studio.fieldnotes@1.2.0"}}) {
		t.Errorf("partials: %+v", details.Partials)
	}
	wantLocations := []NavigationLocation{
		{Location: "primary", Label: "Site menu", Templates: []string{"archive.html", "single.html"}},
		{Location: "trail-menu", Label: "Trail links", Templates: []string{"single-resource.html"}},
	}
	if !reflect.DeepEqual(details.Navigation, wantLocations) {
		t.Errorf("navigation: %+v", details.Navigation)
	}
	if !reflect.DeepEqual(details.Layouts, []LayoutDeclaration{{Key: "brief", Label: "Brief"}}) ||
		!reflect.DeepEqual(details.Locales, []string{"en", "uk"}) || !reflect.DeepEqual(details.Assets, []string{"screenshot", "site"}) {
		t.Errorf("layouts, locales or assets: %+v", details)
	}

	own, err := repo.Details(parent.Reference)
	if err != nil {
		t.Fatal(err)
	}
	if own.Name != "Field Notes" || own.Author != "Studio North" || !strings.Contains(own.Description, "\n") || !own.Screenshot || len(own.Parents) != 0 {
		t.Errorf("parent details: %+v", own)
	}
	data, contentType, err := repo.Screenshot(parent.Reference)
	if err != nil || contentType != "image/png" || !bytes.Equal(data, []byte(fixturePNG)) {
		t.Errorf("screenshot: %q %q %v", data, contentType, err)
	}
	if _, _, err := repo.Screenshot(child.Reference); !errors.Is(err, ErrScreenshotNotFound) {
		t.Errorf("a child without its own screenshot: %v", err)
	}
	stale := parent.Reference
	stale.Digest = strings.Repeat("0", 64)
	for _, ref := range []Reference{stale, {ID: "studio.missing", Version: "1.0.0", Digest: parent.Digest}, {ID: parent.ID, Version: parent.Version}} {
		if _, err := repo.Details(ref); !errors.Is(err, ErrReleaseNotFound) {
			t.Errorf("details for %+v: %v", ref, err)
		}
		if _, _, err := repo.Screenshot(ref); !errors.Is(err, ErrReleaseNotFound) {
			t.Errorf("screenshot for %+v: %v", ref, err)
		}
	}

	// Labels describe locations for the desk; rendering is unchanged.
	r, err := repo.Load(child.Reference)
	if err != nil {
		t.Fatal(err)
	}
	var html bytes.Buffer
	if err := r.Render(&html, rendering.Page{TypeKey: "resource"}); err != nil || html.String() != "credits" {
		t.Fatalf("child render: %q %v", html.String(), err)
	}
	if got := r.NavigationMenu("single-resource.html"); got != "trail-menu" {
		t.Errorf("child menu declaration: %q", got)
	}
}

func TestReleaseDetailsOfVisualDesigns(t *testing.T) {
	repo := newTestRepository(t)
	site := uuid.MustParse("019b0500-0000-7000-8000-000000000002")
	release, err := repo.InstallVisual(site, DefaultVisualDesign())
	if err != nil {
		t.Fatal(err)
	}
	details, err := repo.Details(release.Reference)
	if err != nil {
		t.Fatal(err)
	}
	if !details.Visual || details.Name != "" || details.Screenshot || len(details.Templates) != 2 || details.Navigation[0].Location != "primary" {
		t.Errorf("visual design details: %+v", details)
	}
}

func TestInstallRejectsInvalidThemeDescriptions(t *testing.T) {
	const base = `"id":"studio.example","version":"1.0.0","theme_api":"1.0.0"`
	for name, extra := range map[string]string{
		"blank name":                `"name":" "`,
		"untrimmed name":            `"name":"Example "`,
		"control in name":           `"name":"Ex\u0007ample"`,
		"multiline author":          `"author":"One\nTwo"`,
		"long name":                 `"name":"` + strings.Repeat("n", maxThemeNameLength+1) + `"`,
		"long description":          `"description":"` + strings.Repeat("d", maxThemeDescriptionLength+1) + `"`,
		"undeclared screenshot":     `"screenshot":"missing"`,
		"vector screenshot":         `"screenshot":"logo","assets":{"logo":"assets/logo.svg"}`,
		"stylesheet screenshot":     `"screenshot":"site","assets":{"site":"assets/site.css"}`,
		"invalid location key":      `"navigation_locations":{"Primary":"Main menu"}`,
		"blank location label":      `"navigation_locations":{"primary":""}`,
		"multiline location label":  `"navigation_locations":{"primary":"Main\nmenu"}`,
		"location labels as a list": `"navigation_locations":["primary"]`,
	} {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"theme.json": "{" + base + "," + extra + "}", "assets/logo.svg": "<svg/>", "assets/site.css": "body{}"}
			if !strings.Contains(extra, "logo.svg") {
				delete(files, "assets/logo.svg")
			}
			if !strings.Contains(extra, "site.css") {
				delete(files, "assets/site.css")
			}
			if _, err := newTestRepository(t).Install(writePackage(t, files)); err == nil {
				t.Fatal("installed an invalid description")
			}
		})
	}
}
