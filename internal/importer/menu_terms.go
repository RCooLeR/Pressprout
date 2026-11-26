package importer

import (
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

func resolveWordPressMenuTerm(item *wordpressMenuItem, evidence *bindingEvidence, mapping Mapping, locale string) error {
	definition, err := evidence.menuDefinition(item.targetType, item.targetID)
	if err != nil {
		return err
	}
	binding := mapping.Taxonomies[definition.Domain]
	termID := binding.Locales[locale][definition.Slug]
	if termID == uuid.Nil || (binding.Kind != "category" && binding.Kind != "tag") {
		return errors.New("source term has no explicit taxonomy binding for the destination locale")
	}
	if err := prepareWordPressMenuTerm(item, definition); err != nil {
		return err
	}
	item.entry.TermID = &termID
	return nil
}

// Both vocabulary preparation and menu compilation must accept the same
// source identity and label before registration or output can proceed.
func prepareWordPressMenuTerm(item *wordpressMenuItem, definition wxrTermDefinition) error {
	if item.plainPermalink != "" && !matchesWordPressTermQuery(item.plainPermalink, definition) {
		return errors.New("taxonomy URL query does not match the source term identity")
	}
	if strings.TrimSpace(item.entry.Label) == "" {
		label, err := wordPressMenuLabel(definition.Name)
		if err != nil || strings.TrimSpace(label) == "" {
			return errors.New("source term has no usable fallback label")
		}
		item.entry.Label = label
	}
	return nil
}

func matchesWordPressTermQuery(raw string, term wxrTermDefinition) bool {
	address, err := url.Parse(raw)
	if err != nil {
		return false
	}
	values, err := url.ParseQuery(address.RawQuery)
	if err != nil {
		return false
	}
	matchesSlug := func(key string) bool {
		items := values[key]
		slug := normalizedWXRTermSlug(term.Slug)
		return slug != "" && len(items) == 1 && normalizedWXRTermSlug(items[0]) == slug
	}
	if len(values) == 2 {
		domain := values["taxonomy"]
		return len(domain) == 1 && domain[0] == term.Domain && matchesSlug("term")
	}
	if len(values) != 1 {
		return false
	}
	switch term.Domain {
	case "category":
		ids := values["cat"]
		return len(ids) == 1 && ids[0] == strconv.FormatInt(term.ID, 10)
	case "post_tag":
		return matchesSlug("tag")
	default:
		return matchesSlug(term.Domain)
	}
}
