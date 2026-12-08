package importer

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (out *ACFCompilation) compileEditorDefault(source ACFField, target *storage.FieldDefinition, reason string) {
	raw := bytes.TrimSpace(source.DefaultValue)
	switch string(raw) {
	case "", "null", `""`:
		return
	case "false":
		// ACF exports false for an unset select. On a true/false field it
		// is an explicit unchecked default, equivalent to the stored zero.
		if source.Type != "true_false" {
			return
		}
	}
	if raw[0] == '[' && raw[len(raw)-1] == ']' && len(bytes.TrimSpace(raw[1:len(raw)-1])) == 0 {
		return
	}

	var value storage.FieldDefault
	if reason == "" {
		if target == nil {
			reason = "unmapped_target"
		} else {
			value, reason = acfEditorDefault(raw, source.Type, *target)
		}
	}
	if reason != "" {
		if reason == "invalid_default_choice" && target != nil {
			if fallback := acfChoiceEditorFallback(raw, source, *target); fallback != "" {
				target.EditorDefault = fallback
				out.Review.EditorDefaultFallbacks++
			}
		}
		out.Review.EditorDefaultsUnresolved++
		if out.Review.EditorDefaultReasons == nil {
			out.Review.EditorDefaultReasons = map[string]int{}
		}
		out.Review.EditorDefaultReasons[reason]++
		out.issue(source.Path, "unresolved_default", reason)
		return
	}
	target.EditorDefault = value
	out.Review.EditorDefaultsRetained++
}

func acfChoiceEditorFallback(raw []byte, source ACFField, target storage.FieldDefinition) storage.FieldDefault {
	if (source.Type != "button_group" && source.Type != "radio" && source.Type != "select") || target.Kind != "text" || target.ChoiceList || source.Multiple ||
		!disabledACFChoiceFlag(source.MultipleValue) || !disabledACFChoiceFlag(source.AllowNull) ||
		!disabledACFChoiceFlag(source.Ajax) || !disabledACFChoiceFlag(source.CreateOptions) ||
		!disabledACFChoiceFlag(source.SaveOptions) || !disabledACFChoiceFlag(source.AllowCustom) {
		return ""
	}
	if raw[0] != '"' {
		return ""
	}
	token, ok := acfDefaultToken(raw)
	// ACF compares HTML-escaped keys. Leave possible entity aliases unresolved.
	if !ok || token == "" || strings.ContainsAny(token, "&<>\"'") {
		return ""
	}
	if source.Type == "select" {
		if !disabledACFChoiceFlag(source.ChoiceUI) {
			return ""
		}
		// ACF's select renderer uses PHP's loose comparison. Numeric aliases
		// may match a choice whose stored key has a different spelling.
		if _, err := strconv.ParseFloat(strings.TrimSpace(token), 64); err == nil || errors.Is(err, strconv.ErrRange) {
			return ""
		}
	}
	options, err := target.Choices.Options()
	if err != nil || len(options) == 0 {
		return ""
	}
	// ACF checks the first button when null is disallowed. The browser
	// makes the same selection for a plain single select without a match.
	encoded, _ := json.Marshal(options[0].Value)
	fallback, _ := storage.NewFieldDefault(encoded)
	return fallback
}

func disabledACFChoiceFlag(raw json.RawMessage) bool {
	switch string(bytes.TrimSpace(raw)) {
	case "", "null", "false", "0", `"0"`, `""`:
		return true
	}
	return false
}

func acfEditorDefault(raw []byte, sourceType string, target storage.FieldDefinition) (storage.FieldDefault, string) {
	switch sourceType {
	case "color_picker":
		var color string
		if json.Unmarshal(raw, &color) != nil || !storage.ValidHexColor(color) {
			return "", "invalid_hex_color"
		}
	case "text", "textarea", "wysiwyg", "acfe_code_editor":
		if raw[0] != '"' {
			return "", "invalid_default_shape"
		}
	case "true_false":
		switch string(raw) {
		case "true", "1", `"1"`:
			raw = []byte("true")
		case "false", "0", `"0"`:
			raw = []byte("false")
		default:
			return "", "invalid_default_shape"
		}
	case "select", "button_group", "radio", "checkbox":
		var reason string
		raw, reason = acfChoiceDefault(raw, target)
		if reason != "" {
			return "", reason
		}
	default:
		return "", "unsupported_field_type"
	}
	value, err := storage.NewFieldDefault(raw)
	if err != nil {
		return "", "default_out_of_bounds"
	}
	return value, ""
}

func acfChoiceDefault(raw []byte, target storage.FieldDefinition) ([]byte, string) {
	if len(raw) > storage.MaxJSONBytes {
		return nil, "default_out_of_bounds"
	}
	items := []json.RawMessage{raw}
	if target.ChoiceList {
		if raw[0] != '[' || json.Unmarshal(raw, &items) != nil {
			return nil, "invalid_default_shape"
		}
	}
	options, err := target.Choices.Options()
	if err != nil {
		return nil, "invalid_default_choice"
	}
	allowed := make(map[string]bool, len(options))
	for _, option := range options {
		allowed[option.Value] = true
	}
	values := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		if len(item) != 0 && item[0] == '"' {
			if _, err := storage.NewFieldDefault(item); err != nil {
				return nil, "default_out_of_bounds"
			}
		}
		value, ok := acfDefaultToken(item)
		if !ok {
			return nil, "invalid_default_shape"
		}
		if len(allowed) > 0 && !allowed[value] || len(allowed) == 0 && value == "" {
			return nil, "invalid_default_choice"
		}
		if seen[value] {
			return nil, "duplicate_default_choice"
		}
		seen[value] = true
		values = append(values, value)
	}
	if target.ChoiceList {
		encoded, _ := json.Marshal(values)
		return encoded, ""
	}
	encoded, _ := json.Marshal(values[0])
	return encoded, ""
}

func acfDefaultToken(raw json.RawMessage) (string, bool) {
	if len(raw) > 0 && raw[0] == '"' {
		var value string
		err := json.Unmarshal(raw, &value)
		return value, err == nil
	}
	// PHP can export stored integer choice tokens as JSON numbers.
	// Require a canonical decimal integer so no precision or spelling is lost.
	value := string(raw)
	integer, err := strconv.ParseInt(value, 10, 64)
	return value, err == nil && strconv.FormatInt(integer, 10) == value
}
