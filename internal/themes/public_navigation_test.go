package themes

import (
	"reflect"
	"testing"
)

func TestPublicNavigationCompiledInheritance(t *testing.T) {
	repo := newTestRepository(t)
	_, err := repo.Install(writePackage(t, map[string]string{
		"theme.json":            `{"id":"test.navparent","version":"1.0.0","theme_api":"^1.0.0","name":"Parent","navigation":{"single.html":"parent","archive.html":"shared"},"navigation_locations":{"label-only":"Not declared"}}`,
		"templates/single.html": "single", "templates/archive.html": "archive",
	}))
	if err != nil {
		t.Fatal(err)
	}
	child, err := repo.Install(writePackage(t, map[string]string{
		"theme.json": `{"id":"test.navchild","version":"1.0.0","theme_api":"^1.0.0","name":"Child","parent":{"id":"test.navparent","version":"1.0.0"},"navigation":{"single.html":"child"}}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := repo.Load(child.Reference)
	if err != nil {
		t.Fatal(err)
	}
	if got := renderer.NavigationLocations(); !reflect.DeepEqual(got, []string{"child", "primary", "shared"}) {
		t.Fatalf("compiled inherited locations: %v", got)
	}
}
