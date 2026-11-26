package storage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"unicode/utf8"
)

// FieldDefault holds canonical JSON and keeps field definitions comparable.
// Its zero value means no default was specified.
type FieldDefault string

// NewFieldDefault accepts a text, boolean, or ordered choice-list literal.
func NewFieldDefault(raw []byte) (FieldDefault, error) {
	return normalizeFieldDefault(raw, nil, 0)
}

func (d FieldDefault) MarshalJSON() ([]byte, error) {
	if d == "" {
		return []byte("null"), nil
	}
	return []byte(d), nil
}

func (d *FieldDefault) UnmarshalJSON(raw []byte) error {
	value, err := NewFieldDefault(raw)
	if err != nil {
		return err
	}
	*d = value
	return nil
}

func normalizeFieldDefault(raw []byte, allowed map[string]bool, maxLength int) (FieldDefault, error) {
	invalid := fmt.Errorf("%w: invalid editor default", ErrInvalid)
	if len(raw) > retainedJSONExpansion*MaxJSONBytes || !utf8.Valid(raw) || !validUnicodeEscapes(raw) {
		return "", invalid
	}
	raw = bytes.Trim(raw, " \t\r\n")
	if len(raw) == 0 {
		return "", invalid
	}
	var value any
	switch raw[0] {
	case '"':
		var choice string
		if json.Unmarshal(raw, &choice) != nil || !portableText(choice) || (allowed != nil && !allowed[choice]) ||
			(maxLength > 0 && utf8.RuneCountInString(choice) > maxLength) {
			return "", invalid
		}
		value = choice
	case 't', 'f':
		var flag bool
		if json.Unmarshal(raw, &flag) != nil {
			return "", invalid
		}
		value = flag
	case '[':
		var choices []*string
		if json.Unmarshal(raw, &choices) != nil || !validChoiceTokens(choices, allowed, maxLength) {
			return "", invalid
		}
		value = choices
	default:
		return "", invalid
	}
	canonical, err := json.Marshal(value)
	if err != nil || len(canonical) > MaxJSONBytes {
		return "", invalid
	}
	return FieldDefault(canonical), nil
}

func (f FieldDefinition) validateEditorDefault(d FieldDefault, allowed map[string]bool) error {
	if d == "" {
		return nil
	}
	if !(f.Kind == "text" && d[0] == '"' || f.Kind == "boolean" && (d == "true" || d == "false") ||
		f.Kind == "json" && f.ChoiceList && d[0] == '[') {
		return fmt.Errorf("%w: editor default does not match field %q", ErrInvalid, f.Key)
	}
	if canonical, err := normalizeFieldDefault([]byte(d), allowed, f.MaxLength); err != nil || canonical != d {
		return fmt.Errorf("%w: invalid editor default for field %q", ErrInvalid, f.Key)
	}
	if f.TextEditor == "color" {
		var value string
		if json.Unmarshal([]byte(d), &value) != nil || !ValidHexColor(value) {
			return fmt.Errorf("%w: invalid color default for field %q", ErrInvalid, f.Key)
		}
	}
	return nil
}
