package importer

import (
	"bytes"
	"encoding/json"
	"errors"
	"math/big"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// ACF presentation settings map onto storage.FieldPresentation: how the desk
// draws a field. A setting the desk cannot hold is left out and reported; it
// never stops the compilation, because values do not depend on it.

// acfSetting reads a string or number setting. ACF exports numbers both ways.
func acfSetting(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) || bytes.Equal(raw, []byte("false")) {
		return ""
	}
	var text string
	if raw[0] == '"' {
		if json.Unmarshal(raw, &text) != nil {
			return ""
		}
		return strings.TrimSpace(text)
	}
	if _, err := strconv.ParseFloat(string(raw), 64); err == nil {
		return string(raw)
	}
	return ""
}

// acfDecimal normalizes a numeric setting to the decimal form storage accepts.
func acfDecimal(raw json.RawMessage, fallback string) (string, bool) {
	text := acfSetting(raw)
	if text == "" {
		text = fallback
	}
	value, ok := new(big.Rat).SetString(text)
	if !ok {
		return "", false
	}
	if value.IsInt() {
		return value.Num().String(), true
	}
	return strings.TrimRight(strings.TrimRight(value.FloatString(12), "0"), "."), true
}

// acfPlainText turns ACF's HTML-capable text (instructions, messages) into the
// plain text the desk shows: tags dropped, line breaks and paragraphs kept.
func acfPlainText(source string) string {
	if !strings.ContainsAny(source, "<&") {
		return strings.TrimSpace(source)
	}
	var b strings.Builder
	tokens := html.NewTokenizer(strings.NewReader(source))
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			lines := strings.Split(b.String(), "\n")
			for i, line := range lines {
				lines[i] = strings.TrimSpace(line)
			}
			text := strings.Join(lines, "\n")
			for strings.Contains(text, "\n\n\n") {
				text = strings.ReplaceAll(text, "\n\n\n", "\n\n")
			}
			return strings.TrimSpace(text)
		case html.TextToken:
			b.Write(tokens.Text())
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			name, _ := tokens.TagName()
			switch string(name) {
			case "br":
				b.WriteByte('\n')
			case "p", "div", "li", "ul", "ol", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote":
				b.WriteString("\n\n")
			}
		}
	}
}

func acfInlineText(raw json.RawMessage, limit int) (string, bool) {
	text := acfPlainText(acfSetting(raw))
	if text == "" {
		return "", true
	}
	if !utf8.ValidString(text) || utf8.RuneCountInString(text) > limit || strings.IndexFunc(text, unicode.IsControl) >= 0 {
		return "", false
	}
	return text, true
}

