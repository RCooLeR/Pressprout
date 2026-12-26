package storage

import (
	jsonv1 "encoding/json"
	json "encoding/json/v2"
	"fmt"
	"strings"
)

const maxFieldTargetTypes = 32

// FieldTargetTypes stores canonical JSON internally so versioned field
// definitions remain comparable by value. The wire representation is an ordered
// array of content type keys (bare "key" or qualified "namespace/key").
// Its zero value leaves article reference pickers open to every content type.
type FieldTargetTypes string

// NewFieldTargetTypes validates and canonically encodes a list of allowed
// target content type keys ("key" or "namespace/key").
func NewFieldTargetTypes(keys []string) (FieldTargetTypes, error) {
	if len(keys) == 0 {
		return "", nil
	}
	if len(keys) > maxFieldTargetTypes {
		return "", fmt.Errorf("%w: target_types accepts at most %d content types", ErrInvalid, maxFieldTargetTypes)
	}
	seen := make(map[string]bool, len(keys))
	for _, spec := range keys {
		if !validTargetTypeSpec(spec) || seen[spec] {
			return "", fmt.Errorf("%w: target_types requires distinct valid content type keys", ErrInvalid)
		}
		seen[spec] = true
	}
	raw, err := jsonv1.Marshal(keys)
	if err != nil {
		return "", err
	}
	if len(raw) > MaxJSONBytes {
		return "", fmt.Errorf("%w: target_types exceeds the schema size limit", ErrInvalid)
	}
	return FieldTargetTypes(raw), nil
}

func validTargetTypeSpec(spec string) bool {
	if spec == "" {
		return false
	}
	if ns, key, qualified := strings.Cut(spec, "/"); qualified {
		return !strings.ContainsRune(key, '/') && ValidateEditorialTypeKey(ns) == nil && ValidateEditorialTypeKey(key) == nil
	}
	return ValidateEditorialTypeKey(spec) == nil
}

func (t FieldTargetTypes) MarshalJSON() ([]byte, error) {
	if t == "" {
		return []byte("null"), nil
	}
	return []byte(t), nil
}

func (t *FieldTargetTypes) UnmarshalJSON(raw []byte) error {
	if string(raw) == "null" {
		*t = ""
		return nil
	}
	if len(raw) > retainedJSONExpansion*MaxJSONBytes {
		return fmt.Errorf("%w: target_types exceeds the schema size limit", ErrInvalid)
	}
	var keys []string
	if err := json.Unmarshal(raw, &keys); err != nil {
		return fmt.Errorf("%w: target_types must be an array of content type keys", ErrInvalid)
	}
	val, err := NewFieldTargetTypes(keys)
	if err != nil {
		return err
	}
	*t = val
	return nil
}

// Keys decodes the validated ordered list of target type specs.
func (t FieldTargetTypes) Keys() ([]string, error) {
	if t == "" {
		return nil, nil
	}
	var keys []string
	if len(t) > MaxJSONBytes || json.Unmarshal([]byte(t), &keys) != nil {
		return nil, fmt.Errorf("%w: invalid target_types definition", ErrInvalid)
	}
	canonical, err := NewFieldTargetTypes(keys)
	if err != nil || canonical != t {
		return nil, fmt.Errorf("%w: target_types must use canonical encoding", ErrInvalid)
	}
	return keys, nil
}

// Matches reports whether a content type with (namespace, key) is allowed.
func (t FieldTargetTypes) Matches(namespace, key string) bool {
	if t == "" {
		return true
	}
	keys, err := t.Keys()
	if err != nil {
		return false
	}
	for _, spec := range keys {
		if ns, k, qualified := strings.Cut(spec, "/"); qualified {
			if namespace == ns && key == k {
				return true
			}
		} else if key == spec {
			return true
		}
	}
	return false
}

// ValidateEditorialTypeKeys validates a slice of target type specs for list filtering.
func ValidateEditorialTypeKeys(keys []string) error {
	if len(keys) > maxFieldTargetTypes {
		return ErrInvalid
	}
	for _, spec := range keys {
		if !validTargetTypeSpec(spec) {
			return ErrInvalid
		}
	}
	return nil
}

// typeKeysClause builds an OR predicate matching content_types alias against bare or qualified specs.
func typeKeysClause(alias string, keys []string) (string, []any) {
	if len(keys) == 0 {
		return "", nil
	}
	parts := make([]string, 0, len(keys))
	args := make([]any, 0, len(keys)*2)
	for _, spec := range keys {
		if ns, k, qualified := strings.Cut(spec, "/"); qualified {
			parts = append(parts, "("+alias+".namespace=? AND "+alias+".api_key=?)")
			args = append(args, ns, k)
		} else {
			parts = append(parts, alias+".api_key=?")
			args = append(args, spec)
		}
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}
