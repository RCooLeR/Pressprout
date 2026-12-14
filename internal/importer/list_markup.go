package importer

import (
	jsonv2 "encoding/json/v2"
	"io"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"golang.org/x/net/html"
	"github.com/RCooLeR/Pressprout/internal/content"
)

const (
	maxImportedListDepth = 8
	maxImportedListItems = 1000
)

type listSource struct {
	open, close, fragment string
}

type listConversion struct {
	observed, converted int
}

func (c listConversion) record(info *Inventory) int {
	if c.converted > 0 {
		info.Blocks["converted_lists"] += c.converted
	}
	unconverted := c.observed - c.converted
	if unconverted > 0 {
		info.Unsupported["lists_unconverted"] += unconverted
	}
	return unconverted
}

type importedList struct {
	Ordered  bool               `json:"ordered"`
	Start    *int32             `json:"start,omitempty"`
	Reversed bool               `json:"reversed,omitempty"`
	Type     string             `json:"type,omitempty"`
	Items    []importedListItem `json:"items"`
}

type importedListItem struct {
	ID      uuid.UUID     `json:"id"`
	Content []richNode    `json:"content"`
	List    *importedList `json:"list,omitempty"`
}

type listParser struct {
	tokenizer          *html.Tokenizer
	kind               html.TokenType
	token              html.Token
	id                 uuid.UUID
	items, nodes       int
	maxItems, maxNodes int
	offset, nextOffset int
	duplicateLinkAttr  string
	issue              classicSourceLocation
	markup             sourceMarkup
}

func convertList(id uuid.UUID, source listSource, maxNodes, maxItems int) (*importedList, int, int, bool) {
	list, nodes, items, ok, _ := convertLocatedList(id, source, maxNodes, maxItems)
	return list, nodes, items, ok
}

func convertLocatedList(id uuid.UUID, source listSource, maxNodes, maxItems int) (*importedList, int, int, bool, classicSourceLocation) {
	return wordpressMarkup.list(id, source, maxNodes, maxItems)
}

func (m sourceMarkup) list(id uuid.UUID, source listSource, maxNodes, maxItems int) (*importedList, int, int, bool, classicSourceLocation) {
	if source.close != "" || m.held(source.fragment) {
		return nil, 0, 0, false, classicSourceLocation{}
	}
	parser := listParser{tokenizer: html.NewTokenizer(strings.NewReader(source.fragment)), id: id, maxItems: maxItems, maxNodes: maxNodes, markup: m}
	parser.next()
	parser.skipSpace()
	list, ok := parser.list(source.open, 1)
	parser.skipSpace()
	if ok && parser.kind != html.ErrorToken {
		parser.reject("")
	}
	return list, parser.nodes, parser.items, ok && parser.kind == html.ErrorToken && parser.tokenizer.Err() == io.EOF, parser.issue
}

func (p *listParser) next() {
	p.kind = p.tokenizer.Next()
	p.offset = p.nextOffset
	raw := p.tokenizer.Raw()
	p.nextOffset += len(raw)
	p.duplicateLinkAttr = ""
	if p.kind == html.StartTagToken || p.kind == html.SelfClosingTagToken {
		p.duplicateLinkAttr = content.DuplicateRichLinkAttribute(string(raw))
	}
	if p.kind != html.CommentToken {
		p.token = p.tokenizer.Token()
	}
}

func (p *listParser) reject(attribute string) {
	switch p.kind {
	case html.StartTagToken, html.SelfClosingTagToken, html.EndTagToken:
		p.issue = classicSourceLocation{offset: p.offset, tag: p.token.Data, attribute: attribute}
	}
}

func (p *listParser) skipSpace() {
	for p.kind == html.TextToken && listWhitespace(p.token.Data) {
		p.next()
	}
}

func listWhitespace(text string) bool {
	return strings.Trim(text, " \t\n\r\f") == ""
}

func (p *listParser) marker(name string, closing bool) (string, bool) {
	if p.kind != html.CommentToken {
		return "", false
	}
	parts := wpBlockMarker.FindStringSubmatch(string(p.tokenizer.Raw()))
	if len(parts) == 0 || strings.TrimPrefix(parts[2], "core/") != name || (parts[1] != "") != closing {
		return "", false
	}
	attributes := strings.TrimSpace(parts[3])
	p.next()
	return attributes, true
}

