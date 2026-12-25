package rendering

import (
	"bytes"
	"fmt"
	"html"
	"html/template"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	article "github.com/RCooLeR/Pressprout/internal/content"
	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// renderField is available to both public and pinned preview templates. The
// storage projection has already selected the visible revision and fields.
func renderField(field *article.ThemeField) template.HTML {
	if field == nil || field.State != "scalar" || field.Value == nil {
		return ""
	}
	var text string
	switch value := field.Value.(type) {
	case string:
		if field.RichText && field.Kind == "text" {
			return renderRichHTML(value)
		}
		text = value
	case int64, bool:
		text = fmt.Sprint(value)
	case article.BlockVideo:
		return renderVideo(value)
	case article.ThemePrice:
		text = value.Amount + " " + value.Currency
	case time.Time:
		text = value.UTC().Format(time.RFC3339Nano)
	default:
		return ""
	}
	return template.HTML(html.EscapeString(text))
}

// PublicFieldHTML exposes the existing public field presentation policy to
// non-template readers. Only an already approved public field may be supplied.
func PublicFieldHTML(field *article.ThemeField) string { return string(renderField(field)) }

var (
	richBlockPrefix = regexp.MustCompile(`(?i)^</?(?:p|h[1-6]|ol|ul|li|blockquote)[\t\n\f\r />]`)
	listPrefix      = regexp.MustCompile(`(?i)^<(?:ol|ul)[\t\n\f\r />]`)
	richShortcode   = regexp.MustCompile(`(?i)\[/?[a-z0-9_][\w-]*(?:[\s/\]]|$)`)
	blankSourceLine   = regexp.MustCompile(`\n(?:[\t\f ]*\n)+`)
	fieldLinkAttr     = regexp.MustCompile(`(?i)^[\t\n\f ]+(?:href|target|rel)[\t\n\f ]*=[\t\n\f ]*(?:"[^"]*"|'[^']*'|[^\t\n\f "'<>]+)`)
	fieldHeadingIDTag = regexp.MustCompile(`(?i)^<h[2-6][\t\n\f ]+id[\t\n\f ]*=[\t\n\f ]*(?:"[^"]*"|'[^']*'|[^\t\n\f "'<>]+)[\t\n\f ]*>$`)
)

type fieldTag struct {
	source atom.Atom
	tag    string
	// Root and quote prose uses implicit paragraphs. The first list item
	// label stays bare; subsequent paragraphs and text after a child block wrap.
	prose, paragraph, afterBlock bool
}

func (f *fieldTag) flow() bool {
	return f.source == 0 || f.source == atom.Blockquote || f.source == atom.Li
}

func (f *fieldTag) startProse(w *strings.Builder) {
	if f.flow() && !f.prose {
		f.prose = true
		f.paragraph = f.source != atom.Li || f.afterBlock
		if f.paragraph {
			w.WriteString("<p>")
		}
	}
}

func (f *fieldTag) endProse(w *strings.Builder) {
	if f.paragraph {
		w.WriteString("</p>")
	}
	f.prose, f.paragraph = false, false
}

func fieldBlock(tag atom.Atom) bool {
	switch tag {
	case atom.P, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6, atom.Blockquote, atom.Li, atom.Ul, atom.Ol:
		return true
	default:
		return false
	}
}

// Rebuild supported fragments from recognized tokens. Unknown markup,
// attributes and dynamic shortcodes suppress the whole field, so author-only
// source, including comments or attributes, cannot leak into visitor text.
// Images are not field vocabulary: the desk's classic body writes an image as
// <figure><img data-version-id alt><figcaption></figure>, but an article stores
// it as a core.image block, so a field holding that form stays suppressed.
func renderRichHTML(source string) template.HTML {
	// A stored field document can occupy up to 2 MiB. The public parser can
	// stream values that are too large for the interactive browser editor.
	const maxBytes = 2 << 20
	if len(source) > maxBytes || strings.ContainsRune(source, 0) || strings.Contains(source, "]") && richShortcode.MatchString(source) {
		return ""
	}
	source = strings.Trim(strings.ReplaceAll(strings.ReplaceAll(source, "\r\n", "\n"), "\r", "\n"), " \t\f\n")
	if source == "" {
		return ""
	}
	var result strings.Builder
	result.Grow(min(len(source), 64<<10))
	stack := []fieldTag{{}} // A synthetic root tracks prose before, between, and after blocks.
	z := nethtml.NewTokenizer(strings.NewReader(source))
	afterBreak := false
	offset := 0
	for {
		kind := z.Next()
		if kind == nethtml.ErrorToken {
			// A truncated tag can also end at EOF with unconsumed token bytes.
			if z.Err() != io.EOF || len(z.Raw()) != 0 || len(stack) != 1 {
				return ""
			}
			break
		}
		parent := &stack[len(stack)-1]
		start := offset
		offset += len(z.Raw()) // TagName/TagAttr may normalize the tokenizer's buffer.
		if kind == nethtml.TextToken {
			raw := z.Raw()
			if !fieldAllowsText(parent.source) {
				if len(bytes.Trim(raw, " \t\n\f")) != 0 {
					return ""
				}
				continue
			}
			if afterBreak {
				raw = bytes.TrimPrefix(raw, []byte{'\n'})
			}
			afterBreak = false
			if parent.flow() {
				raw = fieldProseText(raw, source[offset:], parent.prose)
				if len(raw) == 0 {
					continue
				}
				parent.startProse(&result)
			}
			// Most article runs contain plain UTF-8. Copy the tokenizer's slice
			// before it advances and reserve decoding and escaping for other runs.
			if bytes.IndexAny(raw, "<>&'\"\n") < 0 {
				result.Write(raw)
			} else if !writeFieldText(&result, string(raw), parent) {
				return ""
			}
			continue
		}
		afterBreak = false
		if kind != nethtml.StartTagToken && kind != nethtml.SelfClosingTagToken && kind != nethtml.EndTagToken {
			return ""
		}
		rawTag, hasAttrs := z.TagName()
		tag := atom.Lookup(rawTag)
		if kind == nethtml.EndTagToken {
			if hasAttrs || parent.source == 0 || parent.source != tag {
				return ""
			}
			if (tag == atom.Sup || tag == atom.Sub) &&
				!strings.EqualFold(strings.TrimRight(source[start:offset-1], " \t\n\f"), "</"+tag.String()) {
				// The tokenizer discards attributes on end tags. A formatted
				// field must preserve unsupported baseline syntax as source.
				return ""
			}
			parent.endProse(&result)
			result.WriteString("</" + parent.tag + ">")
			stack = stack[:len(stack)-1]
			continue
		}
		if len(stack)-1 >= 32 && tag != atom.Br {
			return ""
		}
		if tag == atom.A && (!hasAttrs || !validFieldLinkSyntax(source[start:offset])) {
			return ""
		}
		if hasAttrs && (tag == atom.H2 || tag == atom.H3 || tag == atom.H4 || tag == atom.H5 || tag == atom.H6) && !fieldHeadingIDTag.MatchString(source[start:offset]) {
			return ""
		}
		name, attrs, ok := fieldElement(tag, parent.source, stack, z, hasAttrs)
		if !ok || kind == nethtml.SelfClosingTagToken && tag != atom.Br {
			return ""
		}
		if fieldBlock(tag) {
			// wpautop separates a bare list label from its nested block with
			// one newline. It belongs to the label's DOM text, not a hard break.
			if parent.source == atom.Li && parent.prose && !parent.paragraph {
				result.WriteByte('\n')
			}
			parent.endProse(&result)
			parent.afterBlock = true
		} else {
			// WordPress removes a separator break immediately before a nested list.
			rest := source[offset:]
			if tag == atom.Br && parent.source == atom.Li && strings.HasPrefix(rest, "\n") &&
				listPrefix.MatchString(strings.TrimLeft(rest, " \t\f\n")) {
				continue
			}
			parent.startProse(&result)
		}
		result.WriteString("<" + name + attrs + ">")
		if tag == atom.Br {
			afterBreak = true
		} else {
			stack = append(stack, fieldTag{source: tag, tag: name})
		}
	}
	stack[0].endProse(&result)
	// Every emitted tag/attribute name is fixed, each href passed the Go URL
	// policy, and every text and attribute value is escaped exactly once.
	return template.HTML(result.String())
}

// Ignore indentation at structural boundaries without turning it into a line
// break. Horizontal spaces belonging to the text before a tag stay intact.
func fieldProseText(raw []byte, following string, inProse bool) []byte {
	const space = " \t\f\n"
	if !inProse {
		trimmed := bytes.TrimLeft(raw, space)
		margin := raw[:len(raw)-len(trimmed)]
		if len(trimmed) == 0 {
			return nil
		}
		if bytes.IndexByte(margin, '\n') >= 0 {
			raw = trimmed
		}
	}
	if len(raw) > 0 && strings.IndexByte(space, raw[len(raw)-1]) >= 0 &&
		(following == "" || richBlockPrefix.MatchString(following)) {
		length := len(bytes.TrimRight(raw, space))
		if newline := bytes.IndexByte(raw[length:], '\n'); newline >= 0 {
			raw = raw[:length+newline]
		}
	}
	return raw
}

func fieldAllowsText(parent atom.Atom) bool { return parent != atom.Ol && parent != atom.Ul }

func fieldElement(tag, parent atom.Atom, stack []fieldTag, z *nethtml.Tokenizer, hasAttrs bool) (name, attrs string, ok bool) {
	blockParent := parent == 0 || parent == atom.Li || parent == atom.Blockquote
	if hasAttrs && tag == atom.A {
		var valid bool
		attrs, valid = fieldLinkAttributes(z)
		if !valid {
			return "", "", false
		}
	} else if hasAttrs {
		key, value, more := z.TagAttr()
		if more {
			return "", "", false
		}
		switch {
		case tag == atom.Ol && string(key) == "start":
			start, err := strconv.ParseInt(string(value), 10, 32)
			if err != nil {
				return "", "", false
			}
			attrs = ` start="` + strconv.FormatInt(start, 10) + `"`
		case (tag == atom.H2 || tag == atom.H3 || tag == atom.H4 || tag == atom.H5 || tag == atom.H6) && string(key) == "id":
			id := string(value)
			if !article.ValidDesignAnchor(id) {
				return "", "", false
			}
			attrs = ` id="` + id + `"`
		default:
			return "", "", false
		}
	}
	switch tag {
	case atom.Li:
		return "li", "", parent == atom.Ul || parent == atom.Ol
	case atom.Ol:
		return "ol", attrs, blockParent
	case atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		return tag.String(), attrs, blockParent
	case atom.P, atom.H1, atom.Blockquote, atom.Ul:
		return tag.String(), "", blockParent
	}
	if !fieldAllowsText(parent) {
		return "", "", false
	}
	switch tag {
	case atom.A:
		if !hasAttrs {
			return "", "", false
		}
		for _, open := range stack {
			if open.source == atom.A {
				return "", "", false
			}
		}
		return "a", attrs, true
	case atom.B, atom.Strong:
		return "strong", "", true
	case atom.I, atom.Em:
		return "em", "", true
	case atom.S, atom.Strike, atom.Del:
		return "s", "", true
	case atom.Sup, atom.Sub:
		for _, open := range stack {
			if open.source == atom.Sup || open.source == atom.Sub {
				return "", "", false
			}
		}
		return tag.String(), "", true
	case atom.Code, atom.Br:
		return tag.String(), "", true
	default:
		return "", "", false
	}
}

func fieldLinkAttributes(z *nethtml.Tokenizer) (string, bool) {
	var link article.RichTextLink
	for {
		key, value, more := z.TagAttr()
		if !link.SetAttribute(string(key), string(value)) {
			return "", false
		}
		if !more {
			break
		}
	}
	if link.Normalize() != "" {
		return "", false
	}
	attrs := ` href="` + html.EscapeString(link.Href) + `"`
	if link.Target != "" {
		attrs += ` target="` + html.EscapeString(link.Target) + `"`
	}
	if rel := link.PublicRel(); rel != "" {
		attrs += ` rel="` + html.EscapeString(rel) + `"`
	}
	return attrs, true
}

// The HTML tokenizer discards duplicate attribute names. Inspect the raw
// anchor opening tag to ensure no duplicates or unknown options went unseen.
func validFieldLinkSyntax(tag string) bool {
	if article.DuplicateRichLinkAttribute(tag) != "" {
		return false
	}
	attributes := tag[2 : len(tag)-1] // The caller already parsed the <a> token.
	for strings.Trim(attributes, " \t\n\f") != "" {
		match := fieldLinkAttr.FindStringIndex(attributes)
		if match == nil {
			return false
		}
		attributes = attributes[match[1]:]
	}
	return true // Normalize requires href after decoding.
}

func writeFieldText(w *strings.Builder, raw string, parent *fieldTag) bool {
	if !strings.Contains(raw, "\n") {
		w.WriteString(html.EscapeString(html.UnescapeString(raw)))
		return true
	}
	// WordPress applies automatic paragraphs to literal source line endings.
	// Decode entities afterwards so a literal &#10; stays in the text node.
	for index, part := range blankSourceLine.Split(raw, -1) {
		if index != 0 {
			if !parent.flow() {
				return false
			}
			if parent.paragraph {
				w.WriteString("</p>")
			} else {
				w.WriteByte('\n')
			}
			w.WriteString("<p>")
			parent.paragraph = true
		}
		first := true
		for value := range strings.SplitSeq(part, "\n") {
			if !first {
				w.WriteString("<br>")
			}
			first = false
			w.WriteString(html.EscapeString(html.UnescapeString(value)))
		}
	}
	return true
}