// compileACFPresentation sets the field's instructions and presentation from
// its ACF settings and reports each setting it leaves out.
func (out *ACFCompilation) compileACFPresentation(source ACFField, f *storage.FieldDefinition) {
	dropped := func(reason string) { out.issue(source.Path, "presentation_not_transferred", reason) }
	if instructions := acfPlainText(acfSetting(source.Instructions)); instructions != "" {
		if utf8.RuneCountInString(instructions) <= storage.MaxFieldInstructionRunes && utf8.ValidString(instructions) &&
			strings.IndexFunc(instructions, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) < 0 {
			f.Instructions = instructions
		} else {
			dropped("instructions")
		}
	}
	p := &f.Presentation
	if source.Type != "message" {
		var wrapper struct {
			Width json.RawMessage `json:"width"`
		}
		if json.Unmarshal(source.Wrapper, &wrapper) == nil {
			if width := acfSetting(wrapper.Width); width != "" {
				value, err := strconv.ParseFloat(strings.TrimSuffix(width, "%"), 64)
				if err == nil && value >= 10 && value <= 100 {
					p.Width = int(value + 0.5)
				} else if err != nil || value != 0 {
					dropped("width")
				}
			}
		}
	}
	decorated := f.Kind == "text" && f.TextEditor == "" && f.Choices == "" || f.Kind == "decimal" || f.Kind == "integer"
	for _, setting := range []struct {
		raw    json.RawMessage
		target *string
		limit  int
		name   string
	}{{source.Placeholder, &p.Placeholder, 128, "placeholder"}, {source.Prepend, &p.Prepend, 32, "prepend"}, {source.Append, &p.Append, 32, "append"}} {
		text, ok := acfInlineText(setting.raw, setting.limit)
		switch {
		case text == "" && ok:
		case !ok || !decorated:
			dropped(setting.name)
		default:
			*setting.target = text
		}
	}
	switch source.Type {
	case "radio", "button_group":
		if f.Choices != "" && !f.ChoiceList {
			p.Control = source.Type
		}
	case "true_false":
		if enabledFlag(source.ChoiceUI) {
			p.Control = "switch"
			for _, caption := range []struct {
				raw    json.RawMessage
				target *string
			}{{source.UIOnText, &p.OnText}, {source.UIOffText, &p.OffText}} {
				if text, ok := acfInlineText(caption.raw, 32); ok {
					*caption.target = text
				} else {
					dropped("switch_text")
				}
			}
		}
	case "range":
		low, okLow := acfDecimal(source.MinRows, "0")
		high, okHigh := acfDecimal(source.MaxRows, "100")
		step, okStep := acfDecimal(source.Step, "1")
		lowValue, _ := new(big.Rat).SetString(low)
		highValue, _ := new(big.Rat).SetString(high)
		stepValue, _ := new(big.Rat).SetString(step)
		if okLow && okHigh && okStep && lowValue.Cmp(highValue) < 0 && stepValue.Sign() > 0 {
			p.Control, p.RangeMin, p.RangeMax, p.RangeStep = "range", low, high, step
		} else {
			dropped("range_bounds")
		}
	case "email":
		p.Format = "email"
	case "url":
		p.Format = "url"
	case "time_picker":
		p.Format = "time"
	case "link":
		p.Format = "link"
	case "message":
		p.Control = "message"
		message := acfPlainText(acfSetting(source.Message))
		if utf8.RuneCountInString(message) <= 4000 && utf8.ValidString(message) && !strings.ContainsRune(message, 0) {
			p.Message = message
		} else {
			dropped("message")
		}
	case "repeater", "group":
		if layout := acfSetting(source.CloneLayout); layout == "block" || layout == "table" || layout == "row" {
			p.RowLayout = layout
		}
	}
	if source.Type == "repeater" || source.Type == "flexible_content" {
		if text, ok := acfInlineText(source.ButtonLabel, 64); ok {
			p.ButtonLabel = text
		} else {
			dropped("button_label")
		}
	}
}

// acfLayoutDisplay is the row display of a flexible layout.
func acfLayoutDisplay(layout ACFLayout) string {
	if display := acfSetting(layout.Display); display == "block" || display == "table" || display == "row" {
		return display
	}
	return ""
}

// acfLinkValue reads an ACF link: a serialized PHP array with url, title and
// target. An empty value is no link.
func acfLinkValue(value *storage.FieldValue, raw string) error {
	if raw == "" {
		value.JSON = json.RawMessage("null")
		return nil
	}
	invalid := errors.New("expected an ACF link array with url, title and target")
	if len(raw) > 4096 || !strings.HasPrefix(raw, "a:") {
		return invalid
	}
	countText, tail, ok := strings.Cut(raw[2:], ":{")
	count, err := acfCount(countText, 3)
	if !ok || err != nil {
		return invalid
	}
	readString := func() (string, bool) {
		if !strings.HasPrefix(tail, "s:") {
			return "", false
		}
		sizeText, data, found := strings.Cut(tail[2:], `:"`)
		size, err := acfCount(sizeText, 2048)
		if !found || err != nil || len(data) < size+2 || data[size:size+2] != `";` || !utf8.ValidString(data[:size]) || strings.IndexByte(data[:size], 0) >= 0 {
			return "", false
		}
		tail = data[size+2:]
		return data[:size], true
	}
	link := map[string]string{}
	for range count {
		key, okKey := readString()
		text, okText := readString()
		if !okKey || !okText || (key != "url" && key != "title" && key != "target") {
			return invalid
		}
		if _, repeated := link[key]; repeated {
			return invalid
		}
		link[key] = text
	}
	if tail != "}" {
		return invalid
	}
	if link["url"] == "" {
		value.JSON = json.RawMessage("null")
		return nil
	}
	stored := map[string]string{"url": link["url"]}
	if link["title"] != "" {
		stored["title"] = link["title"]
	}
	if link["target"] == "_blank" {
		stored["target"] = "_blank"
	}
	value.JSON, err = json.Marshal(stored)
	return err
}

// acfChoiceType reports the ACF types whose static choices become field choices.
func acfChoiceType(kind string) bool {
	return kind == "select" || kind == "button_group" || kind == "radio" || kind == "checkbox"
}

// acfValue converts one stored ACF value by the source type, then by the kind.
func acfValue(value *storage.FieldValue, source ACFField, raw string) error {
	if source.Type == "link" && value.Kind == "json" {
		return acfLinkValue(value, raw)
	}
	return scalarACF(value, raw)
}
