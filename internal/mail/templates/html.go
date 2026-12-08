package templates

import (
	"html"
	"regexp"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/i18n"
)

var (
	paragraphBreak = regexp.MustCompile(`\n[ \t]*\n\s*`)
	webAddress     = regexp.MustCompile(`https?://[^\s<>"]+`)
)

// HTML builds the HTML part of a message from its plain-text body, so both
// parts always say the same. Every character of the text is escaped; blank
// lines separate paragraphs, line breaks stay, and http and https addresses
// become links. Nothing else in the text is interpreted.
func HTML(text, locale string) string {
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><html lang="`)
	if ValidLocale(locale) {
		b.WriteString(html.EscapeString(locale))
	} else {
		b.WriteString("en")
	}
	b.WriteString(`"`)
	if ValidLocale(locale) && i18n.RTL(locale) {
		b.WriteString(` dir="rtl"`)
	}
	b.WriteString(`><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"></head>` +
		`<body style="margin:0;padding:24px;background:#ffffff;color:#1d2b22;font-family:-apple-system,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:15px;line-height:1.6">`)
	for _, paragraph := range paragraphBreak.Split(strings.Trim(NormalizeBody(text), "\n"), -1) {
		b.WriteString(`<p style="margin:0 0 14px">`)
		for i, line := range strings.Split(paragraph, "\n") {
			if i > 0 {
				b.WriteString("<br>")
			}
			writeLine(&b, line)
		}
		b.WriteString("</p>")
	}
	b.WriteString("</body></html>")
	return b.String()
}

func writeLine(b *strings.Builder, line string) {
	for {
		match := webAddress.FindStringIndex(line)
		if match == nil {
			b.WriteString(html.EscapeString(line))
			return
		}
		address := strings.TrimRight(line[match[0]:match[1]], ".,;:!?)]}'")
		end := match[0] + len(address)
		b.WriteString(html.EscapeString(line[:match[0]]))
		escaped := html.EscapeString(address)
		b.WriteString(`<a href="` + escaped + `" style="color:#276b43">` + escaped + "</a>")
		line = line[end:]
	}
}
