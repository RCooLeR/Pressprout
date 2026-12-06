package content

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// SpacingSteps are the steps an editor can choose for the space above or
// below a block or a flexible content row, smallest first. A theme maps the
// steps it offers to length tokens; "none" is zero and comes with any scale.
var SpacingSteps = []string{"none", "s", "m", "l", "xl"}

// maxSpacingEntries bounds the body's spacing map: every block of a full
// document and as many flexible rows.
const maxSpacingEntries = 2 * maxBlocks

// Spacing is an editor's choice of space above (Top) and below (Bottom) one
// block or flexible row. An empty side keeps the theme's own rhythm.
type Spacing struct {
	Top    string `json:"top,omitempty"`
	Bottom string `json:"bottom,omitempty"`
}

// ValidSpacingStep reports whether step is one of SpacingSteps.
func ValidSpacingStep(step string) bool { return slices.Contains(SpacingSteps, step) }

// Class returns the class names a template puts on the spaced element, such
// as "space-top-l space-bottom-none", or "" when nothing is chosen.
func (s Spacing) Class() string {
	var classes []string
	if s.Top != "" {
		classes = append(classes, "space-top-"+s.Top)
	}
	if s.Bottom != "" {
		classes = append(classes, "space-bottom-"+s.Bottom)
	}
	return strings.Join(classes, " ")
}

// Only keeps the sides whose step offered allows.
func (s Spacing) Only(offered func(string) bool) Spacing {
	if !offered(s.Top) {
		s.Top = ""
	}
	if !offered(s.Bottom) {
		s.Bottom = ""
	}
	return s
}

// readSpacing decodes the top-level "spacing" member of a block document: an
// object from block or row UUIDs to {"top", "bottom"} steps. Keys are kept in
// their canonical lowercase form. An absent member is an empty map.
func readSpacing(raw json.RawMessage) (map[string]Spacing, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	// JSON v2 refuses a repeated ID, which would make the choice ambiguous.
	var entries map[string]json.RawMessage
	if err := jsonv2.Unmarshal(raw, &entries); err != nil || entries == nil {
		return nil, fmt.Errorf("spacing: expected an object of block and row IDs")
	}
	if len(entries) > maxSpacingEntries {
		return nil, fmt.Errorf("spacing: at most %d entries", maxSpacingEntries)
	}
	spacing := make(map[string]Spacing, len(entries))
	for key, entry := range entries {
		id, err := uuid.Parse(key)
		if err != nil || id == uuid.Nil || len(key) != 36 {
			return nil, fmt.Errorf("spacing: %q is not a block or row ID", key)
		}
		var value Spacing
		if err := decodeObject(entry, &value); err != nil || (value.Top == "" && value.Bottom == "") ||
			(value.Top != "" && !ValidSpacingStep(value.Top)) || (value.Bottom != "" && !ValidSpacingStep(value.Bottom)) {
			return nil, fmt.Errorf("spacing.%s: expected top or bottom steps from %s", key, strings.Join(SpacingSteps, ", "))
		}
		canonical := id.String()
		if _, repeated := spacing[canonical]; repeated {
			return nil, fmt.Errorf("spacing: duplicate ID %s", canonical)
		}
		spacing[canonical] = value
	}
	return spacing, nil
}

// ReadSpacing returns the spacing choices of a native block document by
// lowercase block or row ID, or nil for a document without valid choices.
func ReadSpacing(body json.RawMessage) map[string]Spacing {
	var doc struct {
		Format  string          `json:"format"`
		Spacing json.RawMessage `json:"spacing"`
	}
	if json.Unmarshal(body, &doc) != nil || doc.Format != documentFormat {
		return nil
	}
	spacing, _ := readSpacing(doc.Spacing)
	return spacing
}
