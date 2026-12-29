package importer

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	stdlibHTML "html"
	"io"
	"strings"

	"golang.org/x/net/html"
	"github.com/RCooLeR/Pressprout/internal/content"
)

type inlineMark struct {
	Type  string            `json:"type"`
	Attrs map[string]string `json:"attrs,omitempty"`
}

type richNode struct {
	Type    string       `json:"type"`
	Text    string       `json:"text,omitempty"`
	Marks   []inlineMark `json:"marks,omitempty"`
	Content []richNode   `json:"content,omitempty"`
}

type richHeadingAttrs struct {
	Level    int      `json:"level"`
	Document richNode `json:"document"`
}

type inlineFrame struct {
	name string
	mark inlineMark
}

// sourceMarkup names the conventions of the HTML a converter reads. WordPress
// text can carry shortcodes, which a native block would publish as literal
// text, so the WordPress converters hold that text. Plain HTML has no
// shortcodes: square brackets there are ordinary text.
type sourceMarkup struct{ shortcodes bool }

var (
	wordpressMarkup = sourceMarkup{shortcodes: true}
	plainMarkup     = sourceMarkup{}
)

// held reports whether text uses a convention no native block can represent.
func (m sourceMarkup) held(text string) bool {
	return m.shortcodes && shortcode.MatchString(text)
}

func convertStaticBlock(kind, fragment string) (string, any, int, bool) {
	return wordpressMarkup.staticBlock(kind, fragment)
}

func (m sourceMarkup) staticBlock(kind, fragment string) (string, any, int, bool) {
	if (kind != "" && kind != "paragraph" && kind != "heading") || m.held(fragment) {
		return "", nil, 0, false
	}
	if kind == "" && !strings.ContainsAny(fragment, "<>") {
		text := strings.TrimSpace(stdlibHTML.UnescapeString(fragment))
		if text != "" && !m.held(text) {
			return "core.paragraph", map[string]string{"text": text}, 0, true
		}
		return "", nil, 0, false
	}
	tag, nodes, marked, ok := m.inline(fragment)
	if !ok || (kind == "heading" && tag == "p") || (kind == "paragraph" && tag != "p") {
		return "", nil, 0, false
	}
	if marked {
		doc := richNode{Type: "doc", Content: []richNode{{Type: "paragraph", Content: nodes}}}
		if tag == "p" {
			return "core.rich-text", map[string]richNode{"document": doc}, len(nodes) + 1, true
		}
		return "core.heading", richHeadingAttrs{Level: int(tag[1] - '0'), Document: doc}, len(nodes) + 1, true
	}
	var text strings.Builder
	for _, node := range nodes {
		text.WriteString(node.Text)
	}
	if tag == "p" {
		return "core.paragraph", map[string]string{"text": text.String()}, 0, true
	}
	return "core.heading", map[string]any{"text": text.String(), "level": int(tag[1] - '0')}, 0, true
}

// Plain headings and paragraphs retain their existing attribute rules. Newly
// supported formatted headings stay in the source if conversion would discard
// authored behavior or addressing.
func supportedRichHeadingMarker(raw string, level int) bool {
	if raw == "" {
		return true
	}
	var attrs map[string]json.RawMessage
	if err := jsonv2.Unmarshal([]byte(raw), &attrs); err != nil || attrs == nil {
		return false
	}
	for key, value := range attrs {
		switch key {
		case "level":
			var markerLevel int
			if err := jsonv2.Unmarshal(value, &markerLevel); err != nil || markerLevel != level {
				return false
			}
		case "align", "textAlign", "className", "style", "textColor", "backgroundColor", "gradient", "fontSize", "fontFamily":
			// Presentation stays with the retained source.
		default:
			return false
		}
	}
	return true
}

func supportedRichHeadingAttributes(fragment string) bool {
	z := html.NewTokenizer(strings.NewReader(fragment))
	for kind := z.Next(); kind != html.ErrorToken; kind = z.Next() {
		switch kind {
		case html.StartTagToken, html.SelfClosingTagToken:
			token := z.Token()
			for _, attr := range token.Attr {
				if attr.Namespace != "" {
					return false
				}
				switch attr.Key {
				case "class", "style":
				case "href", "target", "rel":
					if token.Data != "a" {
						return false
					}
				default:
					return false
				}
			}
		case html.EndTagToken:
			raw := string(z.Raw())
			name, _ := z.TagName()
			if scriptEndRemainder(raw, string(name)) != "" {
				return false
			}
		}
	}
	return z.Err() == io.EOF
}

