package importer

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/content"
)

func BenchmarkClassicReviewFragmentLimit(b *testing.B) {
	// A single WXR text token can contain many more blank-line-separated
	// paragraphs than the desk can ever offer in one conversion.
	raw, _, _, err := convertBody(uuid.New(), sourceItem{Body: "<p>Introduction</p>" + strings.Repeat("x\n\n", 250_000)}, nil, nil, nil)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if got := PreviewClassicBody(raw); got.Held != "native_limits" {
			b.Fatalf("large Classic source returned hold %q", got.Held)
		}
	}
}

func TestClassicFragmentLimit(t *testing.T) {
	for _, paragraph := range []string{"x\n\n", "<p>x</p>"} {
		for _, n := range []int{MaxClassicReviewBlocks - 1, MaxClassicReviewBlocks, MaxClassicReviewBlocks + 1} {
			fragments, held, _ := splitClassicFragments(strings.Repeat(paragraph, n), MaxClassicReviewBlocks)
			if n <= MaxClassicReviewBlocks {
				if held != "" || len(fragments) != n {
					t.Fatalf("%d paragraphs: got %d fragments, hold %q", n, len(fragments), held)
				}
			} else if held != "native_limits" || len(fragments) != 0 {
				t.Fatalf("overflow returned %d fragments, hold %q", len(fragments), held)
			}
		}
	}
	// All paragraphs share a single article block, with two nodes per paragraph.
	const paragraphs = MaxClassicReviewBlocks + 1
	quote := "<blockquote>" + strings.Repeat("<p>x</p>", paragraphs) + "</blockquote>"
	if _, nodes, held, _ := wordpressMarkup.quote(quote, 2*paragraphs); held != "" || nodes != 2*paragraphs {
		t.Fatalf("valid quote has %d nodes, hold %q", nodes, held)
	}
	if _, _, held, _ := wordpressMarkup.quote(quote, 2*paragraphs-1); held != "native_limits" {
		t.Fatalf("over-budget quote returned hold %q", held)
	}
}

