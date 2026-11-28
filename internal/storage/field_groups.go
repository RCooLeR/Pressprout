package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// FieldGroup is one box of a content type's fields on the edit screen, like an ACF field
// group shown as a metabox. Groups belong to a schema version but never change stored
// values: a top-level field names its group, and its sub-fields follow it. A schema without
// groups shows every field in one box. A top-level field without a group belongs to the
// first group.
type FieldGroup struct {
	Key   string `json:"key"`
	Title string `json:"title,omitempty"`
	// Description is a note for other operators, shown in the builder only.
	Description string `json:"description,omitempty"`
	// Position places the box: "normal" (under the body editor, the default when empty),
	// "after_title" (between the title and the body editor) or "side" (the sidebar).
	Position string `json:"position,omitempty"`
	// Order sorts groups within a position, lowest first; ties keep the declared order.
	Order int `json:"order,omitempty"`
	// Collapsed starts the box closed until the reader opens it.
	Collapsed bool `json:"collapsed,omitempty"`
	// Style "seamless" draws the fields without the box frame; empty or "boxed" keeps it.
	Style string `json:"style,omitempty"`
	// LabelPlacement "left" puts labels beside their controls; empty or "top" above them.
	LabelPlacement string `json:"label_placement,omitempty"`
}

const (
	MaxFieldGroups               = 64
	maxFieldGroupTitleRunes      = 160
	maxFieldGroupNoteRunes       = 1000
	MaxFieldInstructionRunes     = 2000
	maxFieldGroupOrder           = 10000
	maxFieldGroupDocumentBytes   = 512 << 10
	FieldGroupPositionNormal     = "normal"
	FieldGroupPositionSide       = "side"
	FieldGroupPositionAfterTitle = "after_title"
)

var fieldGroupKey = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

func singleLineText(value string, runes int) bool {
	return portableText(value) && strings.TrimSpace(value) == value && utf8.RuneCountInString(value) <= runes &&
		strings.IndexFunc(value, unicode.IsControl) < 0
}

// multilineText accepts line breaks and tabs, but no other control characters.
func multilineText(value string, runes int) bool {
	return portableText(value) && utf8.RuneCountInString(value) <= runes &&
		strings.IndexFunc(value, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' }) < 0
}

// validFieldInstructions bounds the help text shown under a field in the editor.
func validFieldInstructions(text string) bool {
	return text == "" || (multilineText(text, MaxFieldInstructionRunes) && strings.TrimSpace(text) != "")
}

// ValidateFieldGroups checks a schema's groups and every field's group membership. Groups
// need a content type: owners without groups pass nil and their fields name none.
func ValidateFieldGroups(groups []FieldGroup, fields []FieldDefinition) error {
	if len(groups) > MaxFieldGroups {
		return fmt.Errorf("%w: too many field groups", ErrInvalid)
	}
	keys := make(map[string]bool, len(groups))
	for _, group := range groups {
		if !fieldGroupKey.MatchString(group.Key) || keys[group.Key] {
			return fmt.Errorf("%w: invalid or duplicate field group key", ErrInvalid)
		}
		keys[group.Key] = true
		if !singleLineText(group.Title, maxFieldGroupTitleRunes) || !multilineText(group.Description, maxFieldGroupNoteRunes) {
			return fmt.Errorf("%w: invalid field group title or description", ErrInvalid)
		}
		switch group.Position {
		case "", FieldGroupPositionNormal, FieldGroupPositionSide, FieldGroupPositionAfterTitle:
		default:
			return fmt.Errorf("%w: unknown field group position", ErrInvalid)
		}
		if group.Style != "" && group.Style != "boxed" && group.Style != "seamless" {
			return fmt.Errorf("%w: unknown field group style", ErrInvalid)
		}
		if group.LabelPlacement != "" && group.LabelPlacement != "top" && group.LabelPlacement != "left" {
			return fmt.Errorf("%w: unknown field group label placement", ErrInvalid)
		}
		if group.Order < -maxFieldGroupOrder || group.Order > maxFieldGroupOrder {
			return fmt.Errorf("%w: field group order out of range", ErrInvalid)
		}
	}
	for _, field := range fields {
		if field.Group == "" {
			continue
		}
		if field.ParentID != uuid.Nil {
			return fmt.Errorf("%w: only top-level fields name a field group", ErrInvalid)
		}
		if !keys[field.Group] {
			return fmt.Errorf("%w: field %q names an unknown field group", ErrInvalid, field.Key)
		}
	}
	return nil
}

// encodeFieldGroups stores nil for a schema without groups, so older versions keep NULL.
func encodeFieldGroups(groups []FieldGroup) (any, error) {
	if len(groups) == 0 {
		return nil, nil
	}
	raw, err := json.Marshal(groups)
	if err != nil || len(raw) > maxFieldGroupDocumentBytes {
		return nil, fmt.Errorf("%w: field groups exceed their size limit", ErrInvalid)
	}
	return string(raw), nil
}

func decodeFieldGroups(raw []byte, fields []FieldDefinition) ([]FieldGroup, error) {
	if len(raw) == 0 {
		return nil, ValidateFieldGroups(nil, fields)
	}
	if len(raw) > retainedJSONExpansion*maxFieldGroupDocumentBytes || !utf8.Valid(raw) {
		return nil, fmt.Errorf("%w: invalid retained field groups", ErrInvalid)
	}
	var groups []FieldGroup
	if err := json.Unmarshal(raw, &groups); err != nil {
		return nil, fmt.Errorf("%w: malformed retained field groups", ErrInvalid)
	}
	if len(groups) == 0 {
		groups = nil
	}
	return groups, ValidateFieldGroups(groups, fields)
}

func sameSchemaDefinition(fields []FieldDefinition, groups []FieldGroup, otherFields []FieldDefinition, otherGroups []FieldGroup) bool {
	return slices.Equal(fields, otherFields) && slices.Equal(groups, otherGroups)
}

// retainedTypeSchema reads one schema version with its field groups.
func (s *Store) retainedTypeSchema(ctx context.Context, q rowQueryer, typeID uuid.UUID, version int64) ([]FieldDefinition, []FieldGroup, error) {
	if typeID == uuid.Nil || version < 1 {
		return nil, nil, ErrInvalid
	}
	var raw, groups []byte
	err := q.QueryRowContext(ctx, s.bind("SELECT definition,field_groups FROM schema_versions WHERE type_id=? AND schema_version=?"),
		s.id(typeID), version).Scan(&raw, &groups)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	fields, err := decodeSchemaDefinition(raw)
	if err != nil {
		return nil, nil, err
	}
	decoded, err := decodeFieldGroups(groups, fields)
	return fields, decoded, err
}

// fieldGroupsGuard finds schema groups and field instructions an older binary would drop.
const fieldGroupsGuard = `SELECT
	EXISTS (SELECT 1 FROM schema_versions WHERE field_groups IS NOT NULL
		OR JSON_CONTAINS_PATH(definition, 'one', '$[*].instructions', '$[*].group'))
	OR EXISTS (SELECT 1 FROM site_option_pages WHERE JSON_CONTAINS_PATH(definition, 'one', '$[*].instructions'))
	OR EXISTS (SELECT 1 FROM taxonomy_field_groups WHERE JSON_CONTAINS_PATH(definition, 'one', '$[*].instructions'))
	OR EXISTS (SELECT 1 FROM user_field_groups WHERE JSON_CONTAINS_PATH(definition, 'one', '$[*].instructions'))`