func (m sourceMarkup) inline(fragment string) (tag string, nodes []richNode, marked, ok bool) {
	z := html.NewTokenizer(strings.NewReader(fragment))
	var stack []inlineFrame
	finished := false
	for tt := z.Next(); tt != html.ErrorToken; tt = z.Next() {
		if (tt == html.StartTagToken || tt == html.SelfClosingTagToken) &&
			content.DuplicateRichLinkAttribute(string(z.Raw())) != "" {
			return "", nil, false, false
		}
		token := z.Token()
		switch tt {
		case html.TextToken:
			if tag == "" || finished {
				if strings.TrimSpace(token.Data) != "" {
					return "", nil, false, false
				}
				continue
			}
			if token.Data != "" {
				nodes = append(nodes, richNode{Type: "text", Text: token.Data, Marks: activeMarks(stack)})
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			if finished || len(stack) >= 24 || (tt == html.SelfClosingTagToken && token.Data != "br") {
				return "", nil, false, false
			}
			if tag == "" {
				if token.Data != "p" && !(len(token.Data) == 2 && token.Data[0] == 'h' && token.Data[1] >= '2' && token.Data[1] <= '6') {
					return "", nil, false, false
				}
				tag = token.Data
				continue
			}
			marked = true
			if token.Data == "br" {
				nodes = append(nodes, richNode{Type: "hardBreak"})
				continue
			}
			mark, valid := safeMark(token)
			if !valid {
				return "", nil, false, false
			}
			if incompatibleInlineMark(mark.Type, stack) {
				return "", nil, false, false
			}
			stack = append(stack, inlineFrame{token.Data, mark})
		case html.EndTagToken:
			if finished || tag == "" || isScriptTag(token.Data) && scriptEndRemainder(string(z.Raw()), token.Data) != "" {
				return "", nil, false, false
			}
			if len(stack) == 0 {
				if token.Data != tag {
					return "", nil, false, false
				}
				finished = true
				continue
			}
			if stack[len(stack)-1].name != token.Data {
				return "", nil, false, false
			}
			stack = stack[:len(stack)-1]
		default:
			return "", nil, false, false
		}
		if len(nodes) > maxHTMLFragmentNodes {
			return "", nil, false, false
		}
	}
	var text strings.Builder
	for _, node := range nodes {
		text.WriteString(node.Text)
	}
	return tag, nodes, marked, z.Err() == io.EOF && finished && !m.held(text.String())
}

func isScriptTag(tag string) bool {
	return tag == "sup" || tag == "sub"
}

// The HTML tokenizer discards attributes on end tags. Inspect the token's
// original suffix so a malformed script tag is held instead of normalized.
func scriptEndRemainder(raw, tag string) string {
	return strings.Trim(raw[len("</")+len(tag):len(raw)-1], " \t\n\f\r")
}

func scriptEndAttribute(remainder string) string {
	if end := strings.IndexAny(remainder, "= \t\n\f\r"); end >= 0 {
		return remainder[:end]
	}
	return remainder
}

func incompatibleInlineMark(mark string, stack []inlineFrame) bool {
	switch mark {
	case "link":
		for _, ancestor := range stack {
			if ancestor.mark.Type == "link" {
				return true
			}
		}
	case "superscript", "subscript":
		for _, ancestor := range stack {
			// Any nested script would apply another baseline shift that
			// a single native mark cannot represent.
			if ancestor.mark.Type == "superscript" || ancestor.mark.Type == "subscript" {
				return true
			}
		}
	}
	return false
}

func activeMarks(stack []inlineFrame) []inlineMark {
	var result []inlineMark
	for _, frame := range stack {
		seen := false
		for _, mark := range result {
			if mark.Type == frame.mark.Type {
				seen = true
				break
			}
		}
		if !seen {
			result = append(result, frame.mark)
		}
	}
	return result
}

func safeMark(token html.Token) (inlineMark, bool) {
	switch token.Data {
	case "strong", "b":
		return inlineMark{Type: "bold"}, true
	case "em", "i":
		return inlineMark{Type: "italic"}, true
	case "s", "strike", "del":
		return inlineMark{Type: "strike"}, true
	case "code":
		return inlineMark{Type: "code"}, true
	case "sup":
		return inlineMark{Type: "superscript"}, len(token.Attr) == 0
	case "sub":
		return inlineMark{Type: "subscript"}, len(token.Attr) == 0
	case "a":
		mark, rejected := readInlineLink(token, false)
		return mark, rejected == ""
	default:
		return inlineMark{}, false
	}
}

// Classic review and the list importer hold a fragment when they cannot
// represent an attribute. Gutenberg paragraphs also retain the full source and
// historically allow presentation-only attributes to stay in that copy.
func readInlineLink(token html.Token, strict bool) (inlineMark, string) {
	var link content.RichTextLink
	seen := make(map[string]bool)
	for _, attr := range token.Attr {
		if !link.SetAttribute(attr.Key, attr.Val) {
			if strict {
				return inlineMark{}, attr.Key
			}
			continue
		}
		if attr.Namespace != "" || seen[attr.Key] {
			return inlineMark{}, attr.Key
		}
		seen[attr.Key] = true
	}
	if rejected := link.Normalize(); rejected != "" {
		return inlineMark{}, rejected
	}
	attrs := map[string]string{"href": link.Href}
	if link.Target != "" {
		attrs["target"] = link.Target
	}
	if link.Rel != "" {
		attrs["rel"] = link.Rel
	}
	return inlineMark{Type: "link", Attrs: attrs}, ""
}
