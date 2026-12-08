package importer

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (out *ACFCompilation) compileEditorMetadata(groups []ACFGroup, renderedTabs map[string]bool) {
	byID := make(map[uuid.UUID]storage.FieldDefinition, len(out.Definition.Fields))
	positions := make(map[uuid.UUID]int, len(out.Definition.Fields))
	for i, field := range out.Definition.Fields {
		byID[field.ID], positions[field.ID] = field, i
	}
	sourceTypes := map[string]string{}
	sourcePaths := map[uuid.UUID]string{}
	var inventory func([]ACFField)
	inventory = func(fields []ACFField) {
		for _, field := range fields {
			sourceTypes[field.Key] = field.Type
			if mapping, ok := out.Fields[field.Key]; ok {
				sourcePaths[mapping.FieldID] = field.Path
			}
			inventory(field.SubFields)
			for _, layout := range field.Layouts {
				inventory(layout.Fields)
			}
		}
	}
	for _, group := range groups {
		inventory(group.Fields)
	}
	compile := func(id uuid.UUID, path string, raw json.RawMessage, required bool, targetReason string) {
		if !activeACFCondition(raw) {
			return
		}
		out.Review.ConditionalFields++
		conditions, reason := storage.FieldConditions(""), targetReason
		var controller uuid.UUID
		if reason == "" {
			conditions, reason, controller = compileACFCondition(raw, byID[id], out.Fields, sourceTypes, byID, func(category string) {
				if out.Review.ConditionalValueShapes == nil {
					out.Review.ConditionalValueShapes = map[string]int{}
				}
				out.Review.ConditionalValueShapes[category]++
			})
		}
		if reason != "" {
			// Partially applying an AND/OR rule could hide the wrong values.
			out.Review.ConditionalUnresolved++
			if out.Review.ConditionalReasons == nil {
				out.Review.ConditionalReasons = map[string]int{}
			}
			out.Review.ConditionalReasons[reason]++
			// A field can need both a value mapping and a condition rewrite.
			// Keep both reasons at its source path so the list explains the totals.
			out.Issues = append(out.Issues, ACFSchemaIssue{
				Path: path, Category: "unresolved_condition", Reason: reason, ControllerPath: sourcePaths[controller],
			})
			return
		}
		field := &out.Definition.Fields[positions[id]]
		field.Conditions, field.Required = conditions, required
		out.Review.ConditionalCompiled++
	}
	var visit func([]ACFField, bool)
	visit = func(fields []ACFField, blocked bool) {
		for _, field := range fields {
			mapping := out.Fields[field.Key]
			targetReason := ""
			switch field.Type {
			case "tab":
				targetReason = "presentation_only_target"
				if strings.TrimSpace(field.Label) != "" && !renderedTabs[field.Path] {
					out.issue(field.Path, "unsupported_presentation", "tab")
				}
			case "message":
				// A transferred message keeps its conditions; it has nothing else to map.
				if id, ok := out.messages[field.Key]; ok {
					mapping.FieldID = id
				} else {
					targetReason = "presentation_only_target"
				}
			case "accordion":
				targetReason = "presentation_only_target"
			default:
				if blocked || mapping.FieldID == uuid.Nil {
					reason := acfKind(field.Type)
					if blocked {
						reason = "unmapped_target"
					}
					out.issue(field.Path, "unmapped_value", reason)
				}
			}
			compile(mapping.FieldID, field.Path, field.ConditionalLogic, field.Required, targetReason)
			var target *storage.FieldDefinition
			if position, ok := positions[mapping.FieldID]; ok && !blocked {
				target = &out.Definition.Fields[position]
			}
			out.compileEditorDefault(field, target, targetReason)
			visit(field.SubFields, blocked || mapping.FieldID == uuid.Nil)
			for _, layout := range field.Layouts {
				layoutID := mapping.Layouts[layout.Name].FieldID
				compile(layoutID, layout.Path, layout.ConditionalLogic, false, "")
				visit(layout.Fields, blocked || layoutID == uuid.Nil)
			}
		}
	}
	for _, group := range groups {
		visit(group.Fields, false)
	}
}

