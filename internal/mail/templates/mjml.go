package templates

import (
	"encoding/xml"
	"errors"
	"html"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	mjml "github.com/remisb/mjml-mini"

	"github.com/RCooLeR/Pressprout/internal/i18n"
)

// MJMLPrefix opts a template into the visual editor's MJML format.
// Ordinary template bodies, including text that looks like HTML, stay literal.
const MJMLPrefix = "<!-- pressprout:mjml -->\n"

// The record separator cannot come from a plain template or a substituted
// value. A message carries its filled design through sealing, retries and
// resends without re-reading the current version of the template.
const queuedMJML = "\x1epressprout:mjml:1\n"

var (
	errDesign    = errors.New("invalid mail design")
	color        = regexp.MustCompile(`^#[a-fA-F0-9]{6}$`)
	fontSize     = regexp.MustCompile(`^(1[2-9]|[23][0-9]|40)px$`)
	spacerHeight = regexp.MustCompile(`^([4-9]|[1-5][0-9]|6[0-4])px$`)
	spacing      = regexp.MustCompile(`^([0-9]|[1-5][0-9]|6[0-4])px$`)
	columnWidth  = regexp.MustCompile(`^([1-9][0-9]|100)%$`)
	imageWidth   = regexp.MustCompile(`^([1-9][0-9]?|[1-5][0-9]{2}|600)px$`)
	dividerWidth = regexp.MustCompile(`^([1-9]|10)px$`)
)

// Parts contains the alternatives shown in previews and sent by every transport.
type Parts struct {
	Text string
	HTML string
}

// MessageParts compiles a filled, unsealed queue body. Only the reconstructed
// document reaches the MJML compiler. Do not load default external web fonts.
func MessageParts(body, locale string) (Parts, error) {
	source, designed := strings.CutPrefix(body, queuedMJML)
	if !designed {
		return Parts{Text: body, HTML: HTML(body, locale)}, nil
	}
	doc, err := emailMarkup(source, locale, nil)
	if err != nil {
		return Parts{}, err
	}
	result, err := mjml.Compile([]byte(doc), mjml.Options{Fonts: map[string]string{}, Minify: true})
	if err != nil {
		return Parts{}, errDesign
	}
	return Parts{Text: result.Text, HTML: result.HTML}, nil
}

// ValidPattern accepts one reusable block or section. Patterns can be purely
// decorative. Variable requirements belong to the destination notification.
func ValidPattern(source string) bool {
	if len(source) > MaxBodyBytes || utf8.RuneCountInString(source) > MaxBodyRunes {
		return false
	}
	var n Notification
	for _, item := range catalog {
		n.Variables = append(n.Variables, item.Variables...)
	}
	for _, p := range parse(source) {
		if _, known := n.Variable(p.variable); p.malformed || p.variable != "" && !known {
			return false
		}
	}
	_, err := markup(source, "en", &n, true)
	return err == nil
}

func emailMarkup(source, locale string, notification *Notification) (string, error) {
	return markup(source, locale, notification, false)
}

// A document has one body with one or more sections. MJML ending tags can
// normally contain arbitrary HTML. Here they contain text only. The decoder
// rejects nesting, directives, comments, namespaces and duplicate attributes.
// With a notification, check the template before substitution. On delivery,
// validate the actual URLs again and escape all decoded text and attributes.
func markup(source, locale string, notification *Notification, pattern bool) (string, error) {
	if strings.Contains(source, "<!") || strings.Contains(source, "<?") {
		return "", errDesign
	}
	if !ValidLocale(locale) {
		locale = "en"
	}
	direction := "ltr"
	if i18n.RTL(locale) {
		direction = "rtl"
	}
	var out, content strings.Builder
	decoder := xml.NewDecoder(strings.NewReader(source))
	layout := [...]string{"mjml", "mj-body", "mj-section", "mj-column"}
	base := 0
	if pattern {
		base = 4
		if strings.HasPrefix(strings.TrimSpace(source), "<mj-section") {
			base = 2
		}
	}
	depth, sections, columns, blocks := base, 0, 0, 0
	widths, total := 0, 0
	root, body := false, false
	hasMessage := false
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", errDesign
		}
		switch el := token.(type) {
		case xml.StartElement:
			tag := el.Name.Local
			if el.Name.Space != "" || depth == base && root {
				return "", errDesign
			}
			root = true
			switch {
			case depth < len(layout):
				if tag != layout[depth] {
					return "", errDesign
				}
				switch tag {
				case "mj-body":
					if body {
						return "", errDesign
					}
					body = true
				case "mj-section":
					sections++
					if sections > 40 {
						return "", errDesign
					}
					columns, widths, total = 0, 0, 0
				case "mj-column":
					columns++
					if columns > 4 {
						return "", errDesign
					}
					for _, attr := range el.Attr {
						if attr.Name.Local == "width" {
							width, err := strconv.Atoi(strings.TrimSuffix(attr.Value, "%"))
							if err != nil {
								return "", errDesign
							}
							widths++
							total += width
						}
					}
				}
			case depth == len(layout) && blocks < 40:
				switch tag {
				case "mj-text", "mj-button", "mj-divider", "mj-spacer", "mj-image":
				default:
					return "", errDesign
				}
				blocks++
				content.Reset()
			default:
				return "", errDesign
			}
			out.WriteString("<" + tag)
			if !writeAttributes(&out, tag, el.Attr, notification) {
				return "", errDesign
			}
			switch tag {
			case "mjml":
				out.WriteString(` lang="` + html.EscapeString(locale) + `" dir="` + direction + `"`)
			case "mj-section":
				out.WriteString(` direction="` + direction + `"`)
			case "mj-text", "mj-button":
				out.WriteString(` font-family="Arial, Helvetica, sans-serif" line-height="1.5"`)
				if tag == "mj-text" && direction == "rtl" && !hasAttribute(el.Attr, "align") {
					out.WriteString(` align="right"`)
				}
			}
			out.WriteByte('>')
			depth++
		case xml.CharData:
			if depth == len(layout)+1 {
				content.Write(el)
			} else if strings.TrimSpace(string(el)) != "" {
				return "", errDesign
			}
		case xml.EndElement:
			depth--
			tag := el.Name.Local
			if tag == "mj-section" && (columns == 0 || widths > 0 && (widths != columns || total != 100)) {
				return "", errDesign
			}
			if depth == len(layout) {
				text := content.String()
				switch tag {
				case "mj-text", "mj-button":
					if notification != nil && (strings.TrimSpace(text) == "" || !safeLinkText(tag, text, notification)) {
						return "", errDesign
					}
					hasMessage = true
					for i, line := range strings.Split(text, "\n") {
						if i > 0 {
							out.WriteString("<br />")
						}
						if tag == "mj-text" {
							writeLine(&out, line)
						} else {
							out.WriteString(html.EscapeString(line))
						}
					}
				default:
					if strings.TrimSpace(text) != "" {
						return "", errDesign
					}
				}
			}
			out.WriteString("</" + tag + ">")
		default:
			return "", errDesign
		}
	}
	if !root || depth != base || !pattern && !hasMessage {
		return "", errDesign
	}
	return out.String(), nil
}

