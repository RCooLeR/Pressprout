package importer

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

var htmlTestNamespace = uuid.MustParse("019ac000-0000-7000-8000-0000000000aa")

func convertHTMLForTest(t *testing.T, source string, images ...HTMLImage) (HTMLConversion, []content.Block) {
	t.Helper()
	conversion, err := convertHTMLFragment(htmlTestNamespace, source, images)
	if err != nil {
		t.Fatal(err)
	}
	blocks, native, err := content.ParseBlocks(conversion.Body)
	if err != nil || !native {
		t.Fatalf("converted body is not a native document: %v", err)
	}
	if conversion.Blocks != len(blocks) {
		t.Fatalf("reported %d blocks, document has %d", conversion.Blocks, len(blocks))
	}
	return conversion, blocks
}

func runsText(runs []content.Run) string {
	var text strings.Builder
	for _, run := range runs {
		if run.Break {
			text.WriteString("\n")
		}
		text.WriteString(run.Text)
	}
	return text.String()
}

func blockTypes(blocks []content.Block) []string {
	types := make([]string, len(blocks))
	for index, block := range blocks {
		types[index] = block.Type
	}
	return types
}

func TestConvertHTMLFragmentArticle(t *testing.T) {
	cover := uuid.MustParse("019ac000-0000-7000-8000-000000000078")
	const source = `<article>
  <h1>Water at home</h1>
  <p class="lead">A short lead.</p>
  <figure><img src="images/cover.png" alt="A glass of water" width="1200"><figcaption>Fresh <em>water</em></figcaption></figure>
  <h2 id="intro">Why it matters</h2>
  <p>Read <a href="https://example.org/guide" target="_blank" rel="noopener">the guide</a> or
     <a href="/en/notes">our notes</a> on H<sub>2</sub>O, x<sup>2</sup>, <strong>bold</strong>,
     <em>italic</em> and <code>code</code>.<br>
     A second line.</p>
  <ul>
    <li>One</li>
    <li>Two <b>bold</b>
      <ol start="3" class="steps"><li>Three</li></ol>
    </li>
  </ul>
  <blockquote cite="https://example.org"><p>A quoted line.</p><footer>Someone</footer></blockquote>
  <table><thead><tr><th>A</th></tr></thead><tbody><tr><td>1</td></tr></tbody></table>
  <p>See [sic] and <span>this</span> text.</p>
</article>`
	conversion, blocks := convertHTMLForTest(t, source, HTMLImage{Src: "images/cover.png", VersionID: cover})
	want := []string{"paragraph", "image", "heading", "rich-text", "list", "rich-text", "paragraph"}
	if got := blockTypes(blocks); !slices.Equal(got, want) {
		t.Fatalf("blocks %v, want %v", got, want)
	}
	if blocks[0].Text != "A short lead." {
		t.Fatalf("lead %q", blocks[0].Text)
	}
	if image := blocks[1]; image.ImageVersionID != cover || image.Alt != "A glass of water" || image.Caption != "Fresh water" || image.Decorative {
		t.Fatalf("image %+v", image)
	}
	if heading := blocks[2]; heading.Text != "Why it matters" || heading.Level != 2 || heading.Settings.Anchor != "intro" {
		t.Fatalf("heading %+v", heading)
	}
	runs := blocks[3].Paragraphs[0].Runs
	if got := runsText(runs); got != "Read the guide or our notes on H2O, x2, bold, italic and code.\nA second line." {
		t.Fatalf("paragraph text %q", got)
	}
	marked := func(text string, check func(content.Run) bool) bool {
		return slices.ContainsFunc(runs, func(run content.Run) bool { return run.Text == text && check(run) })
	}
	if !marked("the guide", func(run content.Run) bool {
		return run.Href == "https://example.org/guide" && run.Target == "_blank" && run.Rel == "noopener"
	}) || !marked("our notes", func(run content.Run) bool { return run.Href == "/en/notes" }) ||
		!marked("2", func(run content.Run) bool { return run.Subscript }) || !marked("2", func(run content.Run) bool { return run.Superscript }) ||
		!marked("bold", func(run content.Run) bool { return run.Bold }) || !marked("italic", func(run content.Run) bool { return run.Italic }) ||
		!marked("code", func(run content.Run) bool { return run.Code }) {
		t.Fatalf("inline marks %+v", runs)
	}
	list := blocks[4].List
	if list == nil || list.Ordered || len(list.Items) != 2 || runsText(list.Items[0].Runs) != "One" ||
		runsText(list.Items[1].Runs) != "Two bold" || list.Items[1].List == nil || !list.Items[1].List.Ordered ||
		list.Items[1].List.Start == nil || *list.Items[1].List.Start != 3 || runsText(list.Items[1].List.Items[0].Runs) != "Three" {
		t.Fatalf("list %+v", list)
	}
	if quote := blocks[5]; !quote.Blockquote || len(quote.Paragraphs) != 2 || runsText(quote.Paragraphs[1].Runs) != "Someone" {
		t.Fatalf("quote %+v", quote)
	}
	if blocks[6].Text != "See [sic] and this text." {
		t.Fatalf("closing paragraph %q", blocks[6].Text)
	}
	if len(conversion.Images) != 1 || conversion.Images[0] != (HTMLConvertedImage{Line: 4, Src: "images/cover.png",
		Alt: "A glass of water", Caption: "Fresh water", VersionID: cover}) {
		t.Fatalf("images %+v", conversion.Images)
	}
	wantDrops := []HTMLDrop{
		{Line: 1, At: 0, Tag: "article", Reason: "unwrapped_element"},
		{Line: 2, At: 0, Tag: "h1", Reason: "unsupported_element"},
		{Line: 3, At: 0, Tag: "p", Attribute: "class", Reason: "unsupported_attribute"},
		{Line: 4, At: 1, Tag: "img", Attribute: "width", Reason: "unsupported_attribute"},
		{Line: 4, At: 1, Tag: "em", Reason: "unwrapped_element"},
		{Line: 10, At: 4, Tag: "ol", Attribute: "class", Reason: "unsupported_attribute"},
		{Line: 16, At: 5, Tag: "blockquote", Attribute: "cite", Reason: "unsupported_attribute"},
		{Line: 16, At: 5, Tag: "footer", Reason: "unwrapped_element"},
		{Line: 17, At: 6, Tag: "table", Reason: "unsupported_element"},
		{Line: 18, At: 6, Tag: "span", Reason: "unwrapped_element"},
	}
	if !slices.Equal(conversion.Dropped, wantDrops) || conversion.DroppedTotal != len(wantDrops) {
		t.Fatalf("dropped %+v", conversion.Dropped)
	}
	again, _ := convertHTMLForTest(t, source, HTMLImage{Src: "images/cover.png", VersionID: cover})
	if string(again.Body) != string(conversion.Body) {
		t.Fatal("the same namespace and source produced another document")
	}
}