func compileACFCondition(raw json.RawMessage, target storage.FieldDefinition, mapping map[string]FieldMapping,
	sourceTypes map[string]string, fields map[uuid.UUID]storage.FieldDefinition, unsupportedValue func(string)) (storage.FieldConditions, string, uuid.UUID) {
	if target.ID == uuid.Nil {
		return "", "unmapped_target", uuid.Nil
	}
	if len(raw) > 64<<10 {
		return "", "invalid_rule", uuid.Nil
	}
	var source [][]struct {
		Field    string          `json:"field"`
		Operator string          `json:"operator"`
		Value    json.RawMessage `json:"value"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&source); err != nil || decoder.Decode(new(any)) != io.EOF || len(source) == 0 {
		return "", "invalid_rule", uuid.Nil
	}
	var groups [][]storage.FieldPredicate
	for _, sourceGroup := range source {
		var group []storage.FieldPredicate
		for _, predicate := range sourceGroup {
			switch sourceTypes[predicate.Field] {
			case "":
				return "", "unresolved_controller", uuid.Nil
			case "true_false", "button_group", "radio", "select", "checkbox":
			default:
				return "", "unsupported_controller", uuid.Nil
			}
			controller := mapping[predicate.Field].FieldID
			if controller == uuid.Nil {
				return "", "unresolved_controller", uuid.Nil
			}
			switch predicate.Operator {
			case storage.FieldEqual, storage.FieldNotEqual, storage.FieldNotEmpty:
			default:
				return "", "unsupported_operator", uuid.Nil
			}
			rule := storage.FieldPredicate{Controller: controller, Operator: predicate.Operator}
			// ACF's scalar button comparison coerces an omitted operand to an
			// empty string. Its true/false field also coerces numeric 0 to empty.
			// Radio buttons compare like a button group.
			sourceType := sourceTypes[predicate.Field]
			if sourceType == "radio" {
				sourceType = "button_group"
			}
			if len(predicate.Value) == 0 && rule.Operator == storage.FieldEqual && sourceType == "true_false" {
				rule.Operator = storage.FieldUnchecked
			} else if len(predicate.Value) == 0 && rule.Operator == storage.FieldEqual && sourceType == "button_group" {
				rule.Operator = storage.FieldEmpty
			} else if len(predicate.Value) == 0 && rule.Operator == storage.FieldNotEqual && sourceType == "button_group" {
				rule.Operator = storage.FieldNotEmpty
			} else if rule.Operator != storage.FieldNotEmpty {
				var ok bool
				rule.Value, ok = acfPredicateToken(predicate.Value)
				if !ok || (fields[controller].Kind == "boolean" && rule.Value != "0" && rule.Value != "1") {
					// These components come from allowlists and never include source keys or values.
					unsupportedValue(sourceTypes[predicate.Field] + ":" + rule.Operator + ":" + acfPredicateValueShape(predicate.Value))
					return "", "unsupported_value", uuid.Nil
				}
			}
			group = append(group, rule)
		}
		groups = append(groups, group)
	}
	encoded, err := storage.NewFieldConditions(groups)
	if err != nil {
		return "", "invalid_rule", uuid.Nil
	}
	// Check scopes after decoding and validating the complete expression so
	// malformed rules keep their existing classifications.
	if controller, err := storage.ValidateFieldConditionScope(target, groups, fields); err != nil {
		return "", "unsupported_scope", controller
	}
	return encoded, "", uuid.Nil
}

func acfPredicateValueShape(value json.RawMessage) string {
	value = bytes.TrimSpace(value)
	if len(value) == 0 {
		return "missing"
	}
	switch value[0] {
	case 'n':
		return "null"
	case '[':
		return "array"
	case '{':
		return "object"
	case '"':
		token, _ := acfPredicateToken(value)
		if token == "" {
			return "empty_string"
		}
		return "noncanonical_string"
	default:
		return "noncanonical_scalar"
	}
}

func acfPredicateToken(value json.RawMessage) (string, bool) {
	value = bytes.TrimSpace(value)
	if len(value) == 0 || bytes.Equal(value, []byte("null")) {
		return "", false
	}
	var token string
	if json.Unmarshal(value, &token) == nil {
		return token, true
	}
	switch string(value) {
	case "true":
		return "1", true
	case "false":
		return "0", true
	}
	var number json.Number
	if json.Unmarshal(value, &number) == nil {
		return string(number), true
	}
	return "", false
}