func TestClassicReviewIssues(t *testing.T) {
	tests := []struct {
		name, source, held string
		issue              *ClassicReviewIssue
	}{
		{"mixed line endings", "First\r\n\nSecond\r<p> third <IFRAME></iframe></p>", "unsupported_elements", &ClassicReviewIssue{Line: 4, Tag: "iframe"}},
		{"later nested element", "<p>First paragraph</p>\rSecond\r\n\r\n<p><strong>Third\r<span></span>\r</strong></p>", "unsupported_elements", &ClassicReviewIssue{Line: 5, Tag: "span"}},
		{"link attribute", "<p>First</p>\r\n<p>Second\r\n<A href=/read ONCLICK=private-attribute-value>link</a></p>", "unsupported_attributes", &ClassicReviewIssue{Line: 3, Tag: "a", Attribute: "onclick"}},
		{"invalid link target", "<p>First</p>\r\n<p>Second\r\n<A href=/read TARGET=private-attribute-value>link</a></p>", "unsupported_attributes", &ClassicReviewIssue{Line: 3, Tag: "a", Attribute: "target"}},
		{"duplicate link destination", "<p>First</p>\r\n<p>Second\r\n<A href='/a' HREF=private-attribute-value>link</a></p>", "unsupported_attributes", &ClassicReviewIssue{Line: 3, Tag: "a", Attribute: "href"}},
		{"duplicate link target", "<p>First</p>\r\n<p><a href=/a target = '_blank' TARGET=private-attribute-value>link</a></p>", "unsupported_attributes", &ClassicReviewIssue{Line: 2, Tag: "a", Attribute: "target"}},
		{"duplicate relationship in nested list", "<p>Intro</p>\r<ul>\r\n<li>Parent<ol>\n<li><a href='/a?x=>1' rel='me' REL=private-attribute-value>Child</a></li>\r</ol></li>\r</ul>", "unsupported_attributes", &ClassicReviewIssue{Line: 4, Tag: "a", Attribute: "rel"}},
		{"paragraph attribute", "First\n\n\t<P class=private-attribute-value>Second\n line</p>", "unsupported_attributes", &ClassicReviewIssue{Line: 3, Tag: "p", Attribute: "class"}},
		{"unsupported quote paragraph attribute", "<p>First</p>\r<blockquote\r\n>\r<p class=private-attribute-value>Second</p>\r</blockquote>", "unsupported_attributes", &ClassicReviewIssue{Line: 4, Tag: "p", Attribute: "class"}},
		{"nested anchor in a later quote paragraph", "<p>Intro</p>\r<blockquote>\r\n<p>First</p>\r<p><a href=/a>\r\n<strong><A href=/b>Second</a></strong></a></p>\r</blockquote>", "unsupported_inline_markup", &ClassicReviewIssue{Line: 5, Tag: "a"}},
		{"nested anchor after implicit paragraph", "First\r\rSecond\r<a href=/a>Link\r<A href=/b>Nested</a></a>", "unsupported_inline_markup", &ClassicReviewIssue{Line: 5, Tag: "a"}},
		{"list item attribute", "<p>Intro</p>\r<ul>\r\n<li>Parent<ol>\n<li class=private-attribute-value>Child</li>\r</ol></li>\r</ul>", "unsupported_list", &ClassicReviewIssue{Line: 4, Tag: "li", Attribute: "class"}},
		{"list start attribute", "<p>Intro</p>\r<ol start=private-attribute-value>\r\n<li>Child</li></ol>", "unsupported_list", &ClassicReviewIssue{Line: 2, Tag: "ol", Attribute: "start"}},
		{"attributed superscript", "<p>Intro</p>\r\n<p>Next\r<SUP class=private-attribute-value>1</sup></p>", "unsupported_attributes", &ClassicReviewIssue{Line: 3, Tag: "sup", Attribute: "class"}},
		{"attributed subscript closing tag", "<p>Intro</p>\n<p>H<sub>2\n</sub class=private-attribute-value>O</p>", "unsupported_attributes", &ClassicReviewIssue{Line: 3, Tag: "sub", Attribute: "class"}},
		{"mixed baseline shifts", "<p>Intro</p>\r<blockquote>\r<p><sup>Shift\r<em><sub>Again</sub></em></sup></p></blockquote>", "unsupported_inline_markup", &ClassicReviewIssue{Line: 4, Tag: "sub"}},
		{"compound baseline shifts in list", "<p>Intro</p>\n<ul><li><sup>Shift\n<sup>Again</sup></sup></li></ul>", "unsupported_list", &ClassicReviewIssue{Line: 3, Tag: "sup"}},
		{"unmatched start", "<p>First</p>\r<A href=/a>Unclosed link\r\n", "unsupported_structure", &ClassicReviewIssue{Line: 2, Tag: "a"}},
		{"incomplete start", "<p>First\r\n<EM", "unsupported_structure", &ClassicReviewIssue{Line: 2, Tag: "em"}},
		{"mismatched end", "<p>First</p>\n<p><strong>Second\n</EM></p>", "unsupported_structure", &ClassicReviewIssue{Line: 3, Tag: "em"}},
		{"oversize attribute name", "<p><b data-" + strings.Repeat("z", 65) + "=private-attribute-value>Bold</b></p>", "unsupported_attributes", &ClassicReviewIssue{Line: 1, Tag: "b"}},
		{"unsafe tag name", "<p><test?private-attribute-value>Text</test?private-attribute-value></p>", "unsupported_elements", nil},
		{"comments have no safe name", "<p>First</p>\r<!-- private-attribute-value -->", "unsupported_elements", nil},
		{"image mapping has no issue", "<p>First</p>\r<img src=/image.jpg>", "image_mapping_required", nil},
		{"shortcode has no issue", "<p>[gallery id=private-attribute-value]</p>", "shortcodes", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body, err := json.Marshal(map[string]any{
				"format": "pressprout.blocks", "version": 1,
				"blocks": []nativeBlock{{ID: uuid.New(), Type: "wordpress.source", Version: 1, Attrs: sourceItem{Body: tc.source}}},
			})
			if err != nil {
				t.Fatal(err)
			}
			got := PreviewClassicBody(body)
			if got.Held != tc.held || len(got.Body) != 0 || got.Blocks != 0 {
				t.Fatalf("review did not preserve hold: %+v", got)
			}
			if (got.Issue == nil) != (tc.issue == nil) || tc.issue != nil && *got.Issue != *tc.issue {
				t.Fatalf("issue = %+v, want %+v", got.Issue, tc.issue)
			}
			wire, err := json.Marshal(got)
			if err != nil || bytes.Contains(wire, []byte("private-attribute-value")) {
				t.Fatalf("unexpected diagnostic encoding: %q, %v", wire, err)
			}
		})
	}
}

