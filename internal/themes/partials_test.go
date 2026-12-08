package themes

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
)

func TestFlexiblePreviewSharesInheritedArticlePartial(t *testing.T) {
	repo := newTestRepository(t)
	parent, err := repo.Install(writePackage(t, map[string]string{
		"theme.json":                        `{"id":"flexible.parent","version":"1.0.0","theme_api":"1.0.0","default_locale":"en","assets":{"card-css":"assets/card.css"}}`,
		"templates/single.html":             `{{$locale := .Locale}}{{with index .Content.Fields "sections"}}{{range .Value}}{{with .Flexible}}{{if eq .Key "feature_card"}}{{template "partials/layout-feature_card.html" (flexibleRow $locale .)}}{{end}}{{end}}{{end}}{{end}}`,
		"partials/layout-feature_card.html": "parent",
		"partials/heading.html":             `{{renderField (index .Fields "heading")}}`,
		"assets/card.css":                   "article { color: navy; }",
		"locales/en.json":                   `{"card.prefix":"Card"}`,
		"locales/uk.json":                   `{"card.prefix":"Картка"}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	child, err := repo.Install(writePackage(t, map[string]string{
		"theme.json":                        `{"id":"flexible.child","version":"1.0.0","theme_api":"1.0.0","parent":{"id":"flexible.parent","version":"1.0.0"}}`,
		"partials/layout-feature_card.html": `<article data-layout="{{.Layout}}"><link rel="stylesheet" href="{{asset "card-css"}}"><h2>{{t .Locale "card.prefix"}} {{.Label}} {{template "partials/heading.html" .}}</h2></article>`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	r, err := repo.Load(child.Reference)
	if err != nil {
		t.Fatal(err)
	}
	row := content.FlexibleRow{Key: "feature_card", Label: "Feature", Fields: content.ThemeFields{
		"heading": {Kind: "text", State: "scalar", Value: "Research & writing"},
	}}
	var public, preview bytes.Buffer
	if err := r.Render(&public, rendering.Page{Locale: "uk", Fields: content.ThemeFields{
		"sections": {Kind: "container", State: "container", Value: []content.ThemeRow{{Flexible: &row}}},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := r.RenderFlexibleRow(&preview, "uk", row); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`data-layout="feature_card"`, assetURL(parent.Reference, "card-css"), "Картка Feature Research &amp; writing"} {
		if !strings.Contains(public.String(), want) {
			t.Fatalf("article missing %q: %s", want, &public)
		}
	}
	if !strings.Contains(preview.String(), "<main>"+public.String()+"</main>") {
		t.Fatalf("preview missing article partial output: %s", &preview)
	}
}

func TestInheritedPartialsRespectEntrySpecificity(t *testing.T) {
	repo := newTestRepository(t)
	parent, err := repo.Install(writePackage(t, map[string]string{
		"theme.json":                     `{"id":"studio.parent","version":"1.0.0","theme_api":"1.0.0"}`,
		"templates/single-resource.html": `specific:{{template "base" .}}{{define "base"}}{{template "partials/title.html" .}}{{end}}{{define "unused"}}{{template "partials/unused.html" .}}{{end}}`,
		"partials/title.html":            `{{define "partials/title.html"}}parent{{template "partials/credit.html" .}}{{end}}`,
		"partials/credit.html":           ":credit",
		"partials/unused.html":           "unused",
	}))
	if err != nil {
		t.Fatal(err)
	}
	child, err := repo.Install(writePackage(t, map[string]string{
		"theme.json":            `{"id":"studio.child","version":"1.0.0","theme_api":"1.0.0","parent":{"id":"studio.parent","version":"1.0.0"}}`,
		"templates/single.html": `general:{{template "partials/title.html" .}}`,
		"partials/title.html":   `child{{template "partials/credit.html" .}}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	grandchild, err := repo.Install(writePackage(t, map[string]string{
		"theme.json": `{"id":"studio.grandchild","version":"1.0.0","theme_api":"1.0.0","parent":{"id":"studio.child","version":"1.0.0"}}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		ref               Reference
		typ, want, source string
		packages, deps    []string
	}{
		{child.Reference, "resource", "specific:child:credit", "studio.parent@1.0.0/templates/single-resource.html",
			[]string{"studio.child@1.0.0", "studio.parent@1.0.0"},
			[]string{"studio.child@1.0.0/partials/title.html", "studio.parent@1.0.0/partials/credit.html"}},
		{child.Reference, "book", "general:child:credit", "studio.child@1.0.0/templates/single.html",
			[]string{"studio.child@1.0.0", "studio.parent@1.0.0"},
			[]string{"studio.child@1.0.0/partials/title.html", "studio.parent@1.0.0/partials/credit.html"}},
		{parent.Reference, "resource", "specific:parent:credit", "studio.parent@1.0.0/templates/single-resource.html",
			[]string{"studio.parent@1.0.0"},
			[]string{"studio.parent@1.0.0/partials/credit.html", "studio.parent@1.0.0/partials/title.html"}},
		{grandchild.Reference, "resource", "specific:child:credit", "studio.parent@1.0.0/templates/single-resource.html",
			[]string{"studio.grandchild@1.0.0", "studio.child@1.0.0", "studio.parent@1.0.0"},
			[]string{"studio.child@1.0.0/partials/title.html", "studio.parent@1.0.0/partials/credit.html"}},
	} {
		r, err := repo.Load(tc.ref)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := r.Render(&out, rendering.Page{TypeKey: tc.typ}); err != nil || out.String() != tc.want {
			t.Fatalf("%s %s rendered %q, want %q, err=%v", tc.ref.ID, tc.typ, out.String(), tc.want, err)
		}
		id := uuid.New()
		lookup := r.ArticleLookup(id, tc.typ, "", "")
		wantCandidates := []string{"content-" + id.String() + ".html", "single-" + tc.typ + ".html"}
		if tc.typ == "book" {
			wantCandidates = append(wantCandidates, "single.html")
		}
		if lookup.Entry != r.ArticleTemplateName(id, tc.typ, "", "") || lookup.Source != tc.source ||
			!slices.Equal(lookup.Candidates, wantCandidates) || !slices.Equal(lookup.Packages, tc.packages) ||
			!slices.Equal(lookup.Dependencies, tc.deps) {
			t.Fatalf("%s %s returned incorrect lookup: %+v", tc.ref.ID, tc.typ, lookup)
		}
		lookup.Packages[0], lookup.Dependencies[0], lookup.Candidates[0] = "", "", ""
		next := r.ArticleLookup(id, tc.typ, "", "")
		if !slices.Equal(next.Packages, tc.packages) || !slices.Equal(next.Dependencies, tc.deps) ||
			!slices.Equal(next.Candidates, wantCandidates) {
			t.Fatal("lookup output mutated the renderer")
		}
	}
}

func TestSharedContentExample(t *testing.T) {
	repo := newTestRepository(t)
	parent, err := repo.Install(filepath.Join("..", "..", "themes", "starter"))
	if err != nil {
		t.Fatal(err)
	}
	release, err := repo.Install(filepath.Join("..", "..", "themes", "shared-content"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := repo.Load(release.Reference)
	if err != nil {
		t.Fatal(err)
	}
	for _, typ := range []string{"resource", "book"} {
		var out bytes.Buffer
		err := r.Render(&out, rendering.Page{
			TypeKey: typ, Title: "Бібліотека", Locale: "uk",
			Body: []byte(`[{"type":"heading","text":"Вступ"},{"type":"paragraph","text":"Нотатки"}]`),
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, text := range []string{`lang="uk"`, "<h1>Бібліотека</h1>", "<h2>Вступ</h2>", "<p>Нотатки</p>", assetURL(parent.Reference, "reading-css")} {
			if !strings.Contains(out.String(), text) {
				t.Errorf("%s is missing %q", typ, text)
			}
		}
	}
}