func TestConvertHTMLFragmentImages(t *testing.T) {
	version := uuid.MustParse("019ac000-0000-7000-8000-000000000079")
	const source = "<p><img src=\"a.png\" alt=\"\"></p>\n<img src=\"b.png\">\n<p>Text <img src=\"c.png\" alt=\"c\"> here</p>\n" +
		"<img src=\"data:image/png;base64,AA\" alt=\"inline\">\n<figure><img src=\"d.png\" alt=\"d\"><img src=\"e.png\" alt=\"e\"></figure>"
	conversion, blocks := convertHTMLForTest(t, source, HTMLImage{Src: "a.png", VersionID: version}, HTMLImage{Src: "e.png", VersionID: version})
	if got := blockTypes(blocks); !slices.Equal(got, []string{"image", "paragraph", "image"}) {
		t.Fatalf("blocks %v", got)
	}
	if !blocks[0].Decorative || blocks[0].Alt != "" || blocks[1].Text != "Text here" || blocks[2].Alt != "e" {
		t.Fatalf("blocks %+v", blocks)
	}
	wantImages := []HTMLConvertedImage{
		{Line: 1, Src: "a.png", VersionID: version},
		{Line: 2, Src: "b.png", AltMissing: true},
		{Line: 5, Src: "d.png", Alt: "d"},
		{Line: 5, Src: "e.png", Alt: "e", VersionID: version},
	}
	if !slices.Equal(conversion.Images, wantImages) {
		t.Fatalf("images %+v", conversion.Images)
	}
	wantDrops := []HTMLDrop{
		{Line: 2, At: 1, Tag: "img", Attribute: "src", Reason: "image_mapping_required"},
		{Line: 3, At: 1, Tag: "img", Reason: "unsupported_image"},
		{Line: 4, At: 2, Tag: "img", Reason: "unsupported_image"},
		{Line: 5, At: 2, Tag: "figure", Reason: "unwrapped_element"},
		{Line: 5, At: 2, Tag: "img", Attribute: "src", Reason: "image_mapping_required"},
	}
	if !slices.Equal(conversion.Dropped, wantDrops) {
		t.Fatalf("dropped %+v", conversion.Dropped)
	}
	// An image waiting for its mapping keeps its place: the IDs of the
	// later blocks do not change once it is mapped.
	mapped, _ := convertHTMLForTest(t, source, HTMLImage{Src: "a.png", VersionID: version},
		HTMLImage{Src: "b.png", VersionID: version}, HTMLImage{Src: "d.png", VersionID: version}, HTMLImage{Src: "e.png", VersionID: version})
	var first, second struct{ Blocks []struct{ ID uuid.UUID } }
	if json.Unmarshal(conversion.Body, &first) != nil || json.Unmarshal(mapped.Body, &second) != nil ||
		len(second.Blocks) != 5 || second.Blocks[2].ID != first.Blocks[1].ID || second.Blocks[4].ID != first.Blocks[2].ID {
		t.Fatal("mapping an image changed the IDs of other blocks")
	}
}