func (p *listParser) list(attributes string, depth int) (*importedList, bool) {
	if depth > maxImportedListDepth || p.kind != html.StartTagToken {
		p.reject("")
		return nil, false
	}
	tag := p.token.Data
	var rejected string
	list, ok := listAttributes(p.token, attributes, &rejected)
	if !ok {
		p.reject(rejected)
		return nil, false
	}
	if depth > 1 {
		if p.nodes >= p.maxNodes {
			return nil, false
		}
		p.nodes++
	}
	p.next()
	p.skipSpace()
	markedItems := p.kind == html.CommentToken
	for p.kind != html.EndTagToken || p.token.Data != tag {
		if markedItems {
			attrs, ok := p.marker("list-item", false)
			if !ok || (attrs != "" && attrs != "{}") {
				return nil, false
			}
			p.skipSpace()
		}
		item, ok := p.item(depth)
		if !ok {
			return nil, false
		}
		list.Items = append(list.Items, item)
		p.skipSpace()
		if markedItems {
			attrs, ok := p.marker("list-item", true)
			if !ok || attrs != "" {
				return nil, false
			}
			p.skipSpace()
		}
	}
	ok = len(p.token.Attr) == 0
	if !ok {
		p.reject(p.token.Attr[0].Key)
	}
	p.next()
	return list, ok
}

func listAttributes(token html.Token, raw string, rejected *string) (*importedList, bool) {
	if token.Data != "ul" && token.Data != "ol" {
		return nil, false
	}
	// An explicitly empty saved list stays editable as an empty array.
	list := &importedList{Ordered: token.Data == "ol", Items: []importedListItem{}}
	reject := func(attribute string) (*importedList, bool) {
		*rejected = attribute
		return nil, false
	}
	seen := make(map[string]bool, len(token.Attr))
	for _, attr := range token.Attr {
		if attr.Namespace != "" || seen[attr.Key] {
			return reject(attr.Key)
		}
		seen[attr.Key] = true
		switch attr.Key {
		case "class":
			if strings.TrimSpace(attr.Val) != "wp-block-list" {
				return reject(attr.Key)
			}
		case "start":
			start, err := strconv.ParseInt(strings.Trim(attr.Val, " \t\r\n\f"), 10, 32)
			if !list.Ordered || err != nil {
				return reject(attr.Key)
			}
			value := int32(start)
			list.Start = &value
		case "reversed":
			if !list.Ordered || (attr.Val != "" && !strings.EqualFold(attr.Val, "reversed")) {
				return reject(attr.Key)
			}
			list.Reversed = true
		case "type":
			if !list.Ordered || seen["style"] || len(attr.Val) != 1 || !strings.Contains("1aAiI", attr.Val) {
				return reject(attr.Key)
			}
			list.Type = attr.Val
		case "style":
			property, value, found := strings.Cut(strings.TrimSuffix(strings.TrimSpace(attr.Val), ";"), ":")
			kind := listStyleType(strings.TrimSpace(value))
			if !list.Ordered || seen["type"] || !found || strings.TrimSpace(property) != "list-style-type" || kind == "" {
				return reject(attr.Key)
			}
			list.Type = kind
		default:
			return reject(attr.Key)
		}
	}
	if raw == "" {
		return list, true
	}
	var attrs map[string]any
	if err := jsonv2.Unmarshal([]byte(raw), &attrs); err != nil || attrs == nil {
		return nil, false
	}
	for key, value := range attrs {
		switch key {
		case "ordered":
			if value != list.Ordered {
				return nil, false
			}
		case "start":
			if list.Start == nil || value != float64(*list.Start) {
				return nil, false
			}
		case "reversed":
			if value != list.Reversed {
				return nil, false
			}
		case "type":
			kind, ok := value.(string)
			if !ok || !list.Ordered {
				return nil, false
			}
			if normalized := listStyleType(kind); normalized != "" {
				kind = normalized
			}
			actual := list.Type
			if actual == "" {
				actual = "1"
			}
			if kind != actual {
				return nil, false
			}
		default:
			return nil, false
		}
	}
	return list, true
}

