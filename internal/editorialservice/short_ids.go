package editorialservice

import (
	"bytes"
	"encoding/json/jsontext"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

const shortIDLength = 8

var (
	quotedUUID     = regexp.MustCompile(`"[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}"`)
	quotedShortID  = regexp.MustCompile(`"[0-9a-f]{8}"`)
	shortIDPattern = regexp.MustCompile(`^[0-9a-f]{8}$`)
)

// ShortIDs writes the IDs of one set, such as the values of an article or the
// fields of a type, as their last eight characters. An AI agent reads and
// repeats an ID many times, and a complete UUID costs it several times as many
// tokens. The end of a UUID is random in every version, so a short ID stays the
// same when the article changes. Two IDs with the same end keep their full form.
type ShortIDs struct {
	full  map[string]uuid.UUID
	short map[uuid.UUID]string
}

func newShortIDs(ids []uuid.UUID) ShortIDs {
	set := ShortIDs{full: make(map[string]uuid.UUID, len(ids)), short: make(map[uuid.UUID]string, len(ids))}
	taken := make(map[string]bool)
	for _, id := range ids {
		if id == uuid.Nil {
			continue
		}
		text := id.String()
		tail := text[len(text)-shortIDLength:]
		if other, found := set.full[tail]; found && other != id {
			taken[tail] = true
			continue
		}
		set.full[tail] = id
	}
	for tail, id := range set.full {
		if taken[tail] {
			delete(set.full, tail)
			continue
		}
		set.short[id] = tail
	}
	return set
}

// ValueShortIDs covers the value and row IDs of an article's fields.
func ValueShortIDs(values []storage.FieldValue) ShortIDs {
	ids := make([]uuid.UUID, 0, len(values))
	for _, value := range values {
		ids = append(ids, value.ID)
		if value.RowID != nil {
			ids = append(ids, *value.RowID)
		}
	}
	return newShortIDs(ids)
}

// FieldShortIDs covers the fields of a content type.
func FieldShortIDs(fields []storage.FieldDefinition) ShortIDs {
	ids := make([]uuid.UUID, len(fields))
	for i, field := range fields {
		ids[i] = field.ID
	}
	return newShortIDs(ids)
}

// Of returns the short form of id, or its full form when it has none.
func (s ShortIDs) Of(id uuid.UUID) string {
	if short, ok := s.short[id]; ok {
		return short
	}
	return id.String()
}

// Resolve accepts a full or a short ID.
func (s ShortIDs) Resolve(text string) (uuid.UUID, bool) {
	if id, ok := s.full[text]; ok {
		return id, true
	}
	id, err := uuid.Parse(text)
	return id, err == nil
}

// Shorten replaces the IDs of the set in an encoded JSON document. IDs of other
// records, such as articles and files, stay complete.
func (s ShortIDs) Shorten(body []byte) []byte {
	return quotedUUID.ReplaceAllFunc(body, func(quoted []byte) []byte {
		id, err := uuid.ParseBytes(quoted[1 : len(quoted)-1])
		if err != nil {
			return quoted
		}
		if short, ok := s.short[id]; ok {
			return []byte(`"` + short + `"`)
		}
		return quoted
	})
}

// MayHaveShortIDs is a cheap check before an article is read to expand them.
func MayHaveShortIDs(raw []byte) bool { return quotedShortID.Match(raw) }

// ExpandShortIDs replaces short IDs in the arguments of a save. Only members
// that name a value or a field are read as IDs: the same characters inside a
// title or a text stay as they are.
func ExpandShortIDs(raw []byte, values, fields ShortIDs) ([]byte, *ValuePatchError) {
	decoder := jsontext.NewDecoder(bytes.NewReader(raw))
	var out bytes.Buffer
	encoder := jsontext.NewEncoder(&out)
	for {
		token, err := decoder.ReadToken()
		if err != nil {
			if err != io.EOF || out.Len() == 0 {
				return raw, nil // The strict parser of the operation reports the syntax.
			}
			return bytes.TrimSpace(out.Bytes()), nil
		}
		if token.Kind() == '"' && shortIDPattern.MatchString(token.String()) {
			pointer := string(decoder.StackPointer())
			if set, what := shortIDPlace(pointer, values, fields); what != "" && !isObjectName(decoder) {
				id, ok := set.Resolve(token.String())
				if !ok {
					return nil, &ValuePatchError{Pointer: pointer, Reason: fmt.Sprintf("no %s ends in %q; read it again and use its current ID", what, token.String())}
				}
				token = jsontext.String(id.String())
			}
		}
		if err := encoder.WriteToken(token); err != nil {
			return raw, nil
		}
	}
}

// isObjectName reports whether the token just read is a member name.
func isObjectName(decoder *jsontext.Decoder) bool {
	kind, length := decoder.StackIndex(decoder.StackDepth())
	return kind == '{' && length%2 == 1
}

func shortIDPlace(pointer string, values, fields ShortIDs) (ShortIDs, string) {
	parts := strings.Split(strings.TrimPrefix(pointer, "/"), "/")
	name := parts[len(parts)-1]
	switch {
	case parts[0] == "values" && len(parts) == 3 && name == "field_id":
		return fields, "field of this type"
	case parts[0] != "changes" || len(parts) < 3:
		return ShortIDs{}, ""
	case parts[1] == "values" && len(parts) == 4 && name == "field_id":
		return fields, "field of this type"
	case parts[1] == "remove_values" && len(parts) == 3,
		parts[1] == "set_values" && len(parts) == 4 && name == "value_id",
		parts[1] == "add_values" && len(parts) == 4 && (name == "parent_value_id" || name == "after" || name == "before"):
		return values, "value of this article"
	case parts[1] == "add_values" && isAddValueFieldIDPath(parts[2:]):
		return fields, "field of this type"
	}
	return ShortIDs{}, ""
}

// isAddValueFieldIDPath matches structural add_values paths (<idx>/field_id or
// <idx>/children/<idx>/.../field_id) while ignoring keys inside json_value payloads.
func isAddValueFieldIDPath(tail []string) bool {
	if len(tail) < 2 || len(tail)%2 != 0 || tail[len(tail)-1] != "field_id" {
		return false
	}
	for i := 1; i < len(tail)-1; i += 2 {
		if tail[i] != "children" {
			return false
		}
	}
	return true
}
