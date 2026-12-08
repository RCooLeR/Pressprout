package themes

import (
	"path/filepath"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/rendering"
)

func TestManagedNavigationInheritanceAndDisable(t *testing.T) {
	repo := newTestRepository(t)
	parent, err := repo.Install(filepath.Join("..", "..", "testdata", "theme-navigation"))
	if err != nil {
		t.Fatal(err)
	}
	child, err := repo.Install(writePackage(t, map[string]string{
		"theme.json":                     `{"id":"navigation-child","version":"1.0.0","theme_api":"1.0.0","parent":{"id":"pressprout.navigation","version":"1.0.0"},"navigation":{"archive.html":""}}`,
		"templates/single-resource.html": `{{.Content.Title}}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if child.Navigation["single-resource.html"] != "trail-menu" || child.Navigation["archive.html"] != "" {
		t.Fatalf("effective declarations: %v", child.Navigation)
	}
	r, err := repo.Load(child.Reference)
	if err != nil {
		t.Fatal(err)
	}
	if r.NavigationMenu(r.TemplateName("resource")) != "trail-menu" ||
		r.NavigationMenu(r.TemplateName("book")) != "" ||
		r.NavigationMenu(r.ArchiveTemplateName(rendering.ArchivePage{})) != "" {
		t.Fatal("inherited, undeclared or disabled menu selected incorrectly")
	}
	pinned, err := repo.Load(parent.Reference)
	if err != nil {
		t.Fatal(err)
	}
	if pinned.NavigationMenu(pinned.ArchiveTemplateName(rendering.ArchivePage{})) != "trail-menu" {
		t.Fatal("child changed the pinned parent release")
	}
}

func TestManifestRejectsAmbiguousNavigationMap(t *testing.T) {
	for _, property := range []string{`null`, `[]`, `{"single.html": null}`, `{"single.html":"primary","single.html":""}`} {
		body := `{"id":"navigation","version":"1.0.0","theme_api":"1.0.0","navigation":` + property + `}`
		if _, err := parseManifest(map[string][]byte{"theme.json": []byte(body)}); err == nil {
			t.Errorf("accepted invalid navigation %s", property)
		}
	}
}