func TestConvertHTMLFragmentSanitizes(t *testing.T) {
	const source = `<p onclick="steal()">Go <a href="javascript:alert(1)">here</a>, <a href="http://example.org">there</a>,
<a href="https://example.org" target="frame" rel="opener">elsewhere</a> or <a name="top">nowhere</a>.</p>
<p>a<script>alert(1)</script>b &lt;script&gt;alert(2)&lt;/script&gt;<iframe src="https://example.org"></iframe></p>
<script>alert(3)</script><style>p{}</style><!-- note -->
<p><a href="https://example.org/a"><a href="https://example.org/b">nested</a></a> <sup>a<sub>b</sub></sup></p>`
	conversion, blocks := convertHTMLForTest(t, source)
	if got := blockTypes(blocks); !slices.Equal(got, []string{"rich-text", "paragraph", "rich-text"}) {
		t.Fatalf("blocks %v", got)
	}
	runs := blocks[0].Paragraphs[0].Runs
	if runsText(runs) != "Go here, there, elsewhere or nowhere." {
		t.Fatalf("text %q", runsText(runs))
	}
	for _, run := range runs {
		if (run.Href != "") != (run.Text == "elsewhere") || run.Text == "elsewhere" && (run.Target != "" || run.Rel != "") {
			t.Fatalf("unexpected link run %+v", run)
		}
	}
	if blocks[1].Text != "ab <script>alert(2)</script>" {
		t.Fatalf("escaped text %q", blocks[1].Text)
	}
	// The HTML parser closes a link before it opens another; one run carries
	// one baseline shift.
	nested := blocks[2].Paragraphs[0].Runs
	if len(nested) != 3 || nested[0].Text != "nested" || nested[0].Href != "https://example.org/b" ||
		nested[2].Text != "ab" || !nested[2].Superscript || nested[2].Subscript {
		t.Fatalf("nested marks %+v", nested)
	}
	if strings.Contains(string(conversion.Body), "alert(1)") || strings.Contains(string(conversion.Body), "steal") ||
		strings.Contains(string(conversion.Body), "javascript") {
		t.Fatal("active markup reached the document")
	}
	wantDrops := []HTMLDrop{
		{Line: 1, At: 0, Tag: "p", Attribute: "onclick", Reason: "unsupported_attribute"},
		{Line: 1, At: 0, Tag: "a", Attribute: "href", Reason: "unsupported_link"},
		{Line: 1, At: 0, Tag: "a", Attribute: "href", Reason: "unsupported_link"},
		{Line: 1, At: 0, Tag: "a", Attribute: "target", Reason: "unsupported_attribute"},
		{Line: 1, At: 0, Tag: "a", Attribute: "rel", Reason: "unsupported_attribute"},
		{Line: 1, At: 0, Tag: "a", Attribute: "name", Reason: "unsupported_attribute"},
		{Line: 1, At: 0, Tag: "a", Reason: "unwrapped_element"},
		{Line: 3, At: 1, Tag: "script", Reason: "unsupported_element"},
		{Line: 3, At: 1, Tag: "iframe", Reason: "unsupported_element"},
		{Line: 4, At: 2, Tag: "script", Reason: "unsupported_element"},
		{Line: 4, At: 2, Tag: "style", Reason: "unsupported_element"},
		{Line: 4, At: 2, Reason: "comment"},
		{Line: 5, At: 2, Tag: "sub", Reason: "unwrapped_element"},
	}
	if !slices.Equal(conversion.Dropped, wantDrops) {
		t.Fatalf("dropped %+v", conversion.Dropped)
	}
}

