package importer

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const maxACFBytes = 16 << 20

type acfDefinitions map[string][]acfField

func (d acfDefinitions) unique(key string) (acfField, error) {
	fields := d[key]
	if len(fields) > 1 {
		return acfField{}, fmt.Errorf("ACF key %q is ambiguous across definitions and cannot be mapped by key alone", key)
	}
	if len(fields) == 1 {
		return fields[0], nil
	}
	return acfField{}, nil
}

type FieldMapping struct {
	FieldID    uuid.UUID                `json:"field_id"`
	Kind       string                   `json:"kind"`
	Layout     string                   `json:"layout,omitempty"`
	Layouts    map[string]LayoutMapping `json:"layouts,omitempty"`
	PostObject bool                     `json:"post_object,omitempty"`
}

// LayoutMapping identifies the synthetic layout container for an ACF layout name.
type LayoutMapping struct {
	FieldID uuid.UUID `json:"field_id"`
	Layout  string    `json:"layout"`
}

func convertFields(namespace uuid.UUID, item sourceItem, mapping map[string]FieldMapping, definitions acfDefinitions,
	attachments map[string]verifiedAttachment, resolve postObjectResolver) ([]storage.FieldValue, int, error) {
	values := map[string][]string{}
	references := map[string][]string{}
	for _, meta := range item.Meta {
		values[meta.Key] = append(values[meta.Key], meta.Value)
		if strings.HasPrefix(meta.Key, "_") && strings.HasPrefix(meta.Value, "field_") {
			references[meta.Value] = append(references[meta.Value], strings.TrimPrefix(meta.Key, "_"))
		}
	}
	keys := make([]string, 0, len(mapping))
	for key := range mapping {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	mapped := make([]storage.FieldValue, 0, len(keys))
	unmapped := 0
	for key, entries := range references {
		if _, ok := mapping[key]; !ok {
			unmapped += len(entries)
		}
	}
	for _, key := range keys {
		target := mapping[key]
		field, err := definitions.unique(key)
		if err != nil {
			return nil, unmapped, err
		}
		hasDefinition := field.Key != ""
		if hasDefinition && field.nested {
			return nil, unmapped, fmt.Errorf("ACF key %q is nested and cannot be materialized by this importer", key)
		}
		locations := references[key]
		if len(locations) == 0 && hasDefinition && len(values[field.Name]) != 0 {
			locations = []string{field.Name}
		}
		if len(locations) == 0 {
			continue
		}
		gallery := field.Type == "gallery" && target.Kind == "reference"
		if target.PostObject && len(locations) == 1 && len(values[locations[0]]) == 0 {
			// The hidden ACF key can remain after the source value is removed.
			continue
		}
		if len(locations) != 1 || len(values[locations[0]]) != 1 {
			if gallery {
				return nil, unmapped, errACFReferenceListInvalid
			}
			return nil, unmapped, fmt.Errorf("ACF key %q has missing or repeated metadata values", key)
		}
		v := storage.FieldValue{ID: uuid.NewSHA1(namespace, []byte(key)), FieldID: target.FieldID, Kind: target.Kind,
			State: "scalar", Ordinal: int64(len(mapped))}
		raw := values[locations[0]][0]
		if err := validateACFColor(field, raw); err != nil {
			return nil, unmapped, err
		}
		if gallery || (target.PostObject && acfReferenceList(field)) {
			if gallery && locations[0] != field.Name && len(values[field.Name]) != 0 {
				return nil, unmapped, errACFReferenceListInvalid
			}
			if refs := values["_"+locations[0]]; len(refs) != 0 && (len(refs) != 1 || refs[0] != key) {
				return nil, unmapped, errACFReferenceListInvalid
			}
			var selections []storage.FieldValue
			conditional := activeACFCondition(field.ConditionalLogic)
			if gallery {
				selections, err = materializeACFGallery(v, field, raw, attachments, conditional)
			} else {
				selections, err = materializeACFPostObjectList(v, field, raw, resolve, conditional)
			}
			if err != nil {
				return nil, unmapped, err
			}
			if len(selections) > storage.MaxFieldValues-len(mapped) {
				return nil, unmapped, errors.New("ACF exceeds the field value limit")
			}
			mapped = append(mapped, selections...)
			continue
		}
		if target.PostObject {
			if err := materializeACFPostObject(&v, field, raw, resolve); err != nil {
				return nil, unmapped, err
			}
		} else if acfAttachment(field.Type) && target.Kind == "reference" {
			if err := materializeACFAttachment(&v, field.Type, raw, attachments); err != nil {
				return nil, unmapped, err
			}
		} else if field.Multiple {
			choices, err := compileACFChoices(field)
			if err != nil {
				return nil, unmapped, err
			}
			options, err := choices.Options()
			if err != nil {
				return nil, unmapped, err
			}
			allowed := make(map[string]bool, len(options))
			for _, option := range options {
				allowed[option.Value] = true
			}
			if err = acfChoiceList(&v, raw, allowed); err != nil {
				return nil, unmapped, err
			}
		} else if err := acfValue(&v, field, raw); err != nil {
			return nil, unmapped, fmt.Errorf("ACF key %q: %w", key, err)
		}
		if len(mapped) == storage.MaxFieldValues {
			return nil, unmapped, errors.New("ACF exceeds the field value limit")
		}
		mapped = append(mapped, v)
	}
	return mapped, unmapped, nil
}

func scalarACF(value *storage.FieldValue, raw string) error {
	switch value.Kind {
	case "text":
		value.Text = &raw
	case "integer":
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return errors.New("expected a signed 64-bit integer")
		}
		value.Integer = &parsed
	case "decimal":
		value.Decimal = &raw
	case "boolean":
		if raw != "0" && raw != "1" {
			return errors.New("expected ACF boolean value 0 or 1")
		}
		parsed := raw == "1"
		value.Boolean = &parsed
	case "date":
		parsed, err := time.Parse("20060102", raw)
		if err != nil {
			return errors.New("expected ACF date value YYYYMMDD")
		}
		date := parsed.Format(time.DateOnly)
		value.Date = &date
	case "json":
		if !json.Valid([]byte(raw)) {
			return errors.New("expected ordinary JSON rather than serialized PHP")
		}
		value.JSON = json.RawMessage(raw)
	default:
		return errors.New("unsupported mapped scalar kind")
	}
	return nil
}
