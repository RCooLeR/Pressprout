package themes

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/rendering"
)

func TestInstalledLocalizedThemeExample(t *testing.T) {
	repository, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var base, child Release
	for _, directory := range []string{"starter", "locale-demo", "locale-demo-child"} {
		current, err := repository.Install(filepath.Join("..", "..", "themes", directory))
		if err != nil {
			t.Fatalf("install %s: %v", directory, err)
		}
		if directory == "locale-demo" {
			base = current
		}
		child = current
	}
	if child.DefaultLocale != "en" || child.Parent == nil || *child.Parent != base.Reference {
		t.Fatalf("child did not inherit exact parent and locale: %+v", child)
	}
	for _, test := range []struct {
		ref           Reference
		locale, title string
		revisions     string
	}{
		{base.Reference, "uk-UA", "З бібліотеки", "22 редакції"},
		{child.Reference, "uk-UA", "Бібліотека України", "22 редакції"},
		{child.Reference, "uk", "Наша бібліотека", "22 редакції"},
		{child.Reference, "en-GB", "From the library", "22 revisions"},
	} {
		renderer, err := repository.Load(test.ref)
		if err != nil {
			t.Fatal(err)
		}
		var output bytes.Buffer
		if err := renderer.Render(&output, rendering.Page{Locale: test.locale, Title: "Guide", Revision: 22}); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{test.title, test.revisions, "Library collection"} {
			if !strings.Contains(output.String(), want) {
				t.Errorf("%s language %s output lacks %q", test.ref.ID, test.locale, want)
			}
		}
	}
}
