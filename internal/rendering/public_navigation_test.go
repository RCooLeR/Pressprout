package rendering

import (
	"reflect"
	"testing"
)

func TestPublicNavigationLocationsUseCompiledDeclarations(t *testing.T) {
	renderer, err := LoadLocalizedTheme(map[string]string{"single.html": "single", "archive.html": "archive", "search.html": "search"}, nil, nil, "", nil, ThemeOptions{Navigation: map[string]string{"single.html": "trail", "archive.html": "", "search.html": "trail"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := renderer.NavigationLocations(); !reflect.DeepEqual(got, []string{"primary", "trail"}) {
		t.Fatalf("wrong compiled locations: %v", got)
	}
	locations := renderer.NavigationLocations()
	locations[0] = "changed"
	if renderer.NavigationLocations()[0] != "primary" {
		t.Fatal("caller changed renderer state")
	}
}
