package storage

import "regexp"

var hexColor = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

// All four definition owners retain top-level arrays of field definitions.
const colorFieldGuard = `SELECT
	EXISTS (SELECT 1 FROM schema_versions WHERE JSON_CONTAINS(definition, '[{"text_editor":"color"}]'))
	OR EXISTS (SELECT 1 FROM site_option_pages WHERE JSON_CONTAINS(definition, '[{"text_editor":"color"}]'))
	OR EXISTS (SELECT 1 FROM taxonomy_field_groups WHERE JSON_CONTAINS(definition, '[{"text_editor":"color"}]'))
	OR EXISTS (SELECT 1 FROM user_field_groups WHERE JSON_CONTAINS(definition, '[{"text_editor":"color"}]'))`

// ValidHexColor accepts an opaque six-digit RGB color in either case.
func ValidHexColor(value string) bool {
	return hexColor.MatchString(value)
}
