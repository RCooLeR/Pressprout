package svgsanitize

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

const ns = `xmlns="http://www.w3.org/2000/svg"`

func sanitize(t *testing.T, src string) string {
	t.Helper()
	result, err := Sanitize([]byte(src), 1280)
	if err != nil {
		t.Fatalf("Sanitize: %v\n%s", err, src)
	}
	assertSafe(t, result.SVG)
	return string(result.SVG)
}

// assertSafe re-parses the output and checks the properties every rendition
// must have, whatever the input was.
func assertSafe(t *testing.T, out []byte) {
	t.Helper()
	d := xml.NewDecoder(bytes.NewReader(out))
	d.Strict = true
	first := true
	for {
		token, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("output is not well-formed: %v\n%s", err, out)
		}
		switch tok := token.(type) {
		case xml.StartElement:
			if first && (tok.Name.Local != "svg" || tok.Name.Space != svgNamespace) {
				t.Fatalf("root is %v", tok.Name)
			}
			first = false
			if tok.Name.Space != svgNamespace || !elements[tok.Name.Local] {
				t.Fatalf("unexpected element %v in\n%s", tok.Name, out)
			}
			for _, a := range tok.Attr {
				name := strings.ToLower(a.Name.Local)
				value := strings.ToLower(a.Value)
				if strings.HasPrefix(name, "on") && !textAttributes[a.Name.Local] && !valueAttributes[a.Name.Local] {
					t.Fatalf("event handler %s survived", a.Name.Local)
				}
				if a.Name.Space != "" && a.Name.Space != "xmlns" && a.Name.Space != xmlNamespace {
					t.Fatalf("foreign attribute %v survived", a.Name)
				}
				if name == "href" && !strings.HasPrefix(value, "#") && !strings.HasPrefix(value, "data:image/") {
					t.Fatalf("external reference %q survived", a.Value)
				}
				if strings.Contains(value, "javascript:") || strings.Contains(value, "url(http") || strings.Contains(value, "url(//") {
					t.Fatalf("unsafe value %s=%q survived", a.Name.Local, a.Value)
				}
			}
		case xml.CharData:
			if lower := strings.ToLower(string(tok)); strings.Contains(lower, "@import") || strings.Contains(lower, "url(http") {
				t.Fatalf("unsafe text %q survived", tok)
			}
		case xml.Comment, xml.ProcInst, xml.Directive:
			t.Fatalf("unexpected %T in output", tok)
		}
	}
}

func TestSanitizeKeepsOrdinaryDrawing(t *testing.T) {
	src := `<?xml version="1.0" encoding="UTF-8"?>
<!-- exported by an editor -->
<svg ` + ns + ` viewBox="0 0 1080 384" width="1080" height="384" role="img" aria-label="Cable &amp; charger" stroke-linecap="round">
<title>Cable &amp; charger</title>
<defs><linearGradient id="sky" x1="0" y1="0" x2=".9" y2="1"><stop offset="0" stop-color="#11273f"/><stop offset="1" stop-color="#28686d" stop-opacity=".95"/></linearGradient>
<style>.label{font:600 14px "Segoe UI",Arial,sans-serif;fill:rgb(20 30 40)} @media (max-width: 600px){.label{display:none}}</style></defs>
<rect width="1080" height="384" fill="url(#sky)" rx="12"/>
<g transform="translate(183 220) scale(1.23) translate(-120 -100)"><circle cx="10" cy="10" r="4" fill="#fff" opacity=".5"/></g>
<text x="40" y="60" font-family="Segoe UI, Arial, sans-serif" font-size="28" font-weight="700" text-anchor="start" class="label">Заряджання <tspan dy="1em">авто</tspan></text>
<use href="#mark" x="5"/><path id="mark" d="M0 0L10 10" stroke="#000" stroke-dasharray="4 2"/>
</svg>`
	result, err := Sanitize([]byte(src), 1280)
	if err != nil {
		t.Fatal(err)
	}
	assertSafe(t, result.SVG)
	out := string(result.SVG)
	if result.Width != 1080 || result.Height != 384 {
		t.Fatalf("size %dx%d", result.Width, result.Height)
	}
	for _, want := range []string{
		`<svg xmlns="http://www.w3.org/2000/svg" width="1080" height="384" viewBox="0 0 1080 384" role="img" aria-label="Cable &amp; charger" stroke-linecap="round">`,
		`<title>Cable &amp; charger</title>`, `fill="url(#sky)"`, `stop-opacity=".95"`,
		`transform="translate(183 220) scale(1.23) translate(-120 -100)"`,
		`font-family="Segoe UI, Arial, sans-serif"`, `Заряджання <tspan dy="1em">авто</tspan>`,
		`<use href="#mark" x="5"/>`, `@media (max-width: 600px){.label{display:none}}`, `font:600 14px "Segoe UI",Arial,sans-serif`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "exported by") || strings.Contains(out, "<?xml") {
		t.Errorf("comment or declaration kept:\n%s", out)
	}
	again, err := Sanitize(result.SVG, 1280)
	if err != nil || !bytes.Equal(again.SVG, result.SVG) {
		t.Fatalf("sanitizing the output again changed it: %v\n%s\n%s", err, result.SVG, again.SVG)
	}
}

