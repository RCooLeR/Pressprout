package content

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// SEO contains localized metadata overrides within a native revision.
type SEO struct {
	CanonicalContentID uuid.UUID `json:"canonical_content_id,omitzero"`
	ImageVersionID     uuid.UUID `json:"image_version_id,omitzero"`
	Title              string    `json:"title,omitempty"`
	Description        string    `json:"description,omitempty"`
	SocialTitle        string    `json:"social_title,omitempty"`
	SocialDescription  string    `json:"social_description,omitempty"`
	TwitterTitle       string    `json:"twitter_title,omitempty"`
	TwitterDescription string    `json:"twitter_description,omitempty"`
	NoIndex            bool      `json:"noindex,omitempty"`
	NoFollow           bool      `json:"nofollow,omitempty"`
	NoArchive          bool      `json:"noarchive,omitempty"`
	NoSnippet          bool      `json:"nosnippet,omitempty"`
	NoImageIndex       bool      `json:"noimageindex,omitempty"`
	NoTranslate        bool      `json:"notranslate,omitempty"`
	MaxSnippet         *int      `json:"max_snippet,omitempty"`
	MaxVideoPreview    *int      `json:"max_video_preview,omitempty"`
	MaxImagePreview    string    `json:"max_image_preview,omitempty"`
}

// ReadSEO reads SEO overrides from a version 1 native revision. Historical
// metadata that fails validation can still contribute valid crawler restrictions.
func ReadSEO(raw json.RawMessage) SEO {
	if trimmed := bytes.TrimSpace(raw); len(trimmed) == 0 || trimmed[0] != '{' {
		return SEO{}
	}
	var fields struct {
		Format  json.RawMessage `json:"format"`
		Version json.RawMessage `json:"version"`
		SEO     json.RawMessage `json:"seo"`
	}
	// Validate the document while skipping unrelated values in place. Match
	// header names exactly and retain the last value on historical duplicate
	// keys, even when an earlier encoding has the wrong type.
	if err := jsonv2.Unmarshal(raw, &fields, jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true)); err != nil {
		return SEO{}
	}
	var format string
	var version int
	if json.Unmarshal(fields.Format, &format) != nil || format != documentFormat ||
		json.Unmarshal(fields.Version, &version) != nil || version != 1 {
		return SEO{}
	}
	value, err := parseSEO(fields.SEO)
	if err != nil {
		value.CanonicalContentID = uuid.Nil
		value.ImageVersionID = uuid.Nil
		value.Title, value.Description = "", ""
		value.SocialTitle, value.SocialDescription = "", ""
		value.TwitterTitle, value.TwitterDescription = "", ""
	}
	return value
}

func parseSEO(raw json.RawMessage) (SEO, error) {
	if len(raw) == 0 {
		return SEO{}, nil
	}
	var fields map[string]json.RawMessage
	if err := decodeObject(raw, &fields); err != nil {
		return SEO{}, fmt.Errorf("seo: expected an object")
	}
	var result SEO
	var firstError error
	invalid := func(key, expectation string) {
		if firstError == nil {
			firstError = fmt.Errorf("seo.%s: expected %s", key, expectation)
		}
	}
	if value, found := fields["canonical_content_id"]; found {
		var rawID string
		id := uuid.Nil
		if json.Unmarshal(value, &rawID) == nil {
			id, _ = uuid.Parse(rawID)
		}
		if id == uuid.Nil || id.String() != rawID {
			invalid("canonical_content_id", "a content UUID")
		} else {
			result.CanonicalContentID = id
		}
		delete(fields, "canonical_content_id")
	}
	if value, found := fields["image_version_id"]; found {
		var rawID string
		id := uuid.Nil
		if json.Unmarshal(value, &rawID) == nil {
			id, _ = uuid.Parse(rawID)
		}
		if id == uuid.Nil || id.String() != rawID {
			invalid("image_version_id", "a media version UUID")
		} else {
			result.ImageVersionID = id
		}
		delete(fields, "image_version_id")
	}
	// Keep checking after the first error so historical revisions can still
	// retain every well-formed restriction in the same metadata object.
	for _, field := range []struct {
		key   string
		value *string
		limit int
	}{
		{"title", &result.Title, 256}, {"description", &result.Description, 512},
		{"social_title", &result.SocialTitle, 256}, {"social_description", &result.SocialDescription, 512},
		{"twitter_title", &result.TwitterTitle, 256}, {"twitter_description", &result.TwitterDescription, 512},
	} {
		if value, found := fields[field.key]; found {
			if !seoText(value, field.value, field.limit) {
				invalid(field.key, fmt.Sprintf("plain text up to %d characters", field.limit))
			}
			delete(fields, field.key)
		}
	}
	for _, field := range []struct {
		key   string
		value *bool
	}{
		{"noindex", &result.NoIndex}, {"nofollow", &result.NoFollow}, {"noarchive", &result.NoArchive},
		{"nosnippet", &result.NoSnippet}, {"noimageindex", &result.NoImageIndex}, {"notranslate", &result.NoTranslate},
	} {
		if raw, found := fields[field.key]; found {
			switch string(raw) {
			case "true":
				*field.value = true
			case "false":
			default:
				invalid(field.key, "a boolean")
			}
			delete(fields, field.key)
		}
	}
	for _, field := range []struct {
		key   string
		value **int
	}{
		{"max_snippet", &result.MaxSnippet}, {"max_video_preview", &result.MaxVideoPreview},
	} {
		if raw, found := fields[field.key]; found {
			var number *int32
			if json.Unmarshal(raw, &number) != nil || number == nil || *number < -1 {
				invalid(field.key, "an integer from -1 through 2147483647")
			} else {
				value := int(*number)
				*field.value = &value
			}
			delete(fields, field.key)
		}
	}
	if raw, found := fields["max_image_preview"]; found {
		var size string
		if err := jsonv2.Unmarshal(raw, &size); err == nil && (size == "none" || size == "standard" || size == "large") {
			result.MaxImagePreview = size
		} else {
			invalid("max_image_preview", "none, standard, or large")
		}
		delete(fields, "max_image_preview")
	}
	if firstError == nil && len(fields) != 0 {
		unknown := slices.Sorted(maps.Keys(fields))[0]
		firstError = fmt.Errorf("seo: unrecognized metadata field %q", unknown[:min(len(unknown), 64)])
	}
	return result, firstError
}

func seoText(raw json.RawMessage, dst *string, limit int) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) > 0 && raw[0] == '"' && jsonv2.Unmarshal(raw, dst) == nil &&
		ValidSEOChars(*dst, limit)
}

// ValidSEOText reports whether a value meets the native metadata byte-bounded text contract.
func ValidSEOText(value string, maxBytes int) bool {
	return len(value) <= maxBytes && utf8.ValidString(value) && strings.IndexFunc(value, unicode.IsControl) == -1
}

// ValidSEOChars reports whether a value is valid plain UTF-8 text of at most maxChars characters.
func ValidSEOChars(value string, maxChars int) bool {
	return utf8.ValidString(value) && utf8.RuneCountInString(value) <= maxChars && strings.IndexFunc(value, unicode.IsControl) == -1
}
