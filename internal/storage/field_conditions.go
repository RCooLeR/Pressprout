package storage

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"

	"github.com/google/uuid"
)

const (
	FieldEqual             = "=="
	FieldNotEqual          = "!="
	FieldEmpty             = "==empty"
	FieldUnchecked         = "unchecked"
	FieldNotEmpty          = "!=empty"
	maxFieldConditionBytes = 64 << 10
)

// FieldPredicate compares a controller in the same or an enclosing row.
type FieldPredicate struct {
	Controller uuid.UUID `json:"field_id"`
	Operator   string    `json:"operator"`
	Value      string    `json:"value,omitempty"`
}

// FieldConditions stores a comparable canonical JSON document. Outer groups
// are alternatives, and every predicate in one group must match.
type FieldConditions string

// NewFieldConditions validates and encodes a conditional rule.
func NewFieldConditions(groups [][]FieldPredicate) (FieldConditions, error) {
	if len(groups) == 0 {
		return "", nil
	}
	if len(groups) > 16 {
		return "", fmt.Errorf("%w: too many field condition groups", ErrInvalid)
	}
	for _, group := range groups {
		if len(group) == 0 || len(group) > 16 {
			return "", fmt.Errorf("%w: invalid field condition group", ErrInvalid)
		}
		for _, rule := range group {
			if rule.Controller == uuid.Nil || len(rule.Value) > 512 || !portableText(rule.Value) {
				return "", fmt.Errorf("%w: invalid field condition controller or value", ErrInvalid)
			}
			switch rule.Operator {
			case FieldEqual, FieldNotEqual:
			case FieldEmpty, FieldNotEmpty, FieldUnchecked:
				if rule.Value != "" {
					return "", fmt.Errorf("%w: emptiness condition carries a value", ErrInvalid)
				}
			default:
				return "", fmt.Errorf("%w: unknown field condition operator", ErrInvalid)
			}
		}
	}
	raw, err := json.Marshal(groups)
	if len(raw) > maxFieldConditionBytes {
		return "", fmt.Errorf("%w: oversized field condition", ErrInvalid)
	}
	return FieldConditions(raw), err
}

func (c FieldConditions) MarshalJSON() ([]byte, error) {
	if c == "" {
		return []byte("null"), nil
	}
	if _, err := c.Groups(); err != nil {
		return nil, err
	}
	return []byte(c), nil
}

func (c *FieldConditions) UnmarshalJSON(raw []byte) error {
	if len(raw) > retainedJSONExpansion*maxFieldConditionBytes {
		return fmt.Errorf("%w: oversized field condition", ErrInvalid)
	}
	var groups [][]FieldPredicate
	if err := jsonv2.Unmarshal(raw, &groups, jsonv2.RejectUnknownMembers(true)); err != nil {
		return fmt.Errorf("%w: malformed field conditions", ErrInvalid)
	}
	encoded, err := NewFieldConditions(groups)
	*c = encoded
	return err
}

// Groups returns the bounded, canonical predicate document.
func (c FieldConditions) Groups() ([][]FieldPredicate, error) {
	if c == "" {
		return nil, nil
	}
	var groups [][]FieldPredicate
	var encoded FieldConditions
	if err := encoded.UnmarshalJSON([]byte(c)); err != nil || encoded != c ||
		json.Unmarshal([]byte(c), &groups) != nil {
		return nil, fmt.Errorf("%w: invalid field conditions", ErrInvalid)
	}
	return groups, nil
}