func TestConvertHTMLFragmentStructure(t *testing.T) {
	const source = "<div><p>one<p>two</div><p>three</p>\n" +
		"<ul><li>a<li>b <p>c</p></ul>\n" +
		"<dl><dt>Term</dt><dd>Meaning</dd></dl>\n" +
		"<p>\n   Spaced\n   <b> words </b>\n</p><p>&nbsp;</p><p> </p>\n" +
		"<h2 id=\"Upper\">Upper</h2><h3 id=\"same\">First</h3><h4 id=\"same\">Second</h4>\n" +
		"Loose <em>text</em>\n" +
		"<li>stray item</li></b>\n" +
		"<table><tr><td>never closed"
	conversion, blocks := convertHTMLForTest(t, source)
	want := []string{"paragraph", "paragraph", "paragraph", "list", "paragraph", "paragraph", "rich-text", "heading", "heading", "heading", "rich-text", "paragraph"}
	if got := blockTypes(blocks); !slices.Equal(got, want) {
		t.Fatalf("blocks %v, want %v", got, want)
	}
	if blocks[0].Text != "one" || blocks[1].Text != "two" || blocks[2].Text != "three" {
		t.Fatalf("implicitly closed paragraphs %q %q %q", blocks[0].Text, blocks[1].Text, blocks[2].Text)
	}
	if list := blocks[3].List; len(list.Items) != 2 || runsText(list.Items[1].Runs) != "b c" {
		t.Fatalf("list %+v", list)
	}
	if blocks[4].Text != "Term" || blocks[5].Text != "Meaning" {
		t.Fatal("definition list text was lost")
	}
	if runs := blocks[6].Paragraphs[0].Runs; len(runs) != 2 || runs[0].Text != "Spaced " || runs[1].Text != "words" || !runs[1].Bold {
		t.Fatalf("collapsed white space %+v", runs)
	}
	if blocks[7].Settings.Anchor != "" || blocks[8].Settings.Anchor != "same" || blocks[9].Settings.Anchor != "" {
		t.Fatal("anchors were not checked")
	}
	if runsText(blocks[10].Paragraphs[0].Runs) != "Loose text" || blocks[11].Text != "stray item" {
		t.Fatal("loose text was lost")
	}
	wantDrops := []HTMLDrop{
		{Line: 1, At: 0, Tag: "div", Reason: "unwrapped_element"},
		{Line: 2, At: 3, Tag: "p", Reason: "unwrapped_element"},
		{Line: 3, At: 4, Tag: "dl", Reason: "unwrapped_element"},
		{Line: 3, At: 4, Tag: "dt", Reason: "unwrapped_element"},
		{Line: 3, At: 5, Tag: "dd", Reason: "unwrapped_element"},
		{Line: 8, At: 7, Tag: "h2", Attribute: "id", Reason: "unsupported_attribute"},
		{Line: 8, At: 9, Tag: "h4", Attribute: "id", Reason: "unsupported_attribute"},
		{Line: 10, At: 11, Tag: "li", Reason: "unwrapped_element"},
		{Line: 10, At: 12, Tag: "b", Reason: "unsupported_structure"},
		{Line: 11, At: 12, Tag: "table", Reason: "unsupported_element"},
	}
	if !slices.Equal(conversion.Dropped, wantDrops) {
		t.Fatalf("dropped %+v", conversion.Dropped)
	}
}

func TestConvertHTMLFragmentLimits(t *testing.T) {
	conversion, blocks := convertHTMLForTest(t, strings.Repeat("<p>x</p>\n", maxHTMLFragmentBlocks+3))
	if len(blocks) != maxHTMLFragmentBlocks || conversion.DroppedTotal != 3 ||
		conversion.Dropped[0] != (HTMLDrop{Line: maxHTMLFragmentBlocks + 1, At: maxHTMLFragmentBlocks, Tag: "p", Reason: "native_limits"}) {
		t.Fatalf("%d blocks, drops %+v", len(blocks), conversion.Dropped)
	}
	items := "<ul>" + strings.Repeat("<li>x</li>", maxImportedListItems) + "</ul>"
	conversion, blocks = convertHTMLForTest(t, items+"\n<ul><li>one more</li></ul><p>after</p>")
	if got := blockTypes(blocks); !slices.Equal(got, []string{"list", "paragraph"}) ||
		!slices.Equal(conversion.Dropped, []HTMLDrop{{Line: 2, At: 1, Tag: "ul", Reason: "native_limits"}}) {
		t.Fatalf("blocks %v, drops %+v", got, conversion.Dropped)
	}
	// An element too large for any document is reported as over the limits.
	oversized := "<ul>" + strings.Repeat("<li>x", maxImportedListItems+1) + "</ul>\n<p>" +
		strings.Repeat("<b>x</b> ", maxHTMLFragmentNodes/2) + "</p>"
	if conversion, blocks := convertHTMLForTest(t, oversized); len(blocks) != 0 ||
		!slices.Equal(conversion.Dropped, []HTMLDrop{{Line: 1, At: 0, Tag: "ul", Reason: "native_limits"}, {Line: 2, At: 0, Tag: "p", Reason: "native_limits"}}) {
		t.Fatalf("oversized elements: %+v", conversion.Dropped)
	}
	conversion, _ = convertHTMLForTest(t, strings.Repeat("<span>x</span>", maxHTMLFragmentDrops+10))
	if len(conversion.Dropped) != maxHTMLFragmentDrops || conversion.DroppedTotal != maxHTMLFragmentDrops+10 {
		t.Fatalf("listed %d of %d drops", len(conversion.Dropped), conversion.DroppedTotal)
	}
	deep := strings.Repeat("<ul><li>x", maxImportedListDepth+2) + strings.Repeat("</li></ul>", maxImportedListDepth+2)
	if _, blocks := convertHTMLForTest(t, deep); len(blocks) != 1 || blocks[0].List == nil {
		t.Fatal("an over-deep list was not kept as a list")
	}
}

