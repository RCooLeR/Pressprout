package storage

import (
	jsonv1 "encoding/json"
	json "encoding/json/v2"
	"fmt"
	"unicode/utf8"

	"github.com/RCooLeR/Pressprout/internal/content"
)

type FieldChoice struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// FieldChoices stores canonical JSON internally so versioned field definitions
// remain comparable by value. The wire representation is an ordered array.
// Its zero value leaves existing text fields open to any valid text.
type FieldChoices string

func NewFieldChoices(options []FieldChoice) (FieldChoices, error) {
	if len(options) == 0 {
		return "", nil
	}
	if err := validateChoiceOptions(options); err != nil {
		return "", err
	}
	raw, err := jsonv1.Marshal(options)
	if err != nil {
		return "", err
	}
	if len(raw) > MaxJSONBytes {
		return "", fmt.Errorf("%w: choice definitions exceed the schema size limit", ErrInvalid)
	}
	return FieldChoices(raw), nil
}

func (c FieldChoices) MarshalJSON() ([]byte, error) {
	if c == "" {
		return []byte("null"), nil
	}
	return []byte(c), nil
}

func (c *FieldChoices) UnmarshalJSON(raw []byte) error {
	if len(raw) > retainedJSONExpansion*MaxJSONBytes {
		return fmt.Errorf("%w: choice definitions exceed the schema size limit", ErrInvalid)
	}
	var wire []struct {
		Value *string `json:"value"`
		Label *string `json:"label"`
	}
	if err := json.Unmarshal(raw, &wire, json.RejectUnknownMembers(true)); err != nil {
		return fmt.Errorf("%w: choices must be ordered value and label pairs", ErrInvalid)
	}
	options := make([]FieldChoice, 0, len(wire))
	for _, option := range wire {
		if option.Value == nil || option.Label == nil {
			return fmt.Errorf("%w: each choice requires a text value and label", ErrInvalid)
		}
		options = append(options, FieldChoice{Value: *option.Value, Label: *option.Label})
	}
	value, err := NewFieldChoices(options)
	if err != nil {
		return err
	}
	*c = value
	return nil
}

func (c FieldChoices) Options() ([]FieldChoice, error) {
	if c == "" {
		return nil, nil
	}
	var options []FieldChoice
	if len(c) > MaxJSONBytes || json.Unmarshal([]byte(c), &options, json.RejectUnknownMembers(true)) != nil {
		return nil, fmt.Errorf("%w: invalid choice definitions", ErrInvalid)
	}
	canonical, err := NewFieldChoices(options)
	if err != nil || canonical != c {
		return nil, fmt.Errorf("%w: choice definitions must use canonical encoding", ErrInvalid)
	}
	return options, nil
}

func validateChoiceOptions(options []FieldChoice) error {
	if len(options) > 1024 {
		return fmt.Errorf("%w: too many choices on one field", ErrInvalid)
	}
	seen := make(map[string]bool, len(options))
	for _, option := range options {
		if len(option.Value) > content.MaxChoiceValueBytes || len(option.Label) > 4096 || !portableText(option.Value) || !portableText(option.Label) || seen[option.Value] {
			return fmt.Errorf("%w: choices require bounded, distinct text values and labels", ErrInvalid)
		}
		seen[option.Value] = true
	}
	return nil
}

// Choice labels and ordering are presentation. Removing a token can strand a
// valid stored draft and closing an open text field can invalidate any value.
func choicesCompatible(previous, desired FieldChoices) bool {
	if previous == desired || desired == "" {
		return true
	}
	if previous == "" {
		return false
	}
	old, oldErr := previous.Options()
	next, err := desired.Options()
	if oldErr != nil || err != nil {
		return false
	}
	allowed := choiceIndex(next)
	for _, option := range old {
		if !allowed[option.Value] {
			return false
		}
	}
	return true
}

func choiceIndex(options []FieldChoice) map[string]bool {
	index := make(map[string]bool, len(options))
	for _, option := range options {
		index[option.Value] = true
	}
	return index
}

func validChoiceList(raw []byte, allowed map[string]bool, maxLength int) bool {
	var values []*string
	if len(raw) == 0 || raw[0] != '[' || json.Unmarshal(raw, &values) != nil {
		return false
	}
	return validChoiceTokens(values, allowed, maxLength)
}

func validChoiceTokens(values []*string, allowed map[string]bool, maxLength int) bool {
	if len(values) > 1024 {
		return false
	}
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		if value == nil || !portableText(*value) || len(*value) > content.MaxChoiceValueBytes || seen[*value] || allowed != nil && !allowed[*value] ||
			maxLength > 0 && utf8.RuneCountInString(*value) > maxLength {
			return false
		}
		seen[*value] = true
	}
	return true
}
