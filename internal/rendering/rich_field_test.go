package rendering

import (
	"bytes"
	"strings"
	"testing"

	article "github.com/RCooLeR/Pressprout/internal/content"
)

func TestRichFieldHTML(t *testing.T) {
	for _, tt := range []struct{ name, source, want string }{
		{"WordPress source lines", "First &amp; best\r\nSecond\n\n<strong>Third</strong>.", "<p>First &amp; best<br>Second</p><p><strong>Third</strong>.</p>"},
		{"paragraph and href", `<p><b>Історія</b> &amp; чай<br /><a href="/en/path?x=1&amp;y=2">Next</a></p>`, `<p><strong>Історія</strong> &amp; чай<br><a href="/en/path?x=1&amp;y=2">Next</a></p>`},
		{"prefix and marked link", `<a href="/post">One <i>two</i> three</a>`, `<p><a href="/post">One <em>two</em> three</a></p>`},
		{"semantic baseline marks", `<p>H<sub>2</sub>O and <a href="/science" target="_blank"><em>x<sup>2</sup></em></a></p>`, `<p>H<sub>2</sub>O and <a href="/science" target="_blank" rel="noopener"><em>x<sup>2</sup></em></a></p>`},
		{"canonical link attributes", `<a REL="NOFOLLOW sponsored nofollow" TARGET="_BLANK" href="/guide?x=&quot;safe&quot;&amp;y=2">Read</a>`, `<p><a href="/guide?x=&#34;safe&#34;&amp;y=2" target="_blank" rel="nofollow sponsored noopener">Read</a></p>`},
		{"new tab without relationships", `<a href="/guide" target="_blank">Open</a>`, `<p><a href="/guide" target="_blank" rel="noopener">Open</a></p>`},
		{"existing isolation relationship", `<a href="/guide" target="_blank" rel="NOOPENER noreferrer">Read</a>`, `<p><a href="/guide" target="_blank" rel="noopener noreferrer">Read</a></p>`},
		{"same tab without relationships", `<a href="#section" target="_SELF">Jump</a>`, `<p><a href="#section" target="_self">Jump</a></p>`},
		{"relationship without target", `<a rel=" UGC&#9;tag " href="/guide">Tagged</a>`, `<p><a href="/guide" rel="ugc tag">Tagged</a></p>`},
		{"empty optional attributes", `<a href="/guide" target="" rel=" ">Read</a>`, `<p><a href="/guide">Read</a></p>`},
		{"unquoted path", `<a href=/guide>Read</a>`, `<p><a href="/guide">Read</a></p>`},
		{"quoted delimiter before second option", `<a href='/guide?x=>1' rel = "me">Read</a>`, `<p><a href="/guide?x=&gt;1" rel="me">Read</a></p>`},
		{"marked lines", "<strong>One\nTwo</strong>", "<p><strong>One<br>Two</strong></p>"},
		{"existing break", "One<br>\r\nTwo", "<p>One<br>Two</p>"},
		{"explicit lines", "<p>One\nTwo</p>", "<p>One<br>Two</p>"},
		{"text entities", "<p>&lt;demo&gt; &#91;tag&#93; A&#10;B</p>", "<p>&lt;demo&gt; [tag] A\nB</p>"},
		{"literal comparison", "Temperature < 10", "<p>Temperature &lt; 10</p>"},
		{"structured source", `<h2>Supplies</h2><blockquote><p>Text</p></blockquote><ol start="9"><li>Tea<ul><li>Water</li></ul></li></ol>`, "<h2>Supplies</h2><blockquote><p>Text</p></blockquote><ol start=\"9\"><li>Tea\n<ul><li>Water</li></ul></li></ol>"},
		{"TinyMCE saved quote", "<h2>Route</h2>\r\n<blockquote>First <em>quotation</em>.\r\n\r\nSecond.</blockquote>", "<h2>Route</h2><blockquote><p>First <em>quotation</em>.</p><p>Second.</p></blockquote>"},
		{"mixed root flow", "Intro <b>text</b>.\n\n<h2>Header</h2>\nProse.\n\nMore.\n<ul><li>Thing</li></ul>\nEnd.", "<p>Intro <strong>text</strong>.</p><h2>Header</h2><p>Prose.</p><p>More.</p><ul><li>Thing</li></ul><p>End.</p>"},
		{"inline spaces at a block boundary", "First  <em>word</em>  continues. <p>Next</p>", "<p>First  <em>word</em>  continues. </p><p>Next</p>"},
		{"mixed quote", "<blockquote>Intro\n\n<p>Middle</p>\n\nTail</blockquote>", "<blockquote><p>Intro</p><p>Middle</p><p>Tail</p></blockquote>"},
		{"indented list", "<ol start='0'>\n  <li>One <strong>bold</strong> and <i>italic</i>.\n    <ul>\n<li>Two</li>\n</ul>\n  </li>\n</ol>", "<ol start=\"0\"><li>One <strong>bold</strong> and <em>italic</em>.\n<ul><li>Two</li></ul></li></ol>"},
		{"two item paragraphs", "<ol><li>First\n\nSecond</li></ol>", "<ol><li>First\n<p>Second</p></li></ol>"},
		{"text after nested list", "<ul><li>Text<ul><li>Child</li></ul>Tail</li></ul>", "<ul><li>Text\n<ul><li>Child</li></ul><p>Tail</p></li></ul>"},
		{"break before nested list", "<ul><li>Label<br>\n<ul><li>Child</li></ul></li></ul>", "<ul><li>Label\n<ul><li>Child</li></ul></li></ul>"},
		{"heading id h2", `<h2 id="overview">Overview</h2>`, `<h2 id="overview">Overview</h2>`},
		{"heading id h3 with paragraph", `<h3 id="details">Details</h3><p>More info.</p>`, `<h3 id="details">Details</h3><p>More info.</p>`},
		{"heading id h4 digits and hyphens", `<h4 id="step-2-summary">Step 2</h4>`, `<h4 id="step-2-summary">Step 2</h4>`},
		{"heading id h5", `<h5 id="a">A</h5>`, `<h5 id="a">A</h5>`},
		{"heading id h6", `<h6 id="end-note">End</h6>`, `<h6 id="end-note">End</h6>`},
		{"heading id uppercase attr name", `<H3 ID="details">Details</H3>`, `<h3 id="details">Details</h3>`},
		{"heading id h1 hidden", `<h1 id="top">Top</h1>`, ""},
		{"paragraph id hidden", `<p id="details">Text</p>`, ""},
		{"heading id two words hidden", `<h3 id="Two Words">Details</h3>`, ""},
		{"heading id uppercase value hidden", `<h3 id="Details">Details</h3>`, ""},
		{"heading id uuid hidden", `<h3 id="10000000-0000-4000-8000-000000000001">Details</h3>`, ""},
		{"heading id with second attribute hidden", `<h3 id="details" class="lead">Details</h3>`, ""},
		{"heading duplicate id hidden", `<h3 id="a" id="b">Details</h3>`, ""},
		{"script hidden", `<p>Text</p><script>alert(1)</script>`, ""},
		{"custom field", `<p class="credit">Unreviewed</p>`, ""},
		// The desk's classic body writes images in this form; an article stores them as core.image
		// blocks, and a rich text field never accepts them.
		{"classic body image", `<p>Intro</p><figure><img data-version-id="10000000-0000-4000-8000-000000000001" alt="Seed packet"><figcaption>Spring</figcaption></figure>`, ""},
		{"decorative classic body image", `<figure><img data-version-id="10000000-0000-4000-8000-000000000001" alt="" role="presentation"></figure>`, ""},
		{"bare image", `<p>Intro <img src="/seed.jpg" alt="Seed"></p>`, ""},
		{"partial unknown", "<p>First</p><widget>Last</widget>", ""},
		{"conflicting superscript", `<p>Existing</p><p><sup><strong><sub>conflict</sub></strong></sup></p>`, ""},
		{"conflicting subscript", `<p><sub><a href="/guide"><sup>conflict</sup></a></sub></p>`, ""},
		{"repeated nested baseline", `<p><sup><em><sup>double shift</sup></em></sup></p>`, ""},
		{"adjacent baselines", `<p><sup>up</sup><sub>down</sub></p>`, `<p><sup>up</sup><sub>down</sub></p>`},
		{"baseline end spacing", "<p><sub>2</SUB \n\t><sup>3</SUP ></p>", "<p><sub>2</sub><sup>3</sup></p>"},
		{"subscript end attribute", `<p>H<sub>2</sub class="shift">O</p>`, ""},
		{"superscript end solidus", `<p>x<sup>2</sup/></p>`, ""},
		{"baseline attributes", `<p>x<sup class="note">2</sup></p>`, ""},
		{"static shortcode", "<p>[gallery ids='1']</p>", ""},
		{"source comment", "<p>Hello</p><!-- note -->", ""},
		{"incomplete", "<p>First</p><abc", ""},
		{"unexpected nesting", "<p><b>x</p></b>", ""},
		{"invalid destination", `<a href="//outside.test">outside</a>`, ""},
		{"extra attribute", `<a href="/post" title="tooltip">title</a>`, ""},
		{"unsupported target leaves field inert", `<p>Kept as source only.</p><a href="/post" target="popup">Read</a>`, ""},
		{"unsupported relationship", `<a href="/post" target="_blank" rel="opener">Read</a>`, ""},
		{"missing destination", `<a target="_blank" rel="noopener">Read</a>`, ""},
		{"duplicate href", `<a href="/post" HREF="/other">Read</a>`, ""},
		{"duplicate target", `<a href="/post" target="" TARGET="_blank">Read</a>`, ""},
		{"duplicate rel", `<a href="/post" rel="nofollow" REL="noopener">Read</a>`, ""},
		{"empty", "", ""},
		{"oversized", strings.Repeat("é", 1048577), ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(renderRichHTML(tt.source)); got != tt.want {
				t.Fatalf("rendered %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRenderFieldThemeHelper(t *testing.T) {
	const entry = `{{renderField (index .Content.Fields "rich")}}|{{renderField (index .Content.Fields "plain")}}|{{renderField (index .Content.Fields "missing")}}|{{renderField (index .Content.Fields "empty")}}|{{renderField (index .Content.Fields "price")}}`
	theme, err := LoadEntries(map[string]string{"single.html": entry}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	err = theme.Render(&buf, Page{Fields: article.ThemeFields{
		"rich":  {Kind: "text", State: "scalar", Value: "<p>H<sub>2</sub>O and x<sup>2</sup></p>", RichText: true},
		"plain": {Kind: "text", State: "scalar", Value: "<p>Plain</p>"},
		"empty": {Kind: "text", State: "null", RichText: true},
		"price": {Kind: "price", State: "scalar", Value: article.ThemePrice{Amount: "1.250", Currency: "EUR"}},
	}})
	if err != nil || strings.TrimSpace(buf.String()) != "<p>H<sub>2</sub>O and x<sup>2</sup></p>|&lt;p&gt;Plain&lt;/p&gt;|||1.250 EUR" {
		t.Fatalf("rendered %q: %v", buf.String(), err)
	}
}

func BenchmarkRenderRichField(b *testing.B) {
	const paragraph = `<p>An editorial <strong>note</strong> with a <a href="/guide">guide</a> and a line<br>break.</p>`
	const scientific = `<p>Measured CO<sub>2</sub> per m<sup>3</sup>. See <a href="#note"><sup>1</sup></a> for the method.</p>`
	const structured = "<h2>Route</h2>\n<blockquote>First <em>quote</em>.\n\nSecond.</blockquote>\n<ol start=\"9\">\n<li>One\n<ul><li>Two</li></ul>\n</li></ol>\n"
	for _, tc := range []struct {
		name, fragment string
		count          int
	}{{"article", paragraph, 16}, {"long_article", paragraph, 1000}, {"structured", structured, 1000}, {"scientific", scientific, 1000}} {
		b.Run(tc.name, func(b *testing.B) {
			source := strings.Repeat(tc.fragment, tc.count)
			field := &article.ThemeField{Kind: "text", State: "scalar", RichText: true, Value: source}
			b.SetBytes(int64(len(source)))
			b.ReportAllocs()
			for b.Loop() {
				if renderField(field) == "" {
					b.Fatal("missing rendered field")
				}
			}
		})
	}
}