func hasAttribute(attrs []xml.Attr, name string) bool {
	for _, attr := range attrs {
		if attr.Name.Local == name {
			return true
		}
	}
	return false
}

func writeAttributes(out *strings.Builder, tag string, attrs []xml.Attr, n *Notification) bool {
	for i, attr := range attrs {
		key, value := attr.Name.Local, attr.Value
		if attr.Name.Space != "" || hasAttribute(attrs[:i], key) {
			return false
		}
		var valid bool
		switch key {
		case "background-color":
			valid = (tag == "mj-body" || tag == "mj-section" || tag == "mj-column" || tag == "mj-button") && color.MatchString(value)
		case "width":
			valid = tag == "mj-column" && columnWidth.MatchString(value) || tag == "mj-image" && imageWidth.MatchString(value)
		case "padding":
			valid = tag != "mjml" && tag != "mj-body" && spacing.MatchString(value)
		case "border-radius":
			valid = tag == "mj-button" && spacing.MatchString(value)
		case "border-width":
			valid = tag == "mj-divider" && dividerWidth.MatchString(value)
		case "color":
			valid = (tag == "mj-text" || tag == "mj-button") && color.MatchString(value)
		case "font-size":
			valid = (tag == "mj-text" || tag == "mj-button") && fontSize.MatchString(value)
		case "font-weight":
			valid = tag == "mj-text" && (value == "bold" || value == "normal")
		case "align":
			valid = (tag == "mj-text" || tag == "mj-button" || tag == "mj-image") && (value == "left" || value == "center" || value == "right")
		case "height":
			valid = tag == "mj-spacer" && spacerHeight.MatchString(value)
		case "border-color":
			valid = tag == "mj-divider" && color.MatchString(value)
		case "href":
			// Optional review and article links are empty without a desk
			// origin. Keep their label without creating a broken link.
			if n == nil && value == "" {
				continue
			}
			valid = tag == "mj-button" && (webURL(value) || linkVariable(value, n))
		case "src":
			valid = tag == "mj-image" && strings.HasPrefix(value, "https://") && webURL(value)
		case "alt":
			valid = tag == "mj-image" && !strings.Contains(value, "{{")
		}
		if !valid {
			return false
		}
		out.WriteString(" " + key + `="` + html.EscapeString(value) + `"`)
	}
	return (tag != "mj-button" || hasAttribute(attrs, "href")) && (tag != "mj-image" || hasAttribute(attrs, "src"))
}

func webURL(value string) bool {
	if strings.ContainsAny(value, "{}<>\\\"`") || strings.ContainsFunc(value, unicode.IsSpace) {
		return false
	}
	u, err := url.Parse(value)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
}

func linkVariable(value string, n *Notification) bool {
	if n == nil {
		return false
	}
	pieces := parse(value)
	if len(pieces) != 1 || !strings.HasSuffix(pieces[0].variable, "_link") {
		return false
	}
	_, ok := n.Variable(pieces[0].variable)
	return ok
}

// A one-time link belongs in its own text run or as the entire destination
// of a button, never in the label or query string of a different link.
func safeLinkText(tag, text string, n *Notification) bool {
	pieces := parse(text)
	for i, piece := range pieces {
		if v, ok := n.Variable(piece.variable); ok && v.BodyOnly {
			if tag != "mj-text" || i > 0 && !strings.HasSuffix(pieces[i-1].text, " ") && !strings.HasSuffix(pieces[i-1].text, "\n") {
				return false
			}
		}
	}
	return true
}
