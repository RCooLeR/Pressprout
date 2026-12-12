package httpserver

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
)

// Markdown consumes only the existing anonymous DTO. It never decodes stored
// revision envelopes, invokes modules or attempts to recover omitted fields.
func (a *ContentAPI) sendDetail(w http.ResponseWriter, r *http.Request, detail contentAPIDetail, format string, epoch uuid.UUID) {
	if format != "markdown" {
		a.send(w, r, detail, detail.Locale, epoch)
		return
	}
	body, incomplete, err := publicMarkdown(detail)
	if err != nil {
		a.problem(w, r, http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Link", "<"+detail.CanonicalURL+">; rel=\"canonical\"")
	w.Header().Set("X-Pressprout-Markdown-Version", "1")
	w.Header().Set("X-Pressprout-Markdown-Incomplete", strconv.FormatBool(incomplete))
	a.write(w, r, body, detail.Locale, epoch)
}

type markdownProjection struct {
	buffer     contentAPIBuffer
	err        error
	base       *url.URL
	incomplete bool
}

func (m *markdownProjection) write(text string) {
	if m.err == nil {
		_, m.err = m.buffer.Write([]byte(text))
	}
}

func publicMarkdown(detail contentAPIDetail) ([]byte, bool, error) {
	base, err := url.Parse(detail.CanonicalURL)
	if err != nil || base.Host == "" || (base.Scheme != "https" && base.Scheme != "http") {
		return nil, false, fmt.Errorf("invalid public canonical URL")
	}
	m := markdownProjection{base: base, incomplete: detail.Body.Incomplete || detail.PostsPage || len(detail.Fields) > 0}
	m.write("# " + markdownText(detail.Title) + "\n\n")
	m.write("Canonical: [" + markdownText(detail.CanonicalURL) + "](<" + markdownDestination(base) + ">)\n\n")
	m.write("Locale: " + markdownText(detail.Locale) + "\n\n")
	if identity := detail.Documentation; identity != nil {
		m.write("Software release: " + markdownText(identity.SoftwareRelease) + "\n\nTopic: " + markdownText(identity.TopicID) + "\n\n")
		if identity.Development {
			m.write("Development documentation; not a stable software release.\n\n")
		}
	}
	for _, stamp := range []struct {
		label string
		value time.Time
	}{{"Published", detail.PublishedAt}, {"Updated", detail.UpdatedAt}} {
		if !stamp.value.IsZero() {
			m.write(stamp.label + ": " + stamp.value.UTC().Format(time.RFC3339Nano) + "\n\n")
		}
	}
	for _, block := range detail.Body.Blocks {
		if m.err != nil {
			break
		}
		switch block.Type {
		case "heading":
			if block.Level < 1 || block.Level > 6 {
				m.incomplete = true
				continue
			}
			m.write(strings.Repeat("#", block.Level) + " " + strings.ReplaceAll(m.blockText(block), "\n", " ") + "\n\n")
		case "paragraph", "rich-text":
			m.write(m.blockText(block) + "\n\n")
		case "blockquote":
			m.write("> " + strings.ReplaceAll(m.blockText(block), "\n", "\n> ") + "\n\n")
		case "list":
			m.list(block.List, 0)
			m.write("\n")
		case "image":
			if block.Image == nil {
				continue
			}
			if target := m.destination(block.Image.URL); target != "" {
				m.write("![" + markdownText(block.Alt) + "](<" + target + ">)\n\n")
			}
			if block.Caption != "" {
				m.write(markdownText(block.Caption) + "\n\n")
			}
		default:
			m.incomplete = true
		}
	}
	if len(detail.Translations) > 0 {
		m.write("## Available languages\n\n")
		for _, edition := range detail.Translations {
			if target := m.destination(edition.URL); target != "" {
				m.write("- [" + markdownText(edition.Locale) + "](<" + target + ">)\n")
			}
		}
		m.write("\n")
	}
	if m.incomplete {
		m.write("> This text omits content or formatting that requires another presentation. Open the canonical page for the full public presentation.\n")
	}
	return m.buffer.Bytes(), m.incomplete, m.err
}

func (m *markdownProjection) blockText(block contentAPIBlock) string {
	if len(block.Paragraphs) == 0 {
		return markdownText(block.Text)
	}
	paragraphs := make([]string, 0, len(block.Paragraphs))
	for _, paragraph := range block.Paragraphs {
		paragraphs = append(paragraphs, m.runs(paragraph))
	}
	return strings.Join(paragraphs, "\n\n")
}

func (m *markdownProjection) runs(runs []contentAPIRun) string {
	var out, code strings.Builder
	codeTarget := ""
	write := func(text, target string) {
		if target != "" {
			text = "[" + text + "](<" + target + ">)"
		}
		out.WriteString(text)
	}
	flushCode := func() {
		if code.Len() > 0 {
			write(markdownCode(code.String()), codeTarget)
			code.Reset()
		}
	}
	for _, run := range runs {
		if run.Break {
			flushCode()
			out.WriteString("  \n")
			continue
		}
		// CommonMark has no deleted/super/subscript equivalent. Preserve text
		// but report this loss instead of emitting raw HTML or inventing syntax.
		if run.Strike || run.Superscript || run.Subscript {
			m.incomplete = true
		}
		if run.Text == "" {
			continue
		}
		target := ""
		if run.Href != "" {
			target = m.destination(run.Href)
		}
		if run.Code {
			if target != codeTarget {
				flushCode()
			}
			codeTarget = target
			// Adjacent code leaves must share one delimiter pair. Concatenating
			// separately fenced spans can merge their closing/opening backticks.
			code.WriteString(run.Text)
			continue
		}
		flushCode()
		write(markdownText(run.Text), target)
	}
	flushCode()
	return out.String()
}

func (m *markdownProjection) list(list *contentAPIList, depth int) {
	if list == nil || depth > 16 {
		m.incomplete = true
		return
	}
	ordinal := int64(1)
	if list.Reversed {
		ordinal = int64(len(list.Items))
	}
	if list.Start != nil {
		ordinal = int64(*list.Start)
	}
	if list.Type != "" && list.Type != "1" {
		m.incomplete = true
	}
	indent := strings.Repeat("  ", depth)
	for _, item := range list.Items {
		if m.err != nil {
			return
		}
		label := ""
		if list.Ordered {
			// Literal numeric labels retain zero, negative and reversed counters;
			// Markdown's automatic ordered-list renumbering would change them.
			label = markdownText(strconv.FormatInt(ordinal, 10)+".") + " "
		}
		m.write(indent + "- " + label + strings.ReplaceAll(m.runs(item.Runs), "\n", "\n"+indent+"  ") + "\n")
		if item.List != nil {
			m.list(item.List, depth+1)
		}
		if list.Reversed {
			ordinal--
		} else {
			ordinal++
		}
	}
}

func (m *markdownProjection) destination(raw string) string {
	if strings.ContainsAny(raw, "\\\r\n\t") || strings.ContainsFunc(raw, unicode.IsControl) {
		m.incomplete = true
		return ""
	}
	target, err := url.Parse(raw)
	if err != nil || target.User != nil {
		m.incomplete = true
		return ""
	}
	target = m.base.ResolveReference(target)
	if target.Scheme != "http" && target.Scheme != "https" && target.Scheme != "mailto" {
		m.incomplete = true
		return ""
	}
	return markdownDestination(target)
}

func markdownDestination(target *url.URL) string {
	// Angle-delimited CommonMark destinations still need literal backslashes
	// and angle brackets encoded. Ampersands must not become character entities.
	return strings.NewReplacer("<", "%3C", ">", "%3E", "\\", "%5C", " ", "%20", "&", "&amp;").Replace(target.String())
}

// markdownText writes untrusted text as literal CommonMark inline content on
// one line. Characters that can open markup anywhere in a line (links and
// images, emphasis, code, raw HTML, entity references, GFM tables and
// strikethrough, heading closers) are always escaped. Characters that open a
// block (list item, ordered list marker, thematic break, setext underline) are
// escaped only where the text starts, since a caller may put it at the start of
// a line, and a final '!' is escaped because a caller may follow it with a
// link. Other punctuation stays literal, so prose such as "pressprout.org" or
// "read-only" reads as written.
func markdownText(text string) string {
	var out strings.Builder
	start, digits := true, false // only spaces, then only digits, so far
	for i, r := range text {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			r = ' '
		}
		escape := r < 128 && strings.ContainsRune("\\`*_[]<>&|~#", r)
		if start {
			switch {
			case r == ' ' && !digits:
			case r >= '0' && r <= '9':
				digits = true
			case digits:
				escape = escape || r == '.' || r == ')'
				start = false
			default:
				escape = escape || r == '-' || r == '+' || r == '='
				start = false
			}
		}
		if r == '!' && i == len(text)-1 {
			escape = true
		}
		if escape {
			out.WriteByte('\\')
		}
		out.WriteRune(r)
	}
	return out.String()
}

func markdownCode(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, text)
	longest, current := 0, 0
	for _, r := range text {
		if r == '`' {
			current++
			longest = max(longest, current)
		} else {
			current = 0
		}
	}
	fence := strings.Repeat("`", longest+1)
	if strings.HasPrefix(text, "`") || strings.HasSuffix(text, "`") || strings.HasPrefix(text, " ") && strings.HasSuffix(text, " ") && strings.Trim(text, " ") != "" {
		text = " " + text + " "
	}
	return fence + text + fence
}
