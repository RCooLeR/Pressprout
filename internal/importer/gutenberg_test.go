package importer

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
)

func TestGutenbergFixtureImportAndResave(t *testing.T) {
	wxr, err := os.ReadFile("../../testdata/wordpress/gutenberg.xml")
	if err != nil {
		t.Fatal(err)
	}
	var source string
	if err := walkWXR(bytes.NewReader(wxr), nil, func(_ int64, item sourceItem) error {
		source = item.Body
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	_, _, mapping := fixture(t)
	target := newFakeTarget(mapping)
	report, err := Apply(t.Context(), target, bytes.NewReader(wxr), nil, mapping, Options{SiteID: uuid.New(), ActorID: uuid.New()})
	if err != nil || report.Outcomes["created"] != 1 || report.Inventory.Blocks["converted_native"] != 2 ||
		report.Inventory.Blocks["list"] != 2 || report.Inventory.Blocks["paragraph"] != 4 || report.Inventory.Unsupported["inert_body_fragments"] != 8 {
		t.Fatalf("unexpected Gutenberg fixture result: %+v (%v)", report, err)
	}
	article := target.items[201].Draft.Body
	var doc struct {
		Format  string `json:"format"`
		Version int    `json:"version"`
		Blocks  []struct {
			ID      uuid.UUID       `json:"id"`
			Type    string          `json:"type"`
			Version int             `json:"version"`
			Attrs   json.RawMessage `json:"attrs"`
		} `json:"blocks"`
	}
	if err := json.Unmarshal(article, &doc); err != nil || len(doc.Blocks) != 3 || doc.Blocks[0].Type != "core.heading" ||
		doc.Blocks[1].Type != "core.rich-text" || doc.Blocks[2].Type != "wordpress.source" {
		t.Fatalf("unexpected native shape: %+v (%v)", doc, err)
	}
	var sourceAttrs struct {
		HTML string `json:"source_html"`
	}
	if err := json.Unmarshal(doc.Blocks[2].Attrs, &sourceAttrs); err != nil || sourceAttrs.HTML != source {
		t.Fatal("import did not preserve the original decoded post content")
	}
	// Change the heading and a marked run as the native visual editor does.
	// Re-serializing edits must leave the original WordPress block intact.
	originalID := doc.Blocks[1].ID
	originalSource := append([]byte(nil), doc.Blocks[2].Attrs...)
	doc.Blocks[0].Attrs = json.RawMessage(`{"level":3,"text":"Edited heading"}`)
	var attrs map[string]richNode
	if err := json.Unmarshal(doc.Blocks[1].Attrs, &attrs); err != nil {
		t.Fatal(err)
	}
	for i := range attrs["document"].Content[0].Content {
		run := &attrs["document"].Content[0].Content[i]
		if run.Text == "marked" {
			run.Text = "edited"
		}
	}
	doc.Blocks[1].Attrs, err = json.Marshal(attrs)
	if err != nil {
		t.Fatal(err)
	}
	edited, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	prepared, native, err := content.ParseBlocks(edited)
	if err != nil || !native || len(prepared) != 2 || prepared[1].ID != originalID.String() || !bytes.Contains(edited, originalSource) {
		t.Fatalf("native edit changed identity or lost the source: %+v (%v)", prepared, err)
	}
	renderer, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	var html bytes.Buffer
	if err := renderer.Render(&html, rendering.Page{Body: edited}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`>Edited heading</h3>`, `<strong>edited</strong>`, `<em>emphasis</em>`,
		`<a href="https://library.invalid/?a=1&amp;b=2" target="_blank" rel="noreferrer noopener">a link</a>`, `<code>inline code</code>`, `<s>deletion</s>`, `<br>break`} {
		if !strings.Contains(html.String(), want) {
			t.Errorf("rendered native edit lacks %q", want)
		}
	}
	for _, untrusted := range []string{"Ordered list item", "Unordered list item", "Nested inside group", "Nested inside unknown", "legacy_widget",
		"Raw HTML text", "Unsafe link text", "Fake marker in raw script", "javascript:", `<script>`} {
		if strings.Contains(html.String(), untrusted) {
			t.Errorf("rendered an inert WordPress feature %q", untrusted)
		}
	}
}

func TestGutenbergRichParagraphRejectsAmbiguousMarkup(t *testing.T) {
	for _, fragment := range []string{
		`<p><a href="javascript:alert(1)" href="/safe">Duplicate destination</a></p>`, `<p><a href="//other.invalid">Protocol relative</a></p>`,
		`<p><a href="/safe" HREF="/other">Duplicate safe destination</a></p>`,
		`<p><a href=/a target=_blank TARGET=_self>Duplicate target</a></p>`,
		`<p><a href=/a rel=me title="not an attribute > rel=duplicate" REL=attachment>Duplicate relation</a></p>`,
		`<p><a href="/outer"><a href="/inner">Invalid link nesting</a></a></p>`, `<p><svg><title>Not text</title></svg></p>`,
		`<p>&#91;legacy&#93;</p>`, `<p><strong>Unclosed</p>`, `<p>Plain &#91;legacy<strong>_widget</strong> id="3"&#93;</p>`,
		`<p><sup>Outer<em><sub>conflict</sub></em></sup></p>`, `<p><sub><sub>double shift</sub></sub></p>`,
		`<p><sup class="note">Attributed superscript</sup></p>`, `<p><sub>Invalid closing tag</sub class="note"></p>`,
		`<p>Unclosed <sup>mark</p>`, `<p>Invalid <sub/></p>`,
	} {
		if _, _, _, ok := convertStaticBlock("paragraph", fragment); ok {
			t.Errorf("converted unsupported markup %q", fragment)
		}
	}
	const safe = `<p><a title="quoted > href=/not-a-link" href=/safe target = "_blank" rel=me>Safe link</a></p>`
	_, attrs, _, ok := convertStaticBlock("paragraph", safe)
	if !ok {
		t.Fatal("previously allowed presentation attributes prevented conversion")
	}
	link := attrs.(map[string]richNode)["document"].Content[0].Content[0].Marks[0].Attrs
	if len(link) != 3 || link["href"] != "/safe" || link["target"] != "_blank" || link["rel"] != "me" {
		t.Fatalf("unexpected native link: %+v", link)
	}
}

func TestGutenbergRichHeadingsPreserveExistingBlockIDs(t *testing.T) {
	const formatted = `<!-- wp:heading {"level":4} --><h4 class="wp-block-heading">A <strong>marked heading</strong><br><a href="/more"><em>More</em></a></h4><!-- /wp:heading -->`
	const held = `<!-- wp:heading --><h2><a href="//other.invalid">Unsafe heading</a></h2><!-- /wp:heading -->`
	const existing = `<!-- wp:heading --><h2>Plain heading</h2><!-- /wp:heading --><!-- wp:paragraph --><p>Existing paragraph</p><!-- /wp:paragraph -->`
	namespace := uuid.New()
	before, _, _ := convertBlocks(namespace, existing, nil, nil)
	source := held + formatted + existing + formatted
	after, _, inert := convertBlocks(namespace, source, nil, nil)
	if len(after) != 4 || inert != 1 || after[0].Version != 2 || after[1].Version != 1 || after[3].Version != 2 ||
		after[1].ID != before[0].ID || after[2].ID != before[1].ID || after[0].ID == after[3].ID {
		t.Fatalf("heading import changed existing IDs, order or counts: %d blocks, %d inert", len(after), inert)
	}
	raw, _, _, err := convertBody(namespace, sourceItem{Body: source}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	replayed, _, _, err := convertBody(namespace, sourceItem{Body: source}, nil, nil, nil)
	if err != nil || !bytes.Equal(raw, replayed) {
		t.Fatal("heading occurrences changed on replay")
	}
	blocks, native, err := content.ParseBlocks(raw)
	if err != nil || !native || len(blocks) != 4 || blocks[0].Level != 4 || len(blocks[0].Paragraphs) != 1 {
		t.Fatalf("rich heading did not reach published blocks: %v", err)
	}
	runs := blocks[0].Paragraphs[0].Runs
	if len(runs) != 4 || !runs[1].Bold || !runs[2].Break || !runs[3].Italic || runs[3].Href != "/more" {
		t.Fatal("Gutenberg heading lost its formatting")
	}
	const paragraph = `<!-- wp:paragraph --><p>Existing paragraph</p><!-- /wp:paragraph -->`
	full := strings.Repeat(paragraph, content.MaxBlocks)
	atLimit, _, _ := convertBlocks(namespace, full, nil, nil)
	withHeading, _, inert := convertBlocks(namespace, formatted+full, nil, nil)
	if len(atLimit) != content.MaxBlocks || len(withHeading) != len(atLimit) || inert != 1 ||
		withHeading[0].ID != atLimit[0].ID || withHeading[content.MaxBlocks-1].ID != atLimit[content.MaxBlocks-1].ID {
		t.Fatal("the new heading displaced a previously supported block at the limit")
	}
}

func TestGutenbergRichHeadingReimportsFromSourceOnly(t *testing.T) {
	wxr, err := os.ReadFile("../../testdata/wordpress/gutenberg.xml")
	if err != nil {
		t.Fatal(err)
	}
	const source = `<!-- wp:heading --><h2>A <em>formatted heading</em></h2><!-- /wp:heading -->`
	start, end := bytes.Index(wxr, []byte("<![CDATA[")), bytes.Index(wxr, []byte("]]>"))
	if start == -1 || end <= start {
		t.Fatal("fixture lacks a content section")
	}
	wxr = bytes.Replace(wxr, wxr[start:end], []byte("<![CDATA["+source), 1)
	_, _, mapping := fixture(t)
	target := newFakeTarget(mapping)
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New()}
	apply := func(wantErr error) Report {
		t.Helper()
		report, err := Apply(t.Context(), target, bytes.NewReader(wxr), nil, mapping, opts)
		if err != wantErr {
			t.Fatalf("import error = %v, want %v", err, wantErr)
		}
		return report
	}
	if result := apply(nil); result.Outcomes["created"] != 1 {
		t.Fatalf("could not initialize import: %v", result.Outcomes)
	}
	const externalID = 201
	prior := target.items[externalID]
	var body struct {
		Format  string            `json:"format"`
		Version int               `json:"version"`
		Blocks  []json.RawMessage `json:"blocks"`
	}
	if err := json.Unmarshal(prior.Draft.Body, &body); err != nil || len(body.Blocks) != 2 {
		t.Fatalf("expected the native heading and retained source: %v", err)
	}
	body.Blocks = body.Blocks[1:]
	prior.Draft.Body, err = json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	prior.Fingerprint, err = importFingerprint(prior.Draft, false)
	if err != nil {
		t.Fatal(err)
	}
	target.items[externalID] = prior
	target.edited = externalID
	if result := apply(ErrUnreconciled); result.Outcomes["conflict"] != 1 ||
		!bytes.Equal(target.items[externalID].Draft.Body, prior.Draft.Body) {
		t.Fatal("reimport overwrote a locally edited target")
	}
	target.edited = 0
	if result := apply(nil); result.Outcomes["updated"] != 1 ||
		target.items[externalID].Fingerprint == prior.Fingerprint ||
		!bytes.Contains(target.items[externalID].Draft.Body, body.Blocks[0]) {
		t.Fatal("reimport did not update the untouched checkpoint while preserving source")
	}
	if result := apply(nil); result.Outcomes["unchanged"] != 1 {
		t.Fatal("replay of the upgraded checkpoint was not idempotent")
	}
}

func TestGutenbergRichHeadingHoldsUnrepresentableAttributes(t *testing.T) {
	const standard = `<h3>A <strong>formatted</strong> heading</h3>`
	const olderSiblings = `<!-- wp:heading {"anchor":"plain"} --><h2 id="plain">Plain heading</h2><!-- /wp:heading --><!-- wp:paragraph --><p><a href="/file" download>Older paragraph</a></p><!-- /wp:paragraph -->`
	for _, tc := range []struct {
		name, marker, fragment string
	}{
		{"anchor in marker", `{"anchor":"preserve-me"}`, standard},
		{"mismatched level", `{"level":4}`, standard},
		{"duplicate marker level", `{"level":3,"level":3}`, standard},
		{"malformed marker", `{broken}`, standard},
		{"root anchor", "", `<h3 id="preserve-me">A <strong>formatted</strong> heading</h3>`},
		{"root language and direction", "", `<h3 lang="ar" dir="rtl"><strong>Heading</strong></h3>`},
		{"inline anchor", "", `<h3><strong id="target">Heading</strong></h3>`},
		{"inline hidden state", "", `<h3><em hidden>Heading</em></h3>`},
		{"link behavior", "", `<h3><a href="/file" download hreflang="en">Heading</a></h3>`},
		{"break behavior", "", `<h3>Text<br onclick="handler()">heading</h3>`},
		{"malformed closing tag", "", `<h3><strong>Heading</strong></h3 lang="en">`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := "<!-- wp:heading " + tc.marker + " -->" + tc.fragment + "<!-- /wp:heading -->" + olderSiblings
			raw, native, inert, err := convertBody(uuid.New(), sourceItem{Body: source}, nil, nil, nil)
			if err != nil || native != 2 || inert != 1 {
				t.Fatalf("expected only older siblings in native output, got %d native, %d inert: %v", native, inert, err)
			}
			var retained struct {
				Blocks []struct{ Attrs json.RawMessage }
			}
			if err := json.Unmarshal(raw, &retained); err != nil || len(retained.Blocks) != 3 {
				t.Fatalf("missing source block: %v", err)
			}
			var item sourceItem
			if err := json.Unmarshal(retained.Blocks[2].Attrs, &item); err != nil || item.Body != source {
				t.Fatal("the unrepresentable markup did not survive in the source")
			}
		})
	}
	const presentation = `<!-- wp:heading {"level":3,"textAlign":"center","style":{"typography":{"fontSize":"24px"}}} --><h3 class="wp-block-heading" style="font-size:24px"><strong class="accent">Heading</strong></h3><!-- /wp:heading -->`
	if blocks, _, inert := convertBlocks(uuid.New(), presentation, nil, nil); len(blocks) != 1 || blocks[0].Version != 2 || inert != 0 {
		t.Fatal("presentation attributes prevented rich heading conversion")
	}
}

func TestGutenbergDuplicateLinkAttributesRemainInert(t *testing.T) {
	const source = `<!-- wp:paragraph --><p><a href=/a HREF=/b>Held link</a></p><!-- /wp:paragraph -->
<!-- wp:paragraph --><p>Safe sibling</p><!-- /wp:paragraph -->`
	raw, count, inert, err := convertBody(uuid.New(), sourceItem{Body: source}, nil, nil, nil)
	if err != nil || count != 1 || inert != 1 {
		t.Fatalf("expected one native sibling and one inert fragment; native=%d inert=%d, %v", count, inert, err)
	}
	var doc struct {
		Blocks []struct {
			Type  string `json:"type"`
			Attrs struct {
				Source string `json:"source_html"`
			} `json:"attrs"`
		} `json:"blocks"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Blocks) != 2 ||
		doc.Blocks[0].Type != "core.paragraph" || doc.Blocks[1].Type != "wordpress.source" ||
		doc.Blocks[1].Attrs.Source != source {
		t.Fatalf("original Gutenberg source was not retained beside its native sibling: %s (%v)", raw, err)
	}
}

func TestClassicReviewLinkOptionsInParagraphAndList(t *testing.T) {
	const source = "<p>See <a target = \"_BLANK\" href='/guide' rel=\"UGC nofollow ugc\">the <b>guide</b></a>.</p>\n" +
		"<ul><li><a href=/guide target=\"_self\" rel=\"sponsored\">Sponsor</a></li></ul>"
	original, _, _, err := convertBody(uuid.New(), sourceItem{Body: source}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	review := PreviewClassicBody(original)
	if review.Held != "" || review.Blocks != 2 || !bytes.Contains(review.Body, []byte(`"rel":"ugc nofollow"`)) {
		t.Fatalf("expected two native blocks with authored relationships, hold=%q, count=%d", review.Held, review.Blocks)
	}
	renderer, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	var page bytes.Buffer
	if err := renderer.Render(&page, rendering.Page{Body: review.Body}); err != nil {
		t.Fatal(err)
	}
	for _, anchor := range []string{
		`<a href="/guide" target="_blank" rel="ugc nofollow noopener">the <strong>guide</strong></a>`,
		`<a href="/guide" target="_self" rel="sponsored">Sponsor</a>`,
	} {
		if !strings.Contains(page.String(), anchor) {
			t.Errorf("public page lacks a complete link: %s", anchor)
		}
	}
}
