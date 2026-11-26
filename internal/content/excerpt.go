package content

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxExcerptBytes applies to the authored plain text in every locale. A reader
// may generate a shorter preview from the body when an author leaves it blank.
const MaxExcerptBytes = 16 << 10

func ValidExcerpt(value string) bool {
	if len(value) > MaxExcerptBytes || !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if r == '\t' || r == '\n' || r == '\r' {
			continue
		}
		if unicode.IsControl(r) || r == '\ufffe' || r == '\uffff' {
			return false
		}
	}
	return true
}

// Read the exact native member, skipping arbitrary module payloads. Historical
// documents with differently cased keys cannot opt into a new public field.
func nativeExcerpt(body json.RawMessage) (string, error) {
	var header struct {
		Format  string  `json:"format"`
		Version int     `json:"version"`
		Excerpt *string `json:"excerpt"`
	}
	if err := jsonv2.Unmarshal(body, &header); err != nil || header.Format != documentFormat ||
		header.Version != 1 || header.Excerpt == nil || !ValidExcerpt(*header.Excerpt) {
		return "", errors.New("excerpt: expected a native plain-text string of at most 16384 UTF-8 bytes")
	}
	if strings.TrimSpace(*header.Excerpt) == "" {
		return "", nil
	}
	return *header.Excerpt, nil
}

// ReadExcerpt returns the author's original text. Missing, blank or invalid
// historical values leave the caller free to generate a preview.
func ReadExcerpt(body json.RawMessage) string {
	// Most revisions have no excerpt. Avoid decoding their blocks a second
	// time, while still recognizing an escaped spelling of the member name.
	if !bytes.Contains(body, []byte(`"excerpt"`)) && !bytes.Contains(body, []byte(`\u`)) {
		return ""
	}
	value, _ := nativeExcerpt(body)
	return value
}
