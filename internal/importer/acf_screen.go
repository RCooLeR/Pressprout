package importer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type screenCheckpointLookup interface {
	WordPressImportItemTypes(context.Context, uuid.UUID, string, []int64) (map[int64]uuid.UUID, error)
}

type screenCheckpointCheck struct {
	lookup   screenCheckpointLookup
	site     uuid.UUID
	source   string
	ids      []int64
	existing map[int64]uuid.UUID
}

func newScreenCheckpointCheck(target Target, site uuid.UUID, source string) *screenCheckpointCheck {
	lookup, _ := target.(screenCheckpointLookup)
	return &screenCheckpointCheck{lookup: lookup, site: site, source: source}
}

func (c *screenCheckpointCheck) add(ctx context.Context, id int64) error {
	c.ids = append(c.ids, id)
	if len(c.ids) == storage.WordPressImportLookupBatch {
		return c.flush(ctx)
	}
	return nil
}

func (c *screenCheckpointCheck) flush(ctx context.Context) error {
	if len(c.ids) == 0 {
		return nil
	}
	if c.lookup == nil {
		return errors.New("import target cannot check prior imports for items outside the matched ACF screen")
	}
	checkpointTypes, err := c.lookup.WordPressImportItemTypes(ctx, c.site, c.source, c.ids)
	if err != nil {
		return fmt.Errorf("check prior imports for items outside the matched ACF screen: %w", err)
	}
	for _, id := range c.ids {
		if kind, ok := checkpointTypes[id]; ok {
			if c.existing == nil {
				c.existing = make(map[int64]uuid.UUID)
			}
			c.existing[id] = kind
		}
	}
	c.ids = c.ids[:0]
	return nil
}

func validateMappingACFScreen(kind string, screen *ACFLocationContext) error {
	if screen == nil {
		return nil
	}
	if screen.PostType != kind || !mappingKey.MatchString(kind) || !articleType(kind) {
		return errors.New("ACF screen post type must match the WordPress type mapping")
	}
	if screen.NoPostTemplates && (screen.PostTemplate != "" || kind == "page") {
		return errors.New("ACF screen without a template registry cannot name a template or select pages")
	}
	if screen.PostTemplate != "" && !validWordPressPostTemplate(screen.PostTemplate) {
		return errors.New("invalid ACF screen post template")
	}
	return nil
}

func validWordPressPostTemplate(value string) bool {
	return value != "" && utf8.ValidString(value) && strings.IndexFunc(value, unicode.IsControl) < 0
}

// A type-only scope makes no assumptions about WXR template metadata. With an
// explicit default, WordPress's absent and empty selections mean "default".
func matchesItemACFScreen(item sourceItem, screen *ACFLocationContext) (bool, error) {
	if screen == nil || screen.PostTemplate == "" {
		return true, nil
	}
	template, err := itemWordPressTemplate(item)
	return err == nil && template == screen.PostTemplate, err
}

func itemWordPressTemplate(item sourceItem) (string, error) {
	template := ""
	for _, meta := range item.Meta {
		if meta.malformedTemplate {
			return "", errors.New("malformed WordPress template metadata")
		}
		if meta.Key != "_wp_page_template" {
			continue
		}
		value := meta.Value
		if value == "" {
			value = "default"
		}
		if !validWordPressPostTemplate(value) {
			return "", errors.New("malformed WordPress template metadata")
		}
		if template != "" && template != value {
			return "", errors.New("contradictory WordPress template metadata")
		}
		template = value
	}
	if template == "" {
		template = "default"
	}
	return template, nil
}

func loadImportACF(input io.Reader, mapping Mapping, inventory *Inventory) (map[mappingRoute]acfDefinitions, error) {
	var all acfCatalog
	if input != nil {
		var err error
		all, err = loadACF(input)
		if err != nil {
			return nil, err
		}
		inventory.ACFFields = all.inventory.FieldKinds
		for kind, count := range all.inventory.Unsupported {
			inventory.Unsupported["acf_"+kind] += count
		}
	}
	byRoute := make(map[mappingRoute]acfDefinitions)
	var expandedAll acfDefinitions
	for route, target := range mapping.routes() {
		namedCount := len(mapping.TemplateTypes[route.kind])
		if target.ACFScreen != nil || namedCount != 0 {
			if inventory.ACFScreens == nil {
				inventory.ACFScreens = make(map[string]*ACFScreenInventory)
			}
			screen := inventory.ACFScreens[route.kind]
			if screen == nil {
				screen = new(ACFScreenInventory)
				inventory.ACFScreens[route.kind] = screen
			}
			count := namedCount
			if _, hasBase := mapping.Types[route.kind]; hasBase {
				count++
			}
			if count > 1 {
				if screen.MatchedByType == nil {
					screen.MatchedByType = make(map[uuid.UUID]int, count)
				}
				screen.MatchedByType[target.TypeID] = 0
			}
		}
		if target.ACFScreen == nil {
			if expandedAll == nil {
				selected, _, err := resolveACFClones(all, all)
				if err != nil {
					return nil, err
				}
				expandedAll = selected.definitions
			}
			byRoute[route] = expandedAll
			continue
		}
		if input == nil {
			return nil, fmt.Errorf("mapped type %q with an ACF screen requires the original ACF JSON", route.label())
		}
		selected, _, err := all.forScreen(*target.ACFScreen)
		if err != nil {
			return nil, fmt.Errorf("select ACF groups for mapped type %q: %w", route.label(), err)
		}
		if selected.inventory.RepeatedFieldKeys != 0 {
			return nil, fmt.Errorf("mapped type %q has repeated ACF field keys within its screen", route.label())
		}
		selected, _, err = resolveACFClones(selected, all)
		if err != nil {
			return nil, err
		}
		for key := range target.Fields {
			if len(selected.definitions[key]) == 0 {
				return nil, fmt.Errorf("ACF mapping for %q includes a field outside its screen", route.label())
			}
		}
		byRoute[route] = selected.definitions
	}
	return byRoute, nil
}

func (route mappingRoute) label() string {
	if route.template == "" {
		return route.kind
	}
	return route.kind + " (" + route.template + ")"
}

func indexRouteDestinations(mapping Mapping) map[string]map[uuid.UUID]bool {
	destinations := make(map[string]map[uuid.UUID]bool)
	for route, target := range mapping.routes() {
		if destinations[route.kind] == nil {
			destinations[route.kind] = make(map[uuid.UUID]bool)
		}
		destinations[route.kind][target.TypeID] = true
	}
	return destinations
}