func TestClassicReview(t *testing.T) {
	id := uuid.New()
	item := sourceItem{ID: "123", Body: "First <strong>sentence</strong>.\nnext line\n\nSecond &amp; final.\n<h2>A <strong>marked heading</strong><br><a href=\"/heading\">More</a></h2><p>A <a href=\"/path\">link</a>.</p><ol start=\"3\"><li>Three<ul><li>Nested</li></ul></li></ol>"}
	original, _, _, err := convertBody(id, item, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	review := PreviewClassicBody(original)
	if review.Held != "" || review.Blocks != 5 {
		t.Fatalf("unexpected conversion: %s, blocks: %d", review.Held, review.Blocks)
	}
	if repeated := PreviewClassicBody(original); !bytes.Equal(repeated.Body, review.Body) {
		t.Fatal("classic block identities changed on repeat preview")
	}
	readBlocks := func(raw []byte) []json.RawMessage {
		t.Helper()
		var doc struct{ Blocks []json.RawMessage }
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		return doc.Blocks
	}
	before, after := readBlocks(original), readBlocks(review.Body)
	if len(before) != 1 || !bytes.Equal(before[0], after[len(after)-1]) {
		t.Fatal("conversion changed opaque WordPress source")
	}
	blocks, native, err := content.ParseBlocks(review.Body)
	if err != nil || !native || len(blocks) != 5 {
		t.Fatalf("native parsing failed: %v", err)
	}
	if blocks[0].Type != "rich-text" || blocks[1].Text != "Second & final." ||
		blocks[2].Type != "heading" || blocks[2].Level != 2 || blocks[4].List == nil {
		t.Fatalf("wrong converted block types")
	}
	if len(blocks[2].Paragraphs) != 1 {
		t.Fatal("classic heading lost its document")
	}
	runs := blocks[2].Paragraphs[0].Runs
	if len(runs) != 4 || !runs[1].Bold || !runs[2].Break || runs[3].Href != "/heading" {
		t.Fatal("classic heading lost its formatting")
	}
	if review := PreviewClassicBody(review.Body); review.Held != "source_only_required" || len(review.Body) != 0 {
		t.Fatal("conversion would overwrite native work")
	}
	for _, input := range []string{
		"<p>Safe</p><script>alert(1)</script>",
		"<p>Safe</p><strong onclick=\"alert(1)\">unsafe</strong>",
		"<p>Safe</p><a href=\"javascript:alert(1)\">unsafe</a>",
		"<h3>A <span>unsupported heading</span></h3><p>Safe</p>",
		"<p>Safe</p>[gallery id=1]",
		"<!-- wp:html --><p>WordPress block</p><!-- /wp:html -->",
		"<p>Safe</p><p>Incomplete",
	} {
		raw, _, _, err := convertBody(id, sourceItem{Body: input}, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if held := PreviewClassicBody(raw); held.Held == "" || len(held.Body) != 0 {
			t.Fatal("unsupported source may have been partially converted")
		}
	}
}

func TestClassicReviewWXRCorpus(t *testing.T) {
	path := os.Getenv("PRESSPROUT_TEST_CLASSIC_WXR_ZIP")
	if path == "" {
		t.Skip("no offline WXR corpus supplied")
	}
	archive, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal("could not open offline WXR corpus")
	}
	defer archive.Close()
	files, records, candidates, heldByImporter, ready, blocks := 0, 0, 0, 0, 0, 0
	imageReady, images, imageBlocks := 0, 0, 0
	scriptImported, scriptReady, scriptImageReady := 0, 0, 0
	headingImported, headingReady, headingImageReady, headingGutenberg := 0, 0, 0, 0
	countRichHeadings := func(body json.RawMessage) int {
		return bytes.Count(body, []byte(`"type":"core.heading","version":2`))
	}
	countScripts := func(body json.RawMessage) (superscript, subscript int) {
		return bytes.Count(body, []byte(`"type":"superscript"`)), bytes.Count(body, []byte(`"type":"subscript"`))
	}
	reasons := make(map[string]int)
	for _, file := range archive.File {
		if !strings.HasSuffix(strings.ToLower(file.Name), ".xml") {
			continue
		}
		stream, err := file.Open()
		if err != nil {
			t.Fatal("could not open an offline WXR entry")
		}
		files++
		inventory := newInventory()
		err = walkWXR(stream, &inventory, func(id int64, item sourceItem) error {
			records++
			if strings.TrimSpace(item.Body) == "" {
				return nil
			}
			if len(markBlocks(item.Body)) != 0 {
				if strings.Contains(item.Body, "wp:heading") || strings.Contains(item.Body, "wp:core/heading") {
					article, _, _, err := convertBody(uuid.NewSHA1(uuid.NameSpaceOID, []byte(item.ID)), item, nil, nil, nil)
					if err != nil {
						return err
					}
					count := countRichHeadings(article)
					if count > 0 {
						if _, _, err := content.ParseBlocks(article); err != nil {
							t.Fatal("Gutenberg heading conversion produced invalid native blocks")
						}
						headingGutenberg += count
					}
				}
				return nil
			}
			candidates++
			original, native, _, err := convertBody(uuid.NewSHA1(uuid.NameSpaceOID, []byte(item.ID)), item, nil, nil, nil)
			if err != nil {
				return err
			}
			if native != 0 {
				headingImported += countRichHeadings(original)
				if super, sub := countScripts(original); super+sub != 0 {
					scriptImported++
				}
				return nil
			}
			heldByImporter++
			result := PreviewClassicBody(original)
			switch result.Held {
			case "":
				ready++
				headingReady += countRichHeadings(result.Body)
				blocks += result.Blocks
				if super, sub := countScripts(result.Body); super+sub != 0 {
					scriptReady++
					if scriptReady <= 2 {
						t.Logf("New Classic example %d: source-only at import, %d native blocks in review, %d superscript and %d subscript marks",
							scriptReady, result.Blocks, super, sub)
					}
				}
			case "image_mapping_required":
				resolved := verifyWXRClassicImageReview(t, original, result)
				headingImageReady += countRichHeadings(resolved.Body)
				imageBlocks += resolved.Blocks
				imageReady++
				images += len(result.Images)
				if super, sub := countScripts(resolved.Body); super+sub != 0 {
					scriptImageReady++
				}
			default:
				reasons[result.Held]++
			}
			return nil
		})
		closeErr := stream.Close()
		if err != nil || closeErr != nil {
			t.Fatalf("offline WXR scan failed in file %d", files)
		}
	}
	if files == 0 || records == 0 {
		t.Fatal("offline WXR scan found no records")
	}
	t.Logf("Classic corpus: %d XML files, %d records, %d non-empty marker-free bodies; %d source-only under existing import, %d convertible without image mapping (%d blocks), %d convertible with image mapping (%d images, %d blocks), %d held %v",
		files, records, candidates, heldByImporter, ready, blocks, imageReady, images, imageBlocks, heldByImporter-ready-imageReady, reasons)
	t.Logf("Script mark conversions: %d during initial import, %d from Classic review without images, %d after image mapping. Previously source-only cohort: %d bodies, %d now convertible without image mapping, %d with image mapping, %d held",
		scriptImported, scriptReady, scriptImageReady, heldByImporter+scriptImported, ready+scriptImported, imageReady, heldByImporter-ready-imageReady)
	t.Logf("Rich heading blocks: %d in Gutenberg import, %d in marker-free import, %d in Classic review without images, %d after image mapping",
		headingGutenberg, headingImported, headingReady, headingImageReady)
}

func verifyWXRClassicImageReview(t *testing.T, original json.RawMessage, review ClassicReview) ClassicReview {
	t.Helper()
	if len(review.Body) != 0 || len(review.Images) == 0 {
		t.Fatal("image review did not hold for mappings")
	}
	mappings := make(map[uuid.UUID]uuid.UUID, len(review.Images))
	for _, image := range review.Images {
		if image.ID == uuid.Nil || image.Filename == "" || strings.ContainsAny(image.Filename, "/\\?#:") {
			t.Fatal("image review emitted an invalid placement descriptor")
		}
		mappings[image.ID] = uuid.NewSHA1(image.ID, []byte("offline-destination"))
	}
	resolved := PreviewClassicBodyWithImages(original, mappings)
	native, recognized, err := content.ParseBlocks(resolved.Body)
	if resolved.Held != "" || err != nil || !recognized || len(native) != resolved.Blocks {
		t.Fatal("fully mapped image review did not produce a valid native body")
	}
	placements := 0
	for _, block := range native {
		if block.Type != "image" {
			continue
		}
		if placements >= len(review.Images) {
			t.Fatal("mapped body rendered an unexpected image")
		}
		image := review.Images[placements]
		if block.ImageVersionID != mappings[image.ID] || block.Alt != image.Alt || block.Caption != image.Caption ||
			block.Decorative != (!image.AltMissing && image.Alt == "") {
			t.Fatal("mapped body changed image order or content")
		}
		placements++
	}
	if len(mappings) != len(review.Images) || placements != len(review.Images) {
		t.Fatal("image placements were duplicated or lost")
	}
	var before, after struct{ Blocks []json.RawMessage }
	if json.Unmarshal(original, &before) != nil || json.Unmarshal(resolved.Body, &after) != nil ||
		len(before.Blocks) != 1 || len(after.Blocks) != resolved.Blocks+1 ||
		!bytes.Equal(before.Blocks[0], after.Blocks[len(after.Blocks)-1]) {
		t.Fatal("mapped body changed the preserved WordPress source")
	}
	return resolved
}

func TestClassicReviewImageMappings(t *testing.T) {
	source := `Before
<p class="aligncenter"><img src="https://old.invalid/photos/photo%20one.png?secret=1" srcset="https://other.invalid/variant.png 2x" alt="Portrait &amp; frame" class="alignnone size-full wp-image-7" width="500" height="300" /></p>
<h2>Between</h2>
<figure class="wp-block-image size-large"><img src="/uploads/photo%20one.png" alt=""><figcaption class="wp-element-caption">A &amp; B</figcaption></figure>
<img src="//old.invalid/photos/last.png">
After`
	original, _, _, err := convertBody(uuid.New(), sourceItem{Body: source}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	review := PreviewClassicBody(original)
	if review.Held != "image_mapping_required" || len(review.Images) != 3 || len(review.Body) != 0 {
		t.Fatalf("unexpected image review: %+v", review)
	}
	first, second, third := review.Images[0], review.Images[1], review.Images[2]
	if first.ID == second.ID || first.Filename != "photo one.png" || second.Filename != first.Filename ||
		first.Alt != "Portrait & frame" || second.Caption != "A & B" || second.AltMissing || !third.AltMissing {
		t.Fatalf("unexpected placements: %+v", review.Images)
	}
	expected, err := json.Marshal(review)
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := json.Marshal(PreviewClassicBody(original))
	if err != nil || !bytes.Equal(expected, repeated) {
		t.Fatal("image placement IDs changed on repeat preview")
	}
	if bytes.Contains(expected, []byte("invalid")) || bytes.Contains(expected, []byte("secret")) {
		t.Fatal("review exposed source URLs")
	}
	versions := map[uuid.UUID]uuid.UUID{first.ID: uuid.New()}
	partial := PreviewClassicBodyWithImages(original, versions)
	if partial.Held != "image_mapping_required" || len(partial.Images) != 3 || len(partial.Body) != 0 {
		t.Fatal("incomplete mapping exposed a partial conversion")
	}
	extra := uuid.New()
	versions[extra] = uuid.New()
	if invalid := PreviewClassicBodyWithImages(original, versions); invalid.Held != "invalid_image_mapping" {
		t.Fatal("extra placement was accepted")
	}
	delete(versions, extra)
	versions[second.ID] = uuid.Nil
	if invalid := PreviewClassicBodyWithImages(original, versions); invalid.Held != "invalid_image_mapping" {
		t.Fatal("nil version was accepted")
	}
	versions[second.ID], versions[third.ID] = uuid.New(), uuid.New()
	resolved := PreviewClassicBodyWithImages(original, versions)
	if resolved.Held != "" || resolved.Blocks != 6 {
		t.Fatalf("unexpected mapped preview: %q, %d blocks", resolved.Held, resolved.Blocks)
	}
	blocks, native, err := content.ParseBlocks(resolved.Body)
	if err != nil || !native || len(blocks) != 6 || blocks[0].Text != "Before" ||
		blocks[1].ImageVersionID != versions[first.ID] || blocks[1].Alt != first.Alt ||
		blocks[2].Text != "Between" || blocks[3].ImageVersionID != versions[second.ID] ||
		!blocks[3].Decorative || blocks[3].Caption != second.Caption ||
		blocks[4].ImageVersionID != versions[third.ID] || blocks[4].Decorative || blocks[5].Text != "After" {
		t.Fatalf("unexpected native blocks: %v, %+v", err, blocks)
	}
}

func TestClassicReviewStandaloneImageLine(t *testing.T) {
	const source = "Before <em>image</em>\n<img src=\"one.png\" alt=\"One\">\n<img src=\"two.png\" alt=\"Two\">\nAfter"
	original, _, _, err := convertBody(uuid.New(), sourceItem{Body: source}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	review := PreviewClassicBody(original)
	if review.Held != "image_mapping_required" || len(review.Images) != 2 {
		t.Fatalf("unexpected image review: %+v", review)
	}
	resolved := PreviewClassicBodyWithImages(original, map[uuid.UUID]uuid.UUID{
		review.Images[0].ID: uuid.New(),
		review.Images[1].ID: uuid.New(),
	})
	if resolved.Held != "" || resolved.Blocks != 4 {
		t.Fatalf("unexpected mapped preview: %q, %d blocks", resolved.Held, resolved.Blocks)
	}
}

func TestClassicReviewCenteredImageBetweenProse(t *testing.T) {
	const source = `Before <em>image</em><img class="wp-image-42 aligncenter" src="one.png" alt="One">After <strong>image</strong>`
	original, _, _, err := convertBody(uuid.New(), sourceItem{Body: source}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	review := PreviewClassicBody(original)
	if review.Held != "image_mapping_required" || len(review.Images) != 1 {
		t.Fatalf("unexpected image review: %+v", review)
	}
	resolved := PreviewClassicBodyWithImages(original, map[uuid.UUID]uuid.UUID{review.Images[0].ID: uuid.New()})
	blocks, native, err := content.ParseBlocks(resolved.Body)
	if err != nil || !native || len(blocks) != 3 || blocks[0].Type != "rich-text" ||
		blocks[1].Type != "image" || blocks[2].Type != "rich-text" {
		t.Fatalf("unexpected native blocks for centered image: %v, %+v", err, blocks)
	}
}

func TestClassicReviewImageAfterBlockquote(t *testing.T) {
	const source = `<blockquote><p>First <em>quoted</em> paragraph.</p><p>Second paragraph.</p></blockquote><img class="aligncenter" src="one.png">After`
	original, _, _, err := convertBody(uuid.New(), sourceItem{Body: source}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	review := PreviewClassicBody(original)
	if review.Held != "image_mapping_required" || len(review.Images) != 1 {
		t.Fatalf("unexpected image review: %+v", review)
	}
	resolved := PreviewClassicBodyWithImages(original, map[uuid.UUID]uuid.UUID{review.Images[0].ID: uuid.New()})
	var document struct {
		Blocks []struct {
			Type  string
			Attrs struct {
				Blockquote bool
				Document   richNode
			}
		}
	}
	if err := json.Unmarshal(resolved.Body, &document); err != nil || len(document.Blocks) != 4 {
		t.Fatalf("unexpected quote review: %v, %s", err, resolved.Held)
	}
	quote := document.Blocks[0].Attrs
	if !quote.Blockquote || len(quote.Document.Content) != 2 || len(quote.Document.Content[0].Content) != 3 ||
		len(quote.Document.Content[0].Content[1].Marks) != 1 ||
		quote.Document.Content[0].Content[1].Marks[0].Type != "italic" || document.Blocks[1].Type != "core.image" {
		t.Fatalf("quote formatting or image order changed: %+v", document.Blocks)
	}
}

func TestClassicReviewUnsupportedImages(t *testing.T) {
	for _, input := range []string{
		`<p>Before <img src="/photo.png"> after</p>`,
		`<img src="/photo.png"> adjacent prose`,
		`<a href="/linked"><img src="/photo.png"></a>`,
		`<figure><img src="/photo.png"><figcaption><em>Marked</em></figcaption></figure>`,
		`<img src="/photo.png" onclick="evil()">`,
		`<img src="/photo.png"><p>Unrelated <iframe src="/frame"></iframe></p>`,
		`<img src="/photo.png" alt="` + strings.Repeat("é", content.MaxImageAltBytes/2+1) + `">`,
		strings.Repeat(`<p><img src="/photo.png"></p>`, MaxClassicReviewBlocks+1),
	} {
		raw, _, _, err := convertBody(uuid.New(), sourceItem{Body: input}, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		review := PreviewClassicBody(raw)
		if review.Held == "" || review.Held == "image_mapping_required" || len(review.Images) != 0 || len(review.Body) != 0 {
			t.Fatalf("unsupported image source exposed a partial review: %+v", review)
		}
	}
}