// Hostile documents that can be cleaned: the dangerous part is removed and the
// drawing stays.
func TestSanitizeCleansHostileContent(t *testing.T) {
	cases := []struct {
		name, body string
		gone       []string
	}{
		{"script element", `<script>alert(1)</script><script xlink:href="https://evil.example/x.js"/>`, []string{"script", "alert"}},
		{"event handlers", `<rect width="1" height="1" onload="alert(1)" onclick="alert(2)" ONMOUSEOVER="x"/>`, []string{"onload", "onclick", "alert", "ONMOUSEOVER"}},
		{"javascript link", `<a href="javascript:alert(1)"><rect width="1" height="1"/></a><a xlink:href="javascript:alert(2)" target="_top"><text>x</text></a>`, []string{"javascript", "<a", "target"}},
		{"foreignObject", `<foreignObject width="100" height="100"><div xmlns="http://www.w3.org/1999/xhtml"><img src="x" onerror="alert(1)"/></div></foreignObject>`, []string{"foreignObject", "onerror", "img", "div"}},
		{"animation rewrites href", `<a><animate attributeName="href" values="javascript:alert(1)"/><set attributeName="href" to="javascript:alert(2)"/><text>x</text></a><animateTransform attributeName="transform" type="rotate"/><animateMotion path="M0 0"/>`, []string{"animate", "set ", "javascript", "animateMotion"}},
		{"external image", `<image href="https://evil.example/track.png" width="1" height="1"/><image xlink:href="//evil.example/t.png"/><image href="file:///etc/passwd"/>`, []string{"evil", "image", "passwd"}},
		{"nested svg data uri", `<image href="data:image/svg+xml;base64,PHN2ZyBvbmxvYWQ9YWxlcnQoMSk+" width="1" height="1"/><image href="data:text/html,&lt;script&gt;alert(1)&lt;/script&gt;"/>`, []string{"data:image/svg", "data:text", "image"}},
		{"external use", `<use href="https://evil.example/sprite.svg#icon"/><use xlink:href="other.svg#a"/><use href="data:image/svg+xml,&lt;svg/&gt;#x"/>`, []string{"evil", "other.svg", "data:"}},
		{"external paint", `<rect width="1" height="1" fill="url(https://evil.example/p.svg#g)" stroke="url('//evil.example/a#b')" filter="url(&quot;http://evil.example/f#x&quot;)" mask="url(other.svg#m)"/>`, []string{"evil", "other.svg", "fill=", "stroke=", "filter=", "mask="}},
		{"escaped url in attribute", `<rect width="1" height="1" fill="u\72l(https://evil.example/x)"/>`, []string{"evil", "fill="}},
		{"style sheet import", `<style>@import url(https://evil.example/a.css); rect{fill:red}</style>`, []string{"@import", "evil", "<style"}},
		{"style sheet font face", `<style>@font-face{font-family:X;src:url(https://evil.example/f.woff)} text{font-family:X}</style>`, []string{"font-face", "evil"}},
		{"style sheet external url", `<style>rect{fill:url(https://evil.example/g.svg#a)}</style>`, []string{"evil"}},
		{"style sheet escape", `<style>rect{background:\75rl(https://evil.example/x)}</style>`, []string{"evil"}},
		{"style sheet comment split", `<style>rect{fill:u/**/rl(https://evil.example/x)}</style>`, []string{"evil"}},
		{"style sheet image-set", `<style>rect{background-image:image-set("https://evil.example/x.png" 1x)}</style>`, []string{"evil", "image-set"}},
		{"style sheet expression", `<style>rect{width:expression(alert(1))}</style>`, []string{"expression", "alert"}},
		{"style sheet binding", `<style>rect{-moz-binding:url(https://evil.example/x.xml#b);behavior:url(x.htc)}</style>`, []string{"binding", "behavior", "evil"}},
		{"style sheet html breakout", `<style><![CDATA[</style><script>alert(1)</script>]]></style>`, []string{"script", "alert"}},
		{"style attribute", `<rect width="1" height="1" style="fill:red;background:url(https://evil.example/x)"/><rect width="2" height="2" style="fill:blue"/>`, []string{"evil", "fill:red"}},
		{"stylesheet processing instruction", `<?xml-stylesheet href="https://evil.example/a.css"?><rect width="1" height="1"/>`, []string{"xml-stylesheet", "evil"}},
		{"feImage", `<filter id="f"><feImage href="https://evil.example/x.png"/><feImage href="#r"/><feConvolveMatrix order="3"/><feGaussianBlur stdDeviation="2"/></filter>`, []string{"feImage", "evil", "feConvolveMatrix"}},
		{"html namespace and editor metadata", `<metadata><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"/></metadata><html:script xmlns:html="http://www.w3.org/1999/xhtml">alert(1)</html:script><rect xmlns:inkscape="http://www.inkscape.org/namespaces/inkscape" inkscape:label="C:\Users\someone\art" width="1" height="1"/>`, []string{"metadata", "RDF", "alert", "inkscape", "Users"}},
		{"iframe embed object", `<iframe src="https://evil.example"/><embed src="x"/><object data="x"/><video src="x"/><audio src="x"/>`, []string{"iframe", "embed", "object", "video", "audio", "evil"}},
		{"svg fonts cursors profiles", `<font><glyph unicode="a"/></font><cursor href="https://evil.example/c.png"/><color-profile href="https://evil.example/p.icc"/>`, []string{"font>", "glyph", "cursor", "color-profile", "evil"}},
		{"data attributes and unknown attributes", `<rect width="1" height="1" data-x="1" formaction="x" tabindex="0" requiredExtensions="http://evil.example"/>`, []string{"data-x", "formaction", "tabindex", "requiredExtensions"}},
		{"elements inside title", `<title>Plain <script>alert(1)</script>text</title>`, []string{"script", "alert"}},
		{"javascript in presentation value", `<rect width="1" height="1" fill="javascript:alert(1)"/>`, []string{"javascript"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := `<svg ` + ns + ` xmlns:xlink="http://www.w3.org/1999/xlink" width="10" height="10">` + tc.body + `<circle r="1"/></svg>`
			out := sanitize(t, src)
			for _, gone := range tc.gone {
				if strings.Contains(out, gone) {
					t.Errorf("%q survived:\n%s", gone, out)
				}
			}
			if !strings.Contains(out, `<circle r="1"/>`) {
				t.Errorf("drawing lost:\n%s", out)
			}
		})
	}
}