// ValidateFieldConditionScope returns the first unsupported controller in rule
// order so importers can point an operator to the exact source occurrence.
func ValidateFieldConditionScope(target FieldDefinition, groups [][]FieldPredicate, defs map[uuid.UUID]FieldDefinition) (uuid.UUID, error) {
	for _, group := range groups {
		for _, rule := range group {
			controller, ok := defs[rule.Controller]
			if !ok || controller.Presentation.Hidden || controller.ID == target.ID || (controller.Kind != "boolean" && controller.Kind != "text" && !controller.ChoiceList) ||
				(rule.Operator == FieldEmpty && controller.Kind != "text") ||
				(rule.Operator == FieldUnchecked && controller.Kind != "boolean") ||
				(controller.Kind == "boolean" && rule.Operator != FieldUnchecked && rule.Operator != FieldNotEmpty && rule.Value != "0" && rule.Value != "1") {
				return rule.Controller, fmt.Errorf("%w: unsupported field condition controller", ErrInvalid)
			}
			parent := target.ParentID
			for steps := 0; parent != controller.ParentID; steps++ {
				if parent == uuid.Nil || steps >= MaxNestingDepth {
					return rule.Controller, fmt.Errorf("%w: field condition crosses a repeater or layout scope", ErrInvalid)
				}
				parent = defs[parent].ParentID
			}
		}
	}
	return uuid.Nil, nil
}

type conditionIndex map[uuid.UUID][][]FieldPredicate

func compileFieldConditions(fields []FieldDefinition, defs map[uuid.UUID]FieldDefinition) (conditionIndex, error) {
	index := conditionIndex{}
	for _, field := range fields {
		if field.Conditions == "" {
			continue
		}
		groups, err := field.Conditions.Groups()
		if err != nil {
			return nil, err
		}
		if _, err = ValidateFieldConditionScope(field, groups, defs); err != nil {
			return nil, err
		}
		index[field.ID] = groups
	}
	return index, nil
}

func (index conditionIndex) visible(field FieldDefinition, parent uuid.UUID, defs map[uuid.UUID]FieldDefinition,
	byID map[uuid.UUID]FieldValue, occurrences map[fieldOccurrence]uuid.UUID) bool {
	groups := index[field.ID]
	if len(groups) == 0 {
		return true
	}
	for _, group := range groups {
		matched := true
		for _, rule := range group {
			// Climb the actual instance links, not other values that happen to
			// share the controller's field ID in another repeater row.
			scopeID, scopeField := parent, field.ParentID
			wanted := defs[rule.Controller].ParentID
			for scopeField != wanted && scopeID != uuid.Nil {
				scopeField = defs[scopeField].ParentID
				instance := byID[scopeID]
				scopeID = uuid.Nil
				if instance.ParentID != nil {
					scopeID = *instance.ParentID
				}
			}
			controller := byID[occurrences[fieldOccurrence{scopeID, rule.Controller}]]
			if scopeField != wanted || !conditionMatches(controller, rule) {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func conditionMatches(value FieldValue, rule FieldPredicate) bool {
	if rule.Operator == FieldEmpty {
		return value.State == "" || value.State == "null" ||
			(value.State == "scalar" && value.Text != nil && *value.Text == "")
	}
	if rule.Operator == FieldUnchecked {
		return value.State == "" || value.State == "null" ||
			(value.State == "scalar" && value.Boolean != nil && !*value.Boolean)
	}
	// Missing and explicit null are unknown, including for !=. In particular,
	// an absent boolean must not trigger a rule for an explicit false value.
	if value.State != "scalar" {
		return false
	}
	var tokens []string
	switch {
	case value.Boolean != nil:
		token := "0"
		if *value.Boolean {
			token = "1"
		}
		tokens = []string{token}
	case value.Text != nil:
		tokens = []string{*value.Text}
	case len(value.JSON) != 0:
		raw := bytes.TrimSpace(value.JSON)
		var selected []*string
		if len(raw) == 0 || raw[0] != '[' || json.Unmarshal(raw, &selected) != nil {
			return false
		}
		for _, entry := range selected {
			if entry == nil {
				return false
			}
			tokens = append(tokens, *entry)
		}
	default:
		return false
	}
	if rule.Operator == FieldNotEmpty {
		for _, token := range tokens {
			if token != "" {
				return true
			}
		}
		return false
	}
	for _, token := range tokens {
		if token == rule.Value {
			return rule.Operator == FieldEqual
		}
	}
	return rule.Operator == FieldNotEqual
}
