package schemaservice

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// maxOutlineFields is the size up to which one outline shows every field. A
// larger type shows its blocks and rows closed, to be opened one at a time.
const maxOutlineFields = 120

// Outline is a content type as indented text for an AI agent: one line for each
// field, with everything needed to write a value. A complete schema repeats the
// same member names for every field and can be a hundred times as long.
type Outline struct {
	Version   int64     `json:"version"`
	TypeID    uuid.UUID `json:"type_id"`
	Key       string    `json:"key"`
	Label     string    `json:"label"`
	Read      string    `json:"read"`
	Fields    string    `json:"fields"`
	Remaining int       `json:"closed_fields,omitempty"`
}

const outlineLegend = "key id kind limits. * = required, ** = needed only to publish, ? = only under a condition, + = closed: read it with under=<id>. shared = one value for all languages. Children are indented."

// BuildOutline describes all fields, or those below under when it is not nil.
// short gives the ID that the agent may use for a field.
func BuildOutline(status storage.TypeSchemaStatus, under uuid.UUID, short func(uuid.UUID) string) (Outline, bool) {
	children := make(map[uuid.UUID][]storage.FieldDefinition)
	known := under == uuid.Nil
	for _, field := range status.Definition.Fields {
		if field.Retired {
			continue
		}
		children[field.ParentID] = append(children[field.ParentID], field)
		known = known || field.ID == under
	}
	if !known {
		return Outline{}, false
	}
	var count func(uuid.UUID) int
	count = func(parent uuid.UUID) int {
		total := len(children[parent])
		for _, field := range children[parent] {
			total += count(field.ID)
		}
		return total
	}
	out := Outline{Version: status.Version, TypeID: status.Definition.TypeID, Key: status.Definition.Key, Label: status.Definition.Label, Read: outlineLegend}
	open := count(under) <= maxOutlineFields
	var text strings.Builder
	var write func(uuid.UUID, int)
	write = func(parent uuid.UUID, depth int) {
		for _, field := range children[parent] {
			below := count(field.ID)
			// The choices of a block list stay visible, their fields do not.
			closed := below > 0 && !open && !field.OneLayout && depth > 0
			text.WriteString(strings.Repeat(" ", depth))
			text.WriteString(outlineLine(field, short))
			if closed {
				fmt.Fprintf(&text, " +%d", below)
				out.Remaining += below
			}
			text.WriteByte('\n')
			if !closed {
				write(field.ID, depth+1)
			}
		}
	}
	write(under, 0)
	out.Fields = strings.TrimSuffix(text.String(), "\n")
	return out, true
}

func outlineLine(field storage.FieldDefinition, short func(uuid.UUID) string) string {
	parts := []string{field.Key, short(field.ID)}
	add := func(format string, values ...any) { parts = append(parts, fmt.Sprintf(format, values...)) }
	switch {
	case field.Kind == "container" && field.OneLayout:
		add("blocks")
	case field.Kind == "container" && field.Layout == "layout":
		add("block")
	case field.Kind == "container" && (field.MaxRows == 1 || field.Layout == "group"):
		add("group")
	case field.Kind == "container":
		add("rows")
	case field.ReferenceList:
		add("references")
	default:
		add("%s", field.Kind)
	}
	if field.Kind == "reference" && field.ReferenceEditor != "" {
		add("%s", field.ReferenceEditor)
	}
	if field.TextEditor != "" && field.TextEditor != "text" {
		add("%s", field.TextEditor)
	}
	if low, high := field.MinRows, field.MaxRows; low > 1 || high > 1 {
		add("%s", span(low, high))
	}
	if low, high := field.LayoutMinRows, field.LayoutMaxRows; low > 0 || high > 0 {
		add("%s", span(low, high))
	}
	if field.MinValue != "" || field.MaxValue != "" {
		add("%s..%s", field.MinValue, field.MaxValue)
	}
	if field.MaxLength > 0 {
		add("max %d", field.MaxLength)
	}
	if options, err := field.Choices.Options(); err == nil && field.Choices != "" && len(options) > 0 {
		values := make([]string, len(options))
		for i, option := range options {
			values[i] = option.Value
		}
		if field.ChoiceList {
			add("any of")
		}
		parts = append(parts, strings.Join(values, "|"))
	}
	if keys, err := field.TargetTypes.Keys(); err == nil && field.TargetTypes != "" && len(keys) > 0 {
		add("to %s", strings.Join(keys, ","))
	}
	// Values of a shared field belong to every language, so a change reaches
	// them all. The other policies matter only when a translation is created.
	if field.TranslationPolicy == storage.TranslationShared {
		add("shared")
	}
	line := strings.Join(parts, " ")
	if field.Required {
		line += " *"
	}
	if field.RequiredToPublish {
		line += " **"
	}
	if field.Conditions != "" {
		line += " ?"
	}
	return line
}

func span(low, high int) string {
	if high == 0 {
		return strconv.Itoa(low) + "+"
	}
	return strconv.Itoa(low) + "-" + strconv.Itoa(high)
}

// FindField returns the field with this key at the top of a type.
func FindField(fields []storage.FieldDefinition, key string) uuid.UUID {
	if i := slices.IndexFunc(fields, func(field storage.FieldDefinition) bool { return field.ParentID == uuid.Nil && field.Key == key }); i >= 0 {
		return fields[i].ID
	}
	return uuid.Nil
}