// Hostile documents that are refused outright.
func TestSanitizeRejectsUnsafeDocuments(t *testing.T) {
	deep := strings.Repeat("<g>", maxDepth) + strings.Repeat("</g>", maxDepth)
	many := strings.Repeat(`<rect width="1" height="1"/>`, maxElements)
	bomb := `<defs><g id="a0"><rect width="1" height="1"/></g>`
	for i := 1; i <= 12; i++ {
		bomb += fmt.Sprintf(`<g id="a%d">`, i) + strings.Repeat(fmt.Sprintf(`<use href="#a%d"/>`, i-1), 10) + `</g>`
	}
	bomb += `</defs><use href="#a12"/>`
	filters := `<filter id="f">` + strings.Repeat(`<feGaussianBlur stdDeviation="1"/>`, maxFilterPrimitives+1) + `</filter>`
	cases := map[string]string{
		"billion laughs":       `<?xml version="1.0"?><!DOCTYPE svg [<!ENTITY lol "lol"><!ENTITY lol2 "&lol;&lol;&lol;&lol;&lol;">]><svg ` + ns + ` width="1" height="1"><text>&lol2;</text></svg>`,
		"external entity":      `<!DOCTYPE svg [<!ENTITY xxe SYSTEM "file:///etc/passwd">]><svg ` + ns + ` width="1" height="1"><text>&xxe;</text></svg>`,
		"parameter entity":     `<!DOCTYPE svg [<!ENTITY % remote SYSTEM "https://evil.example/x.dtd"> %remote;]><svg ` + ns + ` width="1" height="1"/>`,
		"undefined entity":     `<svg ` + ns + ` width="1" height="1"><text>&nbsp;</text></svg>`,
		"not well-formed":      `<svg ` + ns + ` width="1" height="1"><g></svg>`,
		"html root":            `<html><body><svg ` + ns + ` width="1" height="1"/></body></html>`,
		"xhtml namespace root": `<svg xmlns="http://www.w3.org/1999/xhtml" width="1" height="1"/>`,
		"no root":              `<?xml version="1.0"?>`,
		"empty":                ``,
		"two roots":            `<svg ` + ns + ` width="1" height="1"/><svg ` + ns + ` width="1" height="1"/>`,
		"text after root":      `<svg ` + ns + ` width="1" height="1"/>trailing`,
		"latin1 declared":      `<?xml version="1.0" encoding="ISO-8859-1"?><svg ` + ns + ` width="1" height="1"/>`,
		"invalid utf-8":        "<svg " + ns + " width=\"1\" height=\"1\"><text>\xff\xfe</text></svg>",
		"too deep":             `<svg ` + ns + ` width="1" height="1">` + deep + `</svg>`,
		"too many elements":    `<svg ` + ns + ` width="1" height="1">` + many + `</svg>`,
		"too many attributes":  `<svg ` + ns + ` width="1" height="1"><rect ` + strings.Repeat(`a="1" `, 0) + attrs(maxAttributes+1) + `/></svg>`,
		"use expansion bomb":   `<svg ` + ns + ` width="1" height="1">` + bomb + `</svg>`,
		"use cycle":            `<svg ` + ns + ` width="1" height="1"><g id="a"><use href="#b"/></g><g id="b"><use href="#a"/></g></svg>`,
		"filter bomb":          `<svg ` + ns + ` width="1" height="1">` + filters + `</svg>`,
		"no size":              `<svg ` + ns + `><rect width="1" height="1"/></svg>`,
		"percent size":         `<svg ` + ns + ` width="100%" height="100%"/>`,
		"bad viewBox":          `<svg ` + ns + ` viewBox="0 0 0 10"/>`,
		"huge size":            `<svg ` + ns + ` width="1e9" height="1"/>`,
		"oversized file":       `<svg ` + ns + ` width="1" height="1"><desc>` + strings.Repeat("x", MaxBytes) + `</desc></svg>`,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Sanitize([]byte(src), 1280)
			if !errors.Is(err, ErrRejected) {
				t.Fatalf("got %v, want a rejection", err)
			}
		})
	}
}

