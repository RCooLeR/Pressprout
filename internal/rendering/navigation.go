package rendering

import (
	_ "embed"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"

	article "github.com/RCooLeR/Pressprout/internal/content"
)

const (
	defaultArticleEntryName = "default.html"
	defaultArchiveEntryName = "default-archive.html"
)

//go:embed default-navigation.html
var defaultNavigationHTML string

// NavigationDeclarations decodes a map of entry filenames to literal menu
// keys. Only an explicit empty string disables an inherited declaration.
type NavigationDeclarations map[string]string

func (n *NavigationDeclarations) UnmarshalJSON(data []byte) error {
	var values map[string]*string
	if err := json.Unmarshal(data, &values); err != nil || values == nil {
		return errors.New("navigation must be an object of menu keys")
	}
	result := make(NavigationDeclarations, len(values))
	for name, key := range values {
		if key == nil {
			return errors.New("navigation values must be strings")
		}
		result[name] = *key
	}
	*n = result
	return nil
}

// NavigationMenu returns the menu requested by a selected template. An empty
// result means the caller need not query any menu for that entry.
func (r *Renderer) NavigationMenu(templateName string) string {
	switch templateName {
	case defaultArticleEntryName, defaultArchiveEntryName, defaultSearchEntryName, defaultDiscussionEntryName:
		return "primary"
	default:
		return r.navigation[templateName]
	}
}

func validateNavigation(entries, navigation map[string]string) error {
	if len(navigation) > maxThemeEntries {
		return fmt.Errorf("theme exceeds %d navigation declarations", maxThemeEntries)
	}
	for _, name := range slices.Sorted(maps.Keys(navigation)) {
		key := navigation[name]
		if name == notFoundEntryName || !IsEntryName(name) || (key != "" && !article.ValidNavigationKey(key)) {
			return fmt.Errorf("invalid navigation declaration for %q", name)
		}
		if _, ok := entries[name]; !ok {
			return fmt.Errorf("navigation declaration for %q has no template", name)
		}
	}
	return nil
}

func navigationSample() []article.NavigationLink {
	return []article.NavigationLink{{
		Label: "Sample menu", URL: "https://example.com/en/menu",
		Children: []article.NavigationLink{{Label: "Sample link", URL: "https://example.com/en/link"}},
	}}
}
