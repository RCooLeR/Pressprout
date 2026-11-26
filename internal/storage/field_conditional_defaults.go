package storage

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"slices"

	"github.com/google/uuid"
)

// ConditionalDefault describes one insertion rule. The outer condition groups
// are alternatives; predicates in a group must all match the current row or
// one of its enclosing rows.
type ConditionalDefault struct {
	When  [][]FieldPredicate `json:"when"`
	Value FieldDefault       `json:"value"`
}

// ConditionalDefaults keeps definitions comparable across imports and schema
// versions. Rule order is significant because the first matching default wins.
type ConditionalDefaults string

const maxConditionalDefaults = 8

func NewConditionalDefaults(rules []ConditionalDefault) (ConditionalDefaults, error) {
	if len(rules) == 0 {
		return "", nil
	}
	if len(rules) > maxConditionalDefaults {
		return "", fmt.Errorf("%w: at most %d conditional defaults per field", ErrInvalid, maxConditionalDefaults)
	}
	for _, rule := range rules {
		if len(rule.When) == 0 || rule.Value == "" {
			return "", fmt.Errorf("%w: a conditional default requires conditions and a value", ErrInvalid)
		}
		if _, err := NewFieldConditions(rule.When); err != nil {
			return "", err
		}
		if canonical, err := NewFieldDefault([]byte(rule.Value)); err != nil || canonical != rule.Value {
			return "", fmt.Errorf("%w: invalid conditional default value", ErrInvalid)
		}
	}
	raw, err := json.Marshal(rules)
	if err != nil || len(raw) > maxFieldConditionBytes {
		return "", fmt.Errorf("%w: conditional defaults exceed their encoding limits", ErrInvalid)
	}
	return ConditionalDefaults(raw), nil
}

func (c ConditionalDefaults) MarshalJSON() ([]byte, error) {
	if c == "" {
		return []byte("null"), nil
	}
	return []byte(c), nil
}

func (c *ConditionalDefaults) UnmarshalJSON(raw []byte) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '[' || len(raw) > retainedJSONExpansion*maxFieldConditionBytes {
		return fmt.Errorf("%w: conditional defaults require a bounded array", ErrInvalid)
	}
	var rules []ConditionalDefault
	if err := jsonv2.Unmarshal(raw, &rules, jsonv2.RejectUnknownMembers(true)); err != nil {
		return fmt.Errorf("%w: malformed conditional defaults", ErrInvalid)
	}
	value, err := NewConditionalDefaults(rules)
	if err == nil {
		*c = value
	}
	return err
}

func (c ConditionalDefaults) rules() ([]ConditionalDefault, error) {
	if c == "" {
		return nil, nil
	}
	var rules []ConditionalDefault
	if len(c) > maxFieldConditionBytes || jsonv2.Unmarshal([]byte(c), &rules, jsonv2.RejectUnknownMembers(true)) != nil {
		return nil, fmt.Errorf("%w: malformed conditional defaults", ErrInvalid)
	}
	canonical, err := NewConditionalDefaults(rules)
	if err != nil || canonical != c {
		return nil, fmt.Errorf("%w: invalid conditional defaults", ErrInvalid)
	}
	return rules, nil
}

func (f FieldDefinition) validateConditionalDefaults(defs map[uuid.UUID]FieldDefinition, allowed map[string]bool) error {
	rules, err := f.ConditionalDefaults.rules()
	if err != nil {
		return err
	}
	if f.Choices != "" && allowed == nil {
		choices, err := f.Choices.Options()
		if err != nil {
			return err
		}
		allowed = choiceIndex(choices)
	}
	for _, rule := range rules {
		if _, err := ValidateFieldConditionScope(f, rule.When, defs); err != nil {
			return err
		}
		if err := f.validateEditorDefault(rule.Value, allowed); err != nil {
			return err
		}
	}
	return nil
}

// Remove the entire rule if even one branch refers to a hidden controller.
// Both its comparison and its proposed value may contain privileged text.
func (c ConditionalDefaults) visibleTo(hidden map[uuid.UUID]bool) ConditionalDefaults {
	rules, err := c.rules()
	if err != nil {
		return ""
	}
	visible := slices.DeleteFunc(rules, func(rule ConditionalDefault) bool {
		return conditionUsesHiddenController(rule.When, hidden)
	})
	if len(visible) == len(rules) {
		return c
	}
	projected, _ := NewConditionalDefaults(visible) // A subset of validated rules stays within all bounds.
	return projected
}