func attrs(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, ` x%d="1"`, i)
	}
	return b.String()
}

func TestSanitizeSize(t *testing.T) {
	cases := []struct {
		root          string
		width, height int
		viewBox       string
	}{
		{`width="1080" height="384" viewBox="0 0 540 192"`, 1080, 384, "0 0 540 192"},
		{`viewBox="0 0 2560 1440"`, 1280, 720, "0 0 2560 1440"},
		{`width="2000px" height="500px"`, 1280, 320, "0 0 2000 500"},
		{`width="10in" height="5in"`, 960, 480, "0 0 960 480"},
		{`width="300" viewBox="0 0 30 10"`, 300, 100, "0 0 30 10"},
		{`height="50" viewBox="-5 -5 20 10"`, 100, 50, "-5 -5 20 10"},
		{`viewBox="0,0,0.4,0.2"`, 1, 1, "0,0,0.4,0.2"},
		{`width="1280" height="0.5"`, 1280, 1, "0 0 1280 0.5"},
	}
	for _, tc := range cases {
		result, err := Sanitize([]byte(`<svg `+ns+` `+tc.root+` x="5"/>`), 1280)
		if err != nil {
			t.Fatalf("%s: %v", tc.root, err)
		}
		want := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="%s"/>`, tc.width, tc.height, tc.viewBox)
		if result.Width != tc.width || result.Height != tc.height || string(result.SVG) != want {
			t.Errorf("%s: got %dx%d %s, want %s", tc.root, result.Width, result.Height, result.SVG, want)
		}
	}
}

func TestSanitizeWithoutNamespaceAndWithDoctype(t *testing.T) {
	src := `<?xml version="1.0" encoding="utf-8"?>
<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd">
<svg version="1.1" width="20" height="10"><switch><foreignObject requiredExtensions="http://ns.adobe.com/AdobeIllustrator/10.0/"/><g><rect width="20" height="10" fill="#123"/></g></switch><image width="2" height="2" xlink:href="data:image/png;base64,iVBORw0KGgo=" xmlns:xlink="http://www.w3.org/1999/xlink"/></svg>`
	out := sanitize(t, "\xef\xbb\xbf"+src)
	want := `<svg xmlns="http://www.w3.org/2000/svg" width="20" height="10" viewBox="0 0 20 10"><switch><g><rect width="20" height="10" fill="#123"/></g></switch><image width="2" height="2" href="data:image/png;base64,iVBORw0KGgo="/></svg>`
	if out != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
}

func TestSniff(t *testing.T) {
	yes := []string{
		`<svg xmlns="http://www.w3.org/2000/svg"/>`,
		"\xef\xbb\xbf  <?xml version=\"1.0\"?>\n<!-- Generator: an editor -->\n<!DOCTYPE svg PUBLIC \"-//W3C//DTD SVG 1.1//EN\" \"http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd\">\n<svg\n version=\"1.1\">",
		`<!DOCTYPE svg [<!ENTITY a "b">]><svg>`,
		`<svg>`,
	}
	no := []string{
		``, `<svgx>`, `<html><svg>`, `<?xml version="1.0"?><root/>`, `<!-- unterminated <svg>`, `<svg`,
		"\xfe\xff\x00<\x00s\x00v\x00g", `GIF89a<svg>`,
	}
	for _, s := range yes {
		if !Sniff([]byte(s)) {
			t.Errorf("Sniff(%q) = false", s)
		}
	}
	for _, s := range no {
		if Sniff([]byte(s)) {
			t.Errorf("Sniff(%q) = true", s)
		}
	}
}

func TestSanitizeAllowsLargeAttributesUpToMaxBytes(t *testing.T) {
	// Complex vector paths (>256 KiB) and embedded raster data URIs on <image>
	// (such as Figma-exported SVGs) are bounded by the configured maxBytes
	// ceiling (Settings > Limits > max_svg_kib) rather than a fixed 256 KiB
	// per-attribute cap.
	pathData := "M0 0" + strings.Repeat("L1 1", 75_000) // ~300 KiB path
	pathSrc := `<svg ` + ns + ` viewBox="0 0 100 100" width="100" height="100"><path d="` + pathData + `"/></svg>`
	res, err := Sanitize([]byte(pathSrc), 1280)
	if err != nil {
		t.Fatalf("expected 300 KiB path to sanitize cleanly under 2 MiB ceiling: %v", err)
	}
	assertSafe(t, res.SVG)

	payload := strings.Repeat("AAAA", 85_000) // ~340 KiB base64 payload (>256 KiB, <2 MiB)
	src := `<svg ` + ns + ` xmlns:xlink="http://www.w3.org/1999/xlink" width="508" height="601" viewBox="0 0 508 601">` +
		`<rect width="508" height="601" fill="url(#pattern0)"/>` +
		`<defs><pattern id="pattern0" width="1" height="1"><use xlink:href="#image0"/></pattern>` +
		`<image id="image0" width="100" height="100" xlink:href="data:image/jpeg;base64,` + payload + `"/></defs></svg>`
	res, err = Sanitize([]byte(src), 1280)
	if err != nil {
		t.Fatalf("expected 340 KiB embedded raster <image> to sanitize cleanly: %v", err)
	}
	assertSafe(t, res.SVG)
	if !strings.Contains(string(res.SVG), `href="data:image/jpeg;base64,`+payload+`"`) {
		t.Fatal("embedded raster href was not preserved")
	}
	again, err := Sanitize(res.SVG, 1280)
	if err != nil || !bytes.Equal(again.SVG, res.SVG) {
		t.Fatalf("sanitizing output again changed it: %v", err)
	}

	// Still enforces the overall maxBytes ceiling.
	if _, err := SanitizeWithMaxBytes([]byte(src), 1280, 256<<10); !errors.Is(err, ErrRejected) {
		t.Fatalf("expected maxBytes rejection for 340 KiB SVG under 256 KiB limit, got %v", err)
	}
	// Hostile nested SVG data URI is stripped regardless of size.
	nestedSVG := `<svg ` + ns + ` width="10" height="10"><image width="10" height="10" href="data:image/svg+xml;base64,` + payload + `"/><circle r="1"/></svg>`
	cleaned, err := Sanitize([]byte(nestedSVG), 1280)
	if err != nil {
		t.Fatalf("unexpected error sanitizing nested svg image: %v", err)
	}
	assertSafe(t, cleaned.SVG)
	if strings.Contains(string(cleaned.SVG), "data:image/svg") || strings.Contains(string(cleaned.SVG), "<image") {
		t.Fatal("nested SVG data URI survived sanitization")
	}
}

// FuzzSanitize checks the output invariants for arbitrary input.
func FuzzSanitize(f *testing.F) {
	f.Add([]byte(`<svg ` + ns + ` viewBox="0 0 4 4"><style>rect{fill:url(#g)}</style><defs><linearGradient id="g"/></defs><rect width="4" height="4" style="stroke:red"/></svg>`))
	f.Add([]byte(`<svg ` + ns + ` width="1" height="1"><a href="javascript:x"><text>x</text></a></svg>`))
	f.Fuzz(func(t *testing.T, src []byte) {
		result, err := Sanitize(src, 1280)
		if err != nil {
			if !errors.Is(err, ErrRejected) {
				t.Fatalf("unexpected error %v", err)
			}
			return
		}
		assertSafe(t, result.SVG)
		if result.Width < 1 || result.Height < 1 || result.Width > 1280 || result.Height > 1280 {
			t.Fatalf("size %dx%d", result.Width, result.Height)
		}
	})
}
