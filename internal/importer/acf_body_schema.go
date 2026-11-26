package importer

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
)

// ReadACFBodySchema reads the operator's Local JSON without writing the
// definitions to a draft. A schema is optional for an intact WXR reference.
func ReadACFBodySchema(input io.Reader) ([]ACFGroup, error) {
	groups, _, err := ReadACFSchema(input)
	if err != nil || len(groups) == 0 {
		return nil, errors.New("supply a valid nonempty ACF Local JSON field group export")
	}
	return groups, nil
}

// A missing WordPress reference can be recovered from a Local JSON export.
// Match the concrete row indices against the *retained* row counts and
// active layouts. The same field name may appear in several other layouts.
func acfBodySchemaMatch(groups []ACFGroup, meta map[string][]string, selection ACFBodySelection) bool {
	var matches int
	var selected bool
	var walk func([]ACFField, string)
	walk = func(fields []ACFField, prefix string) {
		for _, field := range fields {
			if field.Name == "" {
				continue
			}
			path := prefix + field.Name
			// A present but contradictory ancestor reference invalidates this
			// branch even when its flattened key looks syntactically correct.
			ref := meta["_"+path]
			if len(ref) != 0 && (len(ref) != 1 || ref[0] != field.Key) {
				continue
			}
			if path == selection.MetaKey {
				matches++
				selected = field.Key == selection.FieldKey &&
					(field.Type == "wysiwyg" || field.Type == "text" || field.Type == "textarea")
				continue
			}
			tail, contains := strings.CutPrefix(selection.MetaKey, path+"_")
			if !contains {
				continue
			}
			if field.Type == "group" {
				walk(field.SubFields, path+"_")
				continue
			}
			rowText, _, hasChild := strings.Cut(tail, "_")
			if !hasChild || len(meta[path]) != 1 {
				continue
			}
			row, err := acfCount(rowText, maxACFRows)
			if err != nil || strconv.Itoa(row) != rowText {
				continue
			}
			childPrefix := path + "_" + rowText + "_"
			switch field.Type {
			case "repeater":
				count, err := acfCount(meta[path][0], maxACFRows)
				if err == nil && row < count {
					walk(field.SubFields, childPrefix)
				}
			case "flexible_content":
				layouts, err := readACFLayoutNames(meta[path][0])
				if err == nil && row < len(layouts) {
					for _, layout := range field.Layouts {
						if layout.Name == layouts[row] {
							walk(layout.Fields, childPrefix)
						}
					}
				}
			}
		}
	}
	for _, group := range groups {
		switch string(bytes.TrimSpace(group.Active)) {
		case "", "true", "1", `"1"`:
			walk(group.Fields, "")
		}
	}
	return matches == 1 && selected
}

// ACFBodyReviewInput accepts an optional embedded Local JSON schema in both
// the desk and CLI. The CLI can also read the schema from a separate file.
type ACFBodyReviewInput struct {
	Fields []ACFBodySelection `json:"fields"`
	ACF    json.RawMessage    `json:"acf,omitempty"`
}

// MaxACFBodyRequestBytes allows the bounded Local JSON export and its selectors.
const MaxACFBodyRequestBytes = maxACFBytes + (32 << 10)