func listStyleType(style string) string {
	switch style {
	case "decimal":
		return "1"
	case "lower-alpha":
		return "a"
	case "upper-alpha":
		return "A"
	case "lower-roman":
		return "i"
	case "upper-roman":
		return "I"
	default:
		return ""
	}
}

func (p *listParser) item(depth int) (importedListItem, bool) {
	if p.kind != html.StartTagToken || p.token.Data != "li" {
		p.reject("")
		return importedListItem{}, false
	}
	if len(p.token.Attr) != 0 {
		p.reject(p.token.Attr[0].Key)
		return importedListItem{}, false
	}
	if p.items >= p.maxItems || p.nodes >= p.maxNodes {
		return importedListItem{}, false
	}
	item := importedListItem{
		ID:      uuid.NewSHA1(p.id, []byte("item:"+strconv.Itoa(p.items))),
		Content: make([]richNode, 0),
	}
	p.items++
	p.nodes++
	p.next()
	var frames []inlineFrame
	var text strings.Builder
	for p.kind != html.EndTagToken || p.token.Data != "li" {
		if len(frames) == 0 && (p.kind == html.CommentToken ||
			(p.kind == html.StartTagToken && (p.token.Data == "ul" || p.token.Data == "ol"))) {
			if item.List != nil {
				p.reject("")
				return importedListItem{}, false
			}
			attributes, marked := p.marker("list", false)
			p.skipSpace()
			nested, ok := p.list(attributes, depth+1)
			if !ok {
				return importedListItem{}, false
			}
			item.List = nested
			p.skipSpace()
			if marked {
				attrs, ok := p.marker("list", true)
				if !ok || attrs != "" {
					return importedListItem{}, false
				}
				p.skipSpace()
			}
			if p.kind != html.EndTagToken || p.token.Data != "li" {
				p.reject("")
				return importedListItem{}, false
			}
			continue
		}
		switch p.kind {
		case html.TextToken:
			text.WriteString(p.token.Data)
			item.Content = append(item.Content, richNode{Type: "text", Text: p.token.Data, Marks: activeMarks(frames)})
			p.nodes++
		case html.StartTagToken, html.SelfClosingTagToken:
			if p.token.Data == "br" && len(p.token.Attr) == 0 {
				item.Content = append(item.Content, richNode{Type: "hardBreak"})
				p.nodes++
				break
			}
			if p.kind == html.SelfClosingTagToken || len(frames) >= 24 {
				return importedListItem{}, false
			}
			var mark inlineMark
			if p.token.Data == "a" {
				if p.duplicateLinkAttr != "" {
					p.reject(p.duplicateLinkAttr)
					return importedListItem{}, false
				}
				var rejected string
				mark, rejected = readInlineLink(p.token, true)
				if rejected != "" {
					p.reject(rejected)
					return importedListItem{}, false
				}
			} else {
				if len(p.token.Attr) != 0 {
					p.reject(p.token.Attr[0].Key)
					return importedListItem{}, false
				}
				var ok bool
				mark, ok = safeMark(p.token)
				if !ok {
					return importedListItem{}, false
				}
			}
			if incompatibleInlineMark(mark.Type, frames) {
				p.reject("")
				return importedListItem{}, false
			}
			frames = append(frames, inlineFrame{p.token.Data, mark})
		case html.EndTagToken:
			if isScriptTag(p.token.Data) {
				if remainder := scriptEndRemainder(string(p.tokenizer.Raw()), p.token.Data); remainder != "" {
					p.reject(strings.ToLower(scriptEndAttribute(remainder)))
					return importedListItem{}, false
				}
			}
			if len(p.token.Attr) != 0 || len(frames) == 0 || frames[len(frames)-1].name != p.token.Data {
				p.reject("")
				return importedListItem{}, false
			}
			frames = frames[:len(frames)-1]
		default:
			p.reject("")
			return importedListItem{}, false
		}
		if p.nodes > p.maxNodes {
			return importedListItem{}, false
		}
		p.next()
	}
	ok := len(p.token.Attr) == 0 && len(frames) == 0 && !p.markup.held(text.String())
	if len(p.token.Attr) != 0 {
		p.reject(p.token.Attr[0].Key)
	}
	p.next()
	return item, ok
}
