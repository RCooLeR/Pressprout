package importer

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func acfReviewFixture(t *testing.T, metadata []metaEntry) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"format": "pressprout.blocks", "version": 1, "excerpt": "Fixture excerpt",
		"seo": map[string]any{"description": "Fixture description"},
		"blocks": []nativeBlock{
			{ID: uuid.New(), Type: "core.paragraph", Version: 1, Attrs: map[string]string{"text": "Existing paragraph"}},
			{ID: uuid.New(), Type: "fixture.opaque", Version: 1, Attrs: json.RawMessage(`{"large":9007199254740993}`)},
			{ID: uuid.New(), Type: "wordpress.source", Version: 1, Attrs: sourceItem{Body: "Retained source", Meta: metadata}},
			{ID: uuid.New(), Type: "core.paragraph", Version: 1, Attrs: map[string]string{"text": "Later paragraph"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestPreviewACFBodyPreservesSourceAndOrder(t *testing.T) {
	fields := []ACFBodySelection{
		{MetaKey: "rows_1_prose", FieldKey: "field_demo"},
		{MetaKey: "rows_0_prose", FieldKey: "field_demo"},
	}
	body := acfReviewFixture(t, []metaEntry{
		{Key: "rows_0_prose", Value: `<h4 class="text-primary">Heading</h4><p class="fs-2 text-secondary">Read <a href="/en/fixture"><em>the guide</em></a>.</p>`},
		{Key: "_rows_0_prose", Value: "field_demo"},
		{Key: "rows_1_prose", Value: `Introductory text<ul class="fs-5"><li>First item</li><li><strong>Second</strong> item</li></ul>`},
		{Key: "_rows_1_prose", Value: "field_demo"},
		{Key: "secret_field", Value: "<p>Unselected data</p>"},
		{Key: "_secret_field", Value: "field_secret"},
	})
	first, second := PreviewACFBody(body, fields), PreviewACFBody(body, fields)
	if first.Held != "" || first.Blocks != 4 || len(first.Body) == 0 || !bytes.Equal(first.Body, second.Body) {
		t.Fatalf("conversion failed or changed across previews: held=%s blocks=%d", first.Held, first.Blocks)
	}
	var original, proposed struct {
		Excerpt    string
		SEO        json.RawMessage
		Blocks     []json.RawMessage
		ListBlocks []uuid.UUID `json:"list_blocks"`
	}
	if err := json.Unmarshal(body, &original); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(first.Body, &proposed); err != nil {
		t.Fatal(err)
	}
	if len(proposed.Blocks) != 8 || len(proposed.ListBlocks) != 1 || original.Excerpt != proposed.Excerpt ||
		!equalACFBodyBlock(original.SEO, proposed.SEO) ||
		!equalACFBodyBlock(original.Blocks[0], proposed.Blocks[0]) ||
		!bytes.Contains(proposed.Blocks[1], []byte("9007199254740993")) ||
		!equalACFBodyBlock(original.Blocks[2], proposed.Blocks[6]) ||
		!equalACFBodyBlock(original.Blocks[3], proposed.Blocks[7]) {
		t.Fatal("existing block positions, metadata or list activation changed")
	}
	rendered := content.PublicBlocks(first.Body)
	if len(rendered) != 6 || !strings.Contains(rendered[1].Text, "Introductory text") ||
		!strings.Contains(rendered[2].Text, "Second item") || rendered[3].Text != "Heading" ||
		!strings.Contains(rendered[4].Text, "the guide") {
		t.Fatalf("public proposal lost selected prose or order: %d blocks", len(rendered))
	}
	if replay := PreviewACFBody(first.Body, fields); replay.Held != "already_present" || len(replay.Body) != 0 {
		t.Fatalf("saved conversion replay = %s", replay.Held)
	}
	edited := bytes.Replace(first.Body, []byte("Introductory text"), []byte("Locally edited"), 1)
	if replay := PreviewACFBody(edited, fields); replay.Held != "conversion_conflict" || replay.Selection != 1 || len(replay.Body) != 0 {
		t.Fatalf("edited generated ID replay = %s at %d", replay.Held, replay.Selection)
	}
}

func TestPreviewACFBodyHoldsAllSelections(t *testing.T) {
	const sensitive = "PrivateFixtureSecret"
	baseMeta := []metaEntry{{Key: "intro", Value: "Visible fixture introduction"}, {Key: "_intro", Value: "field_intro"}}
	for _, test := range []struct {
		name, value, reference, hold string
		extra                        []metaEntry
	}{
		{"missing reference", "Published fixture", "", "missing_meta", nil},
		{"mismatched reference", "Published fixture", "field_other", "field_reference_mismatch", nil},
		{"duplicate reference", "Published fixture", "field_body", "ambiguous_meta", []metaEntry{{Key: "_body", Value: "field_body"}}},
		{"empty", " \r\n", "field_body", "empty_source", nil},
		{"json object", `{"token":"PrivateFixtureSecret"}`, "field_body", "unsupported_value", nil},
		{"php serialized", `a:1:{i:0;s:20:"PrivateFixtureSecret";}`, "field_body", "unsupported_value", nil},
		{"bare URL", "https://example.invalid/private", "field_body", "unsupported_value", nil},
		{"unsupported custom tag", "<PrivateFixtureSecret>unsupported</PrivateFixtureSecret>", "field_body", "unsupported_elements", nil},
		{"unknown attribute", `<p PrivateFixtureSecret="opaque">Fixture</p>`, "field_body", "unsupported_attributes", nil},
		{"hidden class", `<p class="fs-5 d-none">PrivateFixtureSecret</p>`, "field_body", "unsupported_attributes", nil},
		{"unknown class", `<p class="fs-2 PrivateFixtureSecret">Fixture</p>`, "field_body", "unsupported_attributes", nil},
		{"inline style", `<p class="fs-5" style="display:none">PrivateFixtureSecret</p>`, "field_body", "unsupported_attributes", nil},
		{"malformed tail", `<p class="fs-5">Fixture</p><strong`, "field_body", "unsupported_structure", nil},
		{"inline image", `<img src="https://example.test/image.jpg" alt="fixture">`, "field_body", "media_not_supported", nil},
		{"shortcode", "[PrivateFixtureSecret]", "field_body", "shortcodes", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			meta := append(append([]metaEntry(nil), baseMeta...), metaEntry{Key: "body", Value: test.value})
			if test.reference != "" {
				meta = append(meta, metaEntry{Key: "_body", Value: test.reference})
			}
			body := acfReviewFixture(t, append(meta, test.extra...))
			result := PreviewACFBody(body, []ACFBodySelection{{"intro", "field_intro"}, {"body", "field_body"}})
			raw, err := json.Marshal(result)
			if err != nil || result.Held != test.hold || result.Selection != 2 || len(result.Body) != 0 ||
				strings.Contains(strings.ToLower(string(raw)), strings.ToLower(sensitive)) {
				t.Fatalf("unsafe or incorrect hold: held=%s selection=%d issue=%+v", result.Held, result.Selection, result.Issue)
			}
		})
	}
	body := acfReviewFixture(t, baseMeta)
	for _, test := range []struct {
		fields []ACFBodySelection
		hold   string
	}{
		{nil, "invalid_selection"},
		{make([]ACFBodySelection, 33), "invalid_selection"},
		{[]ACFBodySelection{{"_intro", "field_intro"}}, "invalid_selection"},
		{[]ACFBodySelection{{"intro", "field_intro"}, {"intro", "field_other"}}, "duplicate_selection"},
	} {
		if got := PreviewACFBody(body, test.fields); got.Held != test.hold || len(got.Body) != 0 {
			t.Fatalf("selection validation returned %s, want %s", got.Held, test.hold)
		}
	}
}

func TestPreviewACFBodySchemaOnlyResolvesAnAbsentReference(t *testing.T) {
	fields := []ACFBodySelection{{MetaKey: "rows_0_prose", FieldKey: "field_prose"}}
	groups := []ACFGroup{{Key: "group_fixture", Fields: []ACFField{{Key: "field_rows", Name: "rows", Type: "repeater",
		SubFields: []ACFField{{Key: "field_prose", Name: "prose", Type: "wysiwyg"}}}}}}
	meta := []metaEntry{{Key: "rows", Value: "1"}, {Key: "rows_0_prose", Value: "<p>Selected fixture prose</p>"}}
	body := acfReviewFixture(t, meta)
	if got := PreviewACFBody(body, fields); got.Held != "missing_meta" || got.Selection != 1 {
		t.Fatalf("ordinary review of unreferenced metadata = %+v", got)
	}
	if got := PreviewACFBodyWithSchema(body, fields, groups); got.Held != "" || got.Blocks != 1 {
		t.Fatalf("registry-backed review held %s, rendered %d blocks", got.Held, got.Blocks)
	}
	wrong := acfReviewFixture(t, append(meta, metaEntry{Key: "_rows_0_prose", Value: "field_other"}))
	if got := PreviewACFBodyWithSchema(wrong, fields, groups); got.Held != "field_reference_mismatch" || got.Selection != 1 {
		t.Fatalf("schema overrode a retained reference: %+v", got)
	}
	ambiguous := acfReviewFixture(t, append(meta, metaEntry{Key: "_rows_0_prose", Value: "field_prose"},
		metaEntry{Key: "_rows_0_prose", Value: "field_prose"}))
	if got := PreviewACFBodyWithSchema(ambiguous, fields, groups); got.Held != "ambiguous_meta" || got.Selection != 1 {
		t.Fatalf("schema accepted ambiguous retained references: %+v", got)
	}
}

func TestPreviewACFBodyDocumentGuards(t *testing.T) {
	fields := []ACFBodySelection{{MetaKey: "intro", FieldKey: "field_intro"}}
	makeBody := func(value string) json.RawMessage {
		return acfReviewFixture(t, []metaEntry{{Key: "intro", Value: value}, {Key: "_intro", Value: "field_intro"}})
	}
	for _, test := range []struct {
		body json.RawMessage
		hold string
	}{
		{makeBody(strings.Repeat("x", storage.MaxJSONBytes)), "native_limits"},
		{makeBody(strings.Repeat("<p>Fixture</p>", MaxClassicReviewBlocks+1)), "native_limits"},
		{bytes.Replace(makeBody("Fixture"), []byte(`"format":`), []byte(`"unknown_fixture_envelope":true,"format":`), 1), "source_block_required"},
		{bytes.Replace(makeBody("Fixture"), []byte("fixture.opaque"), []byte("wordpress.source"), 1), "source_block_required"},
	} {
		if result := PreviewACFBody(test.body, fields); result.Held != test.hold || len(result.Body) != 0 {
			t.Fatalf("unguarded proposal for %s: held=%s", test.hold, result.Held)
		}
	}
	// A historically opaque core image is retained unchanged under the same
	// invariant required by ordinary draft saves.
	opaque := bytes.Replace(makeBody("Fixture"), []byte("fixture.opaque"), []byte("core.image"), 1)
	if result := PreviewACFBody(opaque, fields); result.Held != "" || !bytes.Contains(result.Body, []byte("9007199254740993")) {
		t.Fatalf("retained image could not coexist with new prose: %s", result.Held)
	}
}

func TestPreviewACFBodyWholeHeadingEmphasis(t *testing.T) {
	fields := []ACFBodySelection{{MetaKey: "intro", FieldKey: "field_intro"}}
	review := func(markup string) ACFBodyReview {
		return PreviewACFBody(acfReviewFixture(t, []metaEntry{
			{Key: "intro", Value: markup}, {Key: "_intro", Value: "field_intro"},
		}), fields)
	}
	complete := review(`<h2><strong>First heading</strong></h2>
		<h4 class="text-primary"> <STRONG>Second &amp; heading</STRONG> </h4>
		<h6><b>Third heading</b></h6>
		<p>Still <strong>bold</strong> prose</p><ul><li><b>Bold list item</b></li></ul>`)
	if complete.Held != "" || complete.PlainHeadings != 3 || complete.Blocks != 5 {
		t.Fatalf("whole headings held=%s headings=%d blocks=%d", complete.Held, complete.PlainHeadings, complete.Blocks)
	}
	blocks := content.PublicBlocks(complete.Body)
	if len(blocks) != 7 || blocks[1].Level != 2 || blocks[2].Level != 4 || blocks[3].Level != 6 ||
		strings.TrimSpace(blocks[2].Text) != "Second & heading" ||
		bytes.Count(complete.Body, []byte(`"type":"bold"`)) != 2 {
		t.Fatal("whole heading normalization altered levels, text or paragraph/list emphasis")
	}
	for _, markup := range []string{
		`<h4>Partial <strong>emphasis</strong></h4>`,
		`<h4><b>Partial emphasis</b> remains</h4>`,
		`<h4><strong>Nested <em>formatting</em></strong></h4>`,
		`<h4><a href="/guide">Linked</a><br> heading</h4>`,
	} {
		got := review(markup)
		native := content.PublicBlocks(got.Body)
		if got.Held != "" || got.PlainHeadings != 0 || got.Blocks != 1 ||
			len(native) != 3 || native[1].Level != 4 || len(native[1].Paragraphs) != 1 {
			t.Fatalf("rich heading did not reach the selected prose proposal: %+v", got)
		}
		if repeated := PreviewACFBody(got.Body, fields); repeated.Held != "already_present" {
			t.Fatalf("rich heading could not be recognized on replay: %s", repeated.Held)
		}
	}
	for _, markup := range []string{
		`<h4><strong class="opaque">Attributed heading</strong></h4>`,
		`<h4 onclick="opaque"><b>Attributed heading</b></h4>`,
		`<h4><strong>Wrong closing tag</b></h4>`,
		`<h4><strong>Incomplete heading</strong></h4`,
	} {
		if got := review(markup); got.Held == "" || got.PlainHeadings != 0 || len(got.Body) != 0 {
			t.Fatalf("unsupported heading received a proposal: held=%s headings=%d", got.Held, got.PlainHeadings)
		}
	}
}
