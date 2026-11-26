package content

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"strings"
)

// EditorialSEOPatch changes only the named overrides on an existing revision.
// A present empty string restores text inheritance. A present false clears a
// robots directive. The absence of either field preserves its current value.
type EditorialSEOPatch struct {
	Title              *string `json:"title,omitzero"`
	Description        *string `json:"description,omitzero"`
	SocialTitle        *string `json:"social_title,omitzero"`
	SocialDescription  *string `json:"social_description,omitzero"`
	TwitterTitle       *string `json:"twitter_title,omitzero"`
	TwitterDescription *string `json:"twitter_description,omitzero"`
	NoIndex            *bool   `json:"noindex,omitzero"`
	NoFollow           *bool   `json:"nofollow,omitzero"`
}

func (p *EditorialSEOPatch) UnmarshalJSON(raw []byte) error {
	// The wire format distinguishes omission from clearing. Go pointer fields
	// alone would silently treat a JSON null as an omitted field.
	var fields map[string]jsontext.Value
	if err := jsonv2.Unmarshal(raw, &fields); err != nil {
		return err
	}
	if len(fields) == 0 {
		return errors.New("select at least one SEO field")
	}
	for _, value := range fields {
		if value.Kind() == 'n' {
			return errors.New("SEO patch fields require a string or boolean")
		}
	}
	type wire EditorialSEOPatch
	var parsed wire
	if err := jsonv2.Unmarshal(raw, &parsed, jsonv2.RejectUnknownMembers(true)); err != nil {
		return err
	}
	*p = EditorialSEOPatch(parsed)
	return nil
}

// EditorialSEOMetadata validates the three members a database page projects.
// This lets the list show legacy bodies without sending their blocks to the desk.
func EditorialSEOMetadata(format, version, metadata json.RawMessage) (SEO, bool) {
	var marker string
	var number int
	if jsonv2.Unmarshal(format, &marker) != nil || marker != documentFormat ||
		jsonv2.Unmarshal(version, &number) != nil || number != 1 {
		return SEO{}, false
	}
	if len(metadata) != 0 && !jsontext.Value(metadata).IsValid() {
		return SEO{}, false
	}
	seo, err := parseSEO(metadata)
	return seo, err == nil
}

// ReadEditorialSEO applies the same eligibility checks as a metadata write.
// Use it when a caller already has the body, including a stale-version reply.
func ReadEditorialSEO(body json.RawMessage) (SEO, bool) {
	member, err := locateEditorialSEO(body)
	return member.seo, err == nil
}

// ApplyEditorialSEOPatch replaces the SEO object in place in the JSON text.
// Re-encoding the entire document would rewrite unknown module payloads and
// historical WordPress blocks every time an editor changed a search title.
func ApplyEditorialSEOPatch(body json.RawMessage, patch EditorialSEOPatch) (json.RawMessage, bool, error) {
	if patch == (EditorialSEOPatch{}) {
		return nil, false, errors.New("select at least one SEO field")
	}
	encoded, err := jsonv2.Marshal(patch)
	if err != nil {
		return nil, false, err
	}
	if _, err := parseSEO(encoded); err != nil {
		return nil, false, err
	}
	member, err := locateEditorialSEO(body)
	if err != nil {
		return nil, false, err
	}
	// The validated override fields are all scalars. Keep untouched fields as
	// raw values, including explicit false, zero limits and inherited strings.
	fields := map[string]json.RawMessage{}
	if len(member.raw) != 0 {
		if err := json.Unmarshal(member.raw, &fields); err != nil {
			return nil, false, err
		}
	}
	var updates map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &updates); err != nil {
		return nil, false, err
	}
	changed := false
	for key, next := range updates {
		// Decode strings before comparison so alternate JSON escapes in an
		// imported revision do not create an unnecessary new revision.
		var oldValue, newValue any
		if previous, ok := fields[key]; ok {
			if err := json.Unmarshal(previous, &oldValue); err != nil {
				return nil, false, err
			}
		}
		if err := json.Unmarshal(next, &newValue); err != nil {
			return nil, false, err
		}
		clear := newValue == "" || newValue == false
		if oldValue == newValue || (oldValue == nil && clear) {
			continue
		}
		if clear {
			delete(fields, key)
		} else {
			fields[key] = next
		}
		changed = true
	}
	if !changed {
		return body, false, nil
	}
	replacement, err := json.Marshal(fields)
	if err != nil {
		return nil, false, err
	}
	result := make([]byte, 0, len(body)-(member.end-member.start)+len(replacement)+7)
	result = append(result, body[:member.start]...)
	if len(member.raw) == 0 {
		result = append(result, `,"seo":`...)
	}
	result = append(result, replacement...)
	result = append(result, body[member.end:]...)
	return result, true, nil
}

type seoMember struct {
	raw        json.RawMessage
	start, end int
	seo        SEO
}

// Locate the exact byte range of the SEO value, or the closing brace for an
// insertion. Skip unrelated values without decoding their numbers or strings.
func locateEditorialSEO(body json.RawMessage) (seoMember, error) {
	invalid := errors.New("the saved revision has no editable native SEO envelope")
	dec := jsontext.NewDecoder(bytes.NewReader(body))
	first, err := dec.ReadToken()
	if err != nil || first.Kind() != '{' {
		return seoMember{}, invalid
	}
	var format, version, metadata json.RawMessage
	var start, end int
	for dec.PeekKind() != '}' {
		name, err := dec.ReadToken()
		if err != nil || name.Kind() != '"' {
			return seoMember{}, invalid
		}
		key := name.String()
		switch key {
		case "format", "version", "seo":
			value, err := dec.ReadValue()
			if err != nil {
				return seoMember{}, invalid
			}
			hi := int(dec.InputOffset())
			lo := hi - len(value)
			switch key {
			case "format":
				format = body[lo:hi]
			case "version":
				version = body[lo:hi]
			case "seo":
				metadata, start, end = body[lo:hi], lo, hi
			}
		default:
			if strings.EqualFold(key, "seo") || strings.EqualFold(key, "format") || strings.EqualFold(key, "version") || dec.SkipValue() != nil {
				return seoMember{}, invalid
			}
		}
	}
	if _, err := dec.ReadToken(); err != nil {
		return seoMember{}, invalid
	}
	if metadata == nil {
		start = int(dec.InputOffset()) - 1
		end = start
	}
	if _, err := dec.ReadToken(); err != io.EOF {
		return seoMember{}, invalid
	}
	seo, editable := EditorialSEOMetadata(format, version, metadata)
	if !editable {
		return seoMember{seo: seo}, invalid
	}
	return seoMember{raw: metadata, start: start, end: end, seo: seo}, nil
}
