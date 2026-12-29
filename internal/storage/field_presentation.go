package storage

import (
	"encoding/json"
	"fmt"
	"math/big"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// FieldPresentation holds how the desk draws a field and its rows. It is part
// of the schema version, but themes and the public API do not read it, and
// changing it leaves stored values alone. Format and the range bounds are the
// exceptions: the server also checks new values against them.
type FieldPresentation struct {
	// Hidden omits an optional field from the editor without removing its values.
	Hidden bool `json:"hidden,omitempty"`
	// Control picks the editing control: select, radio, button_group or
	// checkboxes for choices; checkbox or switch for true/false; range for
	// numbers; message for a field that only shows text to editors.
	Control string `json:"control,omitempty"`
	// Format narrows text values (email, url, time) or makes a JSON field a link.
	Format string `json:"format,omitempty"`
	// Width is the share of a row, in percent, so narrow fields sit side by side.
	Width       int    `json:"width,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	Prepend     string `json:"prepend,omitempty"`
	Append      string `json:"append,omitempty"`
	OnText      string `json:"on_text,omitempty"`
	OffText     string `json:"off_text,omitempty"`
	// Message is the text a message field shows.
	Message string `json:"message,omitempty"`
	// RangeMin, RangeMax and RangeStep bound a range control (decimal strings).
	RangeMin  string `json:"range_min,omitempty"`
	RangeMax  string `json:"range_max,omitempty"`
	RangeStep string `json:"range_step,omitempty"`
	// RowLayout draws a repeater's or layout's rows as blocks, a table or rows.
	RowLayout string `json:"row_layout,omitempty"`
	// RowTitle names the direct sub-field whose value summarizes a closed row.
	RowTitle uuid.UUID `json:"row_title,omitzero"`
	// ButtonLabel replaces "Add row" or "Add module".
	ButtonLabel string `json:"button_label,omitempty"`
	// Thumbnail and Description present a flexible layout in the module picker.
	Thumbnail   string `json:"thumbnail,omitempty"`
	Description string `json:"description,omitempty"`
}

// LayoutThumbnails are the built-in drawings a flexible layout can show in the
// module picker.
var LayoutThumbnails = map[string]bool{
	"hero": true, "cards": true, "accordion": true, "benefits": true, "cta": true, "slider": true, "stats": true,
	"tabs": true, "text-image": true, "quote": true, "list": true, "form": true, "gallery": true, "text": true,
}

var timeOfDayPattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9](:[0-5][0-9])?$`)

func presentationText(value string, limit int) bool {
	return portableText(value) && utf8.RuneCountInString(value) <= limit && strings.IndexFunc(value, unicode.IsControl) < 0
}

// validate checks the settings against the field's stored shape. Settings that
// do not fit the kind are refused rather than ignored, so a schema reads the
// same in every client.
func (p FieldPresentation) validate(f FieldDefinition) error {
	invalid := func(what string) error { return fmt.Errorf("%w: invalid field presentation: %s", ErrInvalid, what) }
	if p.Hidden && (f.Required || f.RequiredToPublish || f.MinRows > 0 || f.Kind == "container" || f.ParentID != uuid.Nil || f.EditorDefault != "" || f.ConditionalDefaults != "") {
		return invalid("only optional top-level values without defaults can be hidden")
	}
	for _, text := range []struct {
		value string
		limit int
	}{{p.Placeholder, 128}, {p.Prepend, 32}, {p.Append, 32}, {p.OnText, 32}, {p.OffText, 32}, {p.ButtonLabel, 64}, {p.Description, 280}} {
		if !presentationText(text.value, text.limit) {
			return invalid("text")
		}
	}
	if !portableText(p.Message) || utf8.RuneCountInString(p.Message) > 4000 {
		return invalid("message")
	}
	if p.Width != 0 && (p.Width < 10 || p.Width > 100) {
		return invalid("width")
	}
	choices := f.Choices != ""
	switch p.Control {
	case "":
	case "select", "radio", "button_group":
		if !choices || f.ChoiceList {
			return invalid("single-choice controls need choices")
		}
	case "checkboxes":
		if !choices || !f.ChoiceList {
			return invalid("checkboxes need a choice list")
		}
	case "checkbox", "switch":
		if f.Kind != "boolean" {
			return invalid("switches need a true/false field")
		}
	case "range":
		if f.Kind != "integer" && f.Kind != "decimal" {
			return invalid("ranges need a number field")
		}
	case "message":
		if f.Kind != "text" || f.Required || f.RequiredToPublish || f.VisibleInTheme() || f.Filterable || f.Searchable || choices || f.EditorDefault != "" ||
			f.ConditionalDefaults != "" || f.TextEditor != "" || f.ParentID == uuid.Nil && f.TranslationPolicy != "" && f.TranslationPolicy != "translated" {
			return invalid("message fields store no value")
		}
	default:
		return invalid("unknown control")
	}
	if (p.OnText != "" || p.OffText != "") && p.Control != "switch" {
		return invalid("captions belong to switches")
	}
	if p.Message != "" && p.Control != "message" {
		return invalid("only message fields show a message")
	}
	if p.Control == "range" {
		bounds := make([]*big.Rat, 3)
		for i, raw := range []string{p.RangeMin, p.RangeMax, p.RangeStep} {
			if raw == "" || !decimalPattern.MatchString(raw) {
				return invalid("range bounds")
			}
			bounds[i], _ = new(big.Rat).SetString(raw)
		}
		if bounds[0].Cmp(bounds[1]) >= 0 || bounds[2].Sign() <= 0 {
			return invalid("range bounds")
		}
		if f.Kind == "integer" && (!bounds[0].IsInt() || !bounds[1].IsInt() || !bounds[2].IsInt()) {
			return invalid("integer range bounds")
		}
	} else if p.RangeMin != "" || p.RangeMax != "" || p.RangeStep != "" {
		return invalid("range bounds belong to ranges")
	}
	switch p.Format {
	case "":
	case "email", "url", "time":
		if f.Kind != "text" || f.TextEditor != "" || choices || p.Control != "" {
			return invalid("formats need a plain text field")
		}
	case "link":
		if f.Kind != "json" || f.ChoiceList {
			return invalid("links need a JSON field")
		}
	default:
		return invalid("unknown format")
	}
	if (p.Placeholder != "" || p.Prepend != "" || p.Append != "") && !(f.Kind == "text" && f.TextEditor == "" && !choices || f.Kind == "integer" || f.Kind == "decimal" || f.Kind == "price") {
		return invalid("input decorations need a text or number input")
	}
	switch p.RowLayout {
	case "":
	case "block", "table", "row":
		if f.Kind != "container" || f.OneLayout {
			return invalid("row display belongs to repeaters, groups and layouts")
		}
	default:
		return invalid("unknown row display")
	}
	if (p.ButtonLabel != "" || p.RowTitle != uuid.Nil) && f.Kind != "container" {
		return invalid("row options belong to containers")
	}
	if p.Thumbnail != "" && !LayoutThumbnails[p.Thumbnail] {
		return invalid("unknown layout drawing")
	}
	return nil
}

// validateRelations checks, once every field is known, that a row summary names
// a direct value sub-field and that layout drawings sit on flexible layouts.
func (p FieldPresentation) validateRelations(f FieldDefinition, byID map[uuid.UUID]FieldDefinition) error {
	if p.RowTitle != uuid.Nil {
		child, ok := byID[p.RowTitle]
		if !ok || child.ParentID != f.ID || child.Kind == "container" || child.Presentation.Control == "message" {
			return fmt.Errorf("%w: a row summary must name a direct value sub-field", ErrInvalid)
		}
	}
	if p.Thumbnail != "" || p.Description != "" {
		if parent, ok := byID[f.ParentID]; !ok || !parent.OneLayout {
			return fmt.Errorf("%w: drawings and descriptions belong to flexible layouts", ErrInvalid)
		}
	}
	return nil
}

// acceptsScalar applies the format and range to one stored value. An empty text
// is accepted where the field is optional, as for other text fields.
func (p FieldPresentation) acceptsScalar(v FieldValue, required bool) bool {
	return p.scalarRejection(v, required) == ""
}

// scalarRejection returns a human-readable validation reason when v violates
// the field's presentation format or numeric range, or "" when accepted.
func (p FieldPresentation) scalarRejection(v FieldValue, required bool) string {
	switch p.Format {
	case "email", "url", "time":
		text := *v.Text
		if text == "" {
			if required {
				return fmt.Sprintf("text_value must not be empty for %s field", p.Format)
			}
			return ""
		}
		switch p.Format {
		case "email":
			if !ValidMailAddress(text) {
				return "text_value must be a valid email address"
			}
		case "url":
			if !validLinkAddress(text) {
				return "text_value must be a valid http(s), mailto, tel, or site-relative URL"
			}
		default:
			if !timeOfDayPattern.MatchString(text) {
				return "text_value must be a 24-hour time (HH:MM or HH:MM:SS)"
			}
		}
	case "link":
		if !validLinkValue(v.JSON) {
			return "json_value must be a link object with a valid url and optional title and target (_blank)"
		}
	}
	if p.Control == "range" {
		var value *big.Rat
		switch {
		case v.Integer != nil:
			value = new(big.Rat).SetInt64(*v.Integer)
		case v.Decimal != nil:
			value, _ = new(big.Rat).SetString(*v.Decimal)
		}
		low, _ := new(big.Rat).SetString(p.RangeMin)
		high, _ := new(big.Rat).SetString(p.RangeMax)
		if value == nil || value.Cmp(low) < 0 || value.Cmp(high) > 0 {
			return fmt.Sprintf("value must be between %s and %s", p.RangeMin, p.RangeMax)
		}
	}
	return ""
}

// validLinkAddress accepts absolute http, https, mailto and tel addresses and
// site-relative paths: what an editor can put behind a link.
func validLinkAddress(raw string) bool {
	if len(raw) > 2048 || strings.ContainsAny(raw, " \t\r\n") {
		return false
	}
	if strings.HasPrefix(raw, "/") {
		return !strings.HasPrefix(raw, "//")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch parsed.Scheme {
	case "http", "https":
		return parsed.Host != "" && parsed.User == nil
	case "mailto", "tel":
		return parsed.Opaque != ""
	}
	return false
}

// validLinkValue accepts {"url": "...", "title": "...", "target": "_blank"} with
// a required address and optional text and target, or null for no link.
func validLinkValue(raw json.RawMessage) bool {
	if string(raw) == "null" {
		return true
	}
	var link map[string]json.RawMessage
	if json.Unmarshal(raw, &link) != nil {
		return false
	}
	var address, title, target string
	for key, value := range link {
		var text string
		if json.Unmarshal(value, &text) != nil {
			return false
		}
		switch key {
		case "url":
			address = text
		case "title":
			title = text
		case "target":
			target = text
		default:
			return false
		}
	}
	return validLinkAddress(address) && presentationText(title, 320) && (target == "" || target == "_blank")
}

// presentationNarrows reports a presentation change that would refuse values an
// existing field already accepts: a new or different format, tighter range
// bounds, or turning a field into or out of a message. Everything else in the
// presentation only changes the desk.
func presentationNarrows(old, next FieldPresentation) bool {
	if (old.Control == "message") != (next.Control == "message") {
		return true
	}
	if next.Format != "" && next.Format != old.Format {
		return true
	}
	if next.Control != "range" {
		return false
	}
	if old.Control != "range" {
		return true
	}
	oldMin, _ := new(big.Rat).SetString(old.RangeMin)
	oldMax, _ := new(big.Rat).SetString(old.RangeMax)
	nextMin, _ := new(big.Rat).SetString(next.RangeMin)
	nextMax, _ := new(big.Rat).SetString(next.RangeMax)
	return oldMin == nil || oldMax == nil || nextMin == nil || nextMax == nil || nextMin.Cmp(oldMin) > 0 || nextMax.Cmp(oldMax) < 0
}