func TestConvertHTMLFragmentInput(t *testing.T) {
	version := uuid.New()
	for name, test := range map[string]struct {
		source string
		images []HTMLImage
	}{
		"too large":        {source: strings.Repeat("x", MaxHTMLFragmentBytes+1)},
		"not UTF-8":        {source: "<p>\xff</p>"},
		"duplicate source": {images: []HTMLImage{{Src: "a.png", VersionID: version}, {Src: "a.png", VersionID: version}}},
		"empty source":     {images: []HTMLImage{{VersionID: version}}},
		"long source":      {images: []HTMLImage{{Src: strings.Repeat("a", MaxHTMLImageSourceBytes+1), VersionID: version}}},
		"missing version":  {images: []HTMLImage{{Src: "a.png"}}},
		"too many mappings": {images: func() []HTMLImage {
			images := make([]HTMLImage, MaxHTMLFragmentImages+1)
			for index := range images {
				images[index] = HTMLImage{Src: uuid.NewString(), VersionID: version}
			}
			return images
		}()},
	} {
		if _, err := ConvertHTMLFragment(test.source, test.images); !errors.As(err, new(*HTMLFragmentInputError)) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	conversion, blocks := convertHTMLForTest(t, " \n ")
	if len(blocks) != 0 || len(conversion.Dropped) != 0 || string(conversion.Body) != `{"format":"pressprout.blocks","version":1,"blocks":[]}` {
		t.Fatalf("empty fragment: %s", conversion.Body)
	}
}

// Any UTF-8 fragment within the size limit converts to a valid native document.
func FuzzConvertHTMLFragment(f *testing.F) {
	for _, seed := range []string{
		"<p>a <b>b <i>c</b> d</i></p>", "<ul><li>a<ol><li>b</ol>c</ul>", "<blockquote>x<p>y</p><ul><li>z</ul></blockquote>",
		"<figure><figcaption><a href=/x>c</a></figcaption><img src=a.png alt=x></figure>", "<h2 id=a>x<h3 id=a>y",
		"<div><p>a</div></p><table><p>b</table>", "<p><sup><sub>x</sub></sup><a href=https://x.test><a>y</a></a>",
		"<svg><p>x</p></svg><math><mi>y</mi></math><template><p>z</p></template>", "<p>\x00\r\n&#0;&nbsp;</p>",
	} {
		f.Add(seed)
	}
	image := []HTMLImage{{Src: "a.png", VersionID: htmlTestNamespace}}
	f.Fuzz(func(t *testing.T, source string) {
		if !utf8.ValidString(source) || len(source) > MaxHTMLFragmentBytes {
			return
		}
		conversion, err := convertHTMLFragment(htmlTestNamespace, source, image)
		if err != nil {
			t.Fatalf("%q: %v", source, err)
		}
		if conversion.DroppedTotal < len(conversion.Dropped) {
			t.Fatal("the drop count is below the listed drops")
		}
	})
}

// The WordPress converters keep holding shortcodes; plain HTML keeps them as text.
func TestHTMLFragmentKeepsShortcodeText(t *testing.T) {
	const fragment = `<p>[gallery ids="1"]</p>`
	if _, _, _, ok := convertStaticBlock("", fragment); ok {
		t.Fatal("the WordPress converter accepted a shortcode")
	}
	if _, blocks := convertHTMLForTest(t, fragment); len(blocks) != 1 || blocks[0].Text != `[gallery ids="1"]` {
		t.Fatalf("plain HTML lost its text: %+v", blocks)
	}
}
