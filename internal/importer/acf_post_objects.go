package importer

import (
	"bytes"
	"errors"
	"slices"
	"strconv"

	json "encoding/json/v2"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type postObjectResolver func(field acfField, raw string) (uuid.UUID, error)

func acfCustomPostObjectKind(kind string) bool {
	return mappingKey.MatchString(kind) && acfKind(kind) == "custom_or_unknown"
}

func acfNativePostObject(kind string) bool {
	return kind == "post_object" || kind == "relationship"
}

func acfReferenceList(field acfField) bool {
	return field.Type == "relationship" || (field.Type == "post_object" && field.Multiple)
}

func acfReferenceListBounds(field acfField) (minimum, maximum int, err error) {
	minimum, err = acfRowLimit(field.MinRows)
	if err != nil {
		return 0, 0, err
	}
	maximum, err = acfRowLimit(field.MaxRows)
	if err == nil && maximum > 0 && minimum > maximum {
		err = errors.New("ACF reference list min exceeds max")
	}
	return minimum, maximum, err
}

func acfPostObjectUnsupported(field acfField) string {
	switch {
	case !acfReferenceList(field) && (field.Multiple || !acfDisabledPostObjectFlag(field.MultipleValue)):
		return "multiple_selection"
	case !acfDisabledPostObjectFlag(field.Bidirectional) || acfConfiguredPostObjectFilter(field.BidirectionalTarget):
		return "bidirectional_selection"
	case len(field.SubFields) > 0 || len(field.Layouts) > 0:
		return "nested_selector"
	}
	taxonomies, taxonomyErr := acfPostTaxonomies(field)
	if taxonomyErr != nil || (!acfNativePostObject(field.Type) && len(taxonomies) != 0) {
		return "taxonomy_filter"
	}
	_, typeErr := acfPostTypes(field)
	_, statusErr := acfPostStatuses(field)
	if typeErr != nil || statusErr != nil {
		return "invalid_post_filter"
	}
	if acfReferenceList(field) {
		if _, _, err := acfReferenceListBounds(field); err != nil {
			return "invalid_selection_limits"
		}
	}
	return ""
}

func acfConfiguredPostObjectFilter(raw []byte) bool {
	values, err := acfPostFilter(raw)
	return err != nil || len(values) != 0
}

func acfDisabledPostObjectFlag(raw []byte) bool {
	switch string(bytes.TrimSpace(raw)) {
	case "", "null", "false", "0", `"0"`, `""`:
		return true
	default:
		return false
	}
}

func acfPostTypes(field acfField) ([]string, error) {
	return acfPostFilter(field.PostType)
}

func acfPostStatuses(field acfField) ([]string, error) {
	return acfPostFilter(field.PostStatus)
}

// PHP may serialize a sparse array of selected values as a numeric-keyed
// JSON object. Indexes carry no filter semantics.
func acfPostFilter(raw []byte) ([]string, error) {
	values, err := acfPostFilterValues(raw)
	if err != nil {
		return nil, err
	}
	for _, value := range values {
		if !mappingKey.MatchString(value) {
			return nil, errors.New("invalid ACF post object filter value")
		}
	}
	return values, nil
}

func acfPostFilterValues(raw []byte) ([]string, error) {
	raw = bytes.TrimSpace(raw)
	if acfDisabledPostObjectFlag(raw) {
		return nil, nil
	}
	var values []string
	switch raw[0] {
	case '[':
		if err := json.Unmarshal(raw, &values); err != nil {
			return nil, errors.New("invalid ACF post object filter")
		}
	case '{':
		var sparse map[string]string
		if err := json.Unmarshal(raw, &sparse); err != nil {
			return nil, errors.New("invalid ACF post object filter")
		}
		for index, value := range sparse {
			n, err := strconv.ParseUint(index, 10, 32)
			if err != nil || strconv.FormatUint(n, 10) != index {
				return nil, errors.New("invalid ACF post object filter index")
			}
			values = append(values, value)
		}
	default:
		return nil, errors.New("invalid ACF post object filter")
	}
	if len(values) > 128 {
		return nil, errors.New("ACF post object filter exceeds the entry limit")
	}
	slices.Sort(values)
	return slices.Compact(values), nil
}

var errACFPostObjectUnmapped = errors.New("ACF post object has no destination content mapping")
var errACFPostTaxonomyMismatch = errors.New("ACF post selection requires source term assignments that match its taxonomy filter")
var errACFReferenceListInvalid = errors.New("invalid ACF reference list")

// Both article selectors and galleries persist ordered IDs. Derive each
// occurrence from its field occurrence and target so reordering changes only
// ordinals, and repeated parent rows remain distinct.
func materializeACFReferenceList(value storage.FieldValue, field acfField, raw string, conditional bool, materialize func(*storage.FieldValue, string) error) ([]storage.FieldValue, error) {
	if raw == "0" || raw == "b:0;" {
		raw = ""
	}
	selections, err := readACFPositionalList(raw, 19, storage.MaxFieldValues, true)
	if err != nil {
		return nil, errACFReferenceListInvalid
	}
	minimum, maximum, err := acfReferenceListBounds(field)
	// Storage checks the registered conditional rules against the complete
	// occurrence tree. A hidden list or ancestor can waive its lower bound.
	if err != nil || (maximum > 0 && len(selections) > maximum) ||
		(!conditional && (len(selections) < minimum || (len(selections) == 0 && field.Required))) {
		return nil, errACFReferenceListInvalid
	}
	if len(selections) == 0 {
		value.State = "null"
		return []storage.FieldValue{value}, nil
	}
	values := make([]storage.FieldValue, 0, len(selections))
	seenSource := make(map[string]bool, len(selections))
	seenTarget := make(map[uuid.UUID]bool, len(selections))
	for _, selection := range selections {
		if !attachmentID(selection) || seenSource[selection] {
			return nil, errACFReferenceListInvalid
		}
		seenSource[selection] = true
		occurrence := value
		if err := materialize(&occurrence, selection); err != nil {
			return nil, err
		}
		target := *occurrence.Reference
		if seenTarget[target] {
			return nil, errACFReferenceListInvalid
		}
		seenTarget[target] = true
		occurrence.ID = uuid.NewSHA1(value.ID, target[:])
		occurrence.Ordinal += int64(len(values))
		values = append(values, occurrence)
	}
	return values, nil
}

func materializeACFPostObjectList(value storage.FieldValue, field acfField, raw string, resolve postObjectResolver, conditional bool) ([]storage.FieldValue, error) {
	return materializeACFReferenceList(value, field, raw, conditional, func(selection *storage.FieldValue, id string) error {
		return materializeACFPostObject(selection, field, id, resolve)
	})
}

func materializeACFPostObject(value *storage.FieldValue, field acfField, raw string, resolve postObjectResolver) error {
	if raw == "" || raw == "0" {
		value.State = "null"
		return nil
	}
	if resolve == nil {
		return errACFPostObjectUnmapped
	}
	id, err := resolve(field, raw)
	if err != nil {
		return err
	}
	if id == uuid.Nil {
		return errACFPostObjectUnmapped
	}
	value.Reference = &id
	return nil
}
