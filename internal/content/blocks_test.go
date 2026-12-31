package content

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

const blockID = "019ab080-0000-7000-8000-000000000001"

func TestNativeRichHeading(t *testing.T) {
	const paragraph = `{"type":"paragraph","content":[{"type":"text","text":"H"},{"type":"text","text":"2","marks":[{"type":"subscript"}]},{"type":"text","text":"O"},{"type":"hardBreak"},{"type":"text","text":"Next"}]}`
	const document = `{"type":"doc","content":[` + paragraph + `]}`
	const attrs = `{"level":4,"document":` + document + `}`
	body := func(version int, attrs string) json.RawMessage {
		return json.RawMessage(fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[{"id":"%s","type":"core.heading","version":%d,"attrs":%s}]}`, blockID, version, attrs))
	}
	raw := body(2, attrs)
	blocks, native, err := ParseBlocks(raw)
	if err != nil || !native || len(blocks) != 1 {
		t.Fatalf("parse heading = %v, %v, %v", blocks, native, err)
	}
	projected := PublicBlocks(raw)
	if len(projected) != 1 {
		t.Fatalf("public heading = %+v", projected)
	}
	for _, heading := range []Block{blocks[0], projected[0]} {
		if heading.ID != blockID || heading.Type != "heading" || heading.Level != 4 || heading.Text != "H2O\nNext" ||
			len(heading.Paragraphs) != 1 || len(heading.Paragraphs[0].Runs) != 5 || !heading.Paragraphs[0].Runs[1].Subscript {
			t.Fatalf("prepared heading = %+v", heading)
		}
	}
	search, _ := SearchText(raw)
	if got := slices.Collect(search); !slices.Equal(got, []string{"H2O\nNext"}) {
		t.Fatalf("search heading = %q", got)
	}
	if got := SyndicationText(raw, false); got != "H2O\nNext" {
		t.Fatalf("full feed heading = %q", got)
	}
	if got := SyndicationText(raw, true); got != "H2O Next" {
		t.Fatalf("feed excerpt heading = %q", got)
	}
	for _, tc := range []struct {
		name    string
		version int
		attrs   string
	}{
		{"legacy attributes in version 2", 2, `{"level":4,"text":"Heading"}`},
		{"rich attributes in version 1", 1, attrs},
		{"invalid heading level", 2, strings.Replace(attrs, `"level":4`, `"level":1`, 1)},
		{"no paragraph", 2, strings.Replace(attrs, paragraph, "", 1)},
		{"multiple paragraphs", 2, strings.Replace(attrs, paragraph, paragraph+","+paragraph, 1)},
		{"non-paragraph content", 2, strings.Replace(attrs, `"type":"paragraph"`, `"type":"heading"`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, native, err := ParseBlocks(body(tc.version, tc.attrs)); !native || err == nil {
				t.Fatalf("invalid heading accepted: native %v, error %v", native, err)
			}
		})
	}

	field := "block:" + blockID
	run := field + ":rich:0:1"
	if got, ok := SelectDraftText("", raw, []string{run}); !ok || len(got) != 1 || got[run] != "2" {
		t.Fatalf("selected heading run = %v, %v", got, ok)
	}
	for _, invalid := range []string{field, field + ":rich:0:3", field + ":rich:1:0"} {
		if _, ok := SelectDraftText("", raw, []string{invalid}); ok {
			t.Errorf("invalid heading field %s accepted", invalid)
		}
	}
}

func TestParseBlocks(t *testing.T) {
	for _, raw := range []string{`[]`, `null`, `{"custom":123}`, `{"version":1,"custom":"opaque"}`} {
		if _, versioned, err := ParseBlocks([]byte(raw)); versioned || err != nil {
			t.Fatalf("legacy body recognized as native: %s: %v", raw, err)
		}
	}
	// Historical reads still treat incomplete objects as non-native without error.
	if blocks := PublicBlocks([]byte(`{"version":1,"blocks":"opaque"}`)); len(blocks) != 0 {
		t.Fatalf("historical opaque object projected blocks: %+v", blocks)
	}
	unknown := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[
		{"id":"` + blockID + `","type":"module.widget","version":9,"attrs":{"opaque":1e19},"additional":"reserved"}
	]}`)
	original := string(unknown)
	if blocks, versioned, err := ParseBlocks(unknown); !versioned || err != nil || len(blocks) != 0 || string(unknown) != original {
		t.Fatalf("unexpected extension block handling: %v, %v, %v", blocks, versioned, err)
	}
	validBlock := `{"id":"` + blockID + `","type":"core.paragraph","version":1,"attrs":{"text":"Hello"}}`
	for _, tt := range []struct{ name, blocks string }{
		{"duplicate ID", validBlock + "," + validBlock},
		{"missing ID", `{"type":"core.paragraph","version":1,"attrs":{"text":"Hello"}}`},
		{"unsupported version", strings.Replace(validBlock, `"version":1`, `"version":2`, 1)},
		{"unknown paragraph attribute", strings.Replace(validBlock, `"text":"Hello"`, `"text":"Hello","html":"<b>"`, 1)},
		{"nontext paragraph", strings.Replace(validBlock, `"Hello"`, `false`, 1)},
		{"heading level", strings.NewReplacer("core.paragraph", "core.heading", `"text":"Hello"`, `"text":"Hello","level":1`).Replace(validBlock)},
		{"nested core block", strings.TrimSuffix(validBlock, "}") + `,"children":[` + validBlock + `]}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			raw := fmt.Sprintf(`{"format":"pressprout.blocks","version":1,"blocks":[%s]}`, tt.blocks)
			if blocks, versioned, err := ParseBlocks([]byte(raw)); !versioned || err == nil || len(blocks) != 0 {
				t.Fatalf("malformed core block accepted: %v, %v, %v", blocks, versioned, err)
			}
		})
	}
}

func TestRichTextLinks(t *testing.T) {
	for _, tt := range []struct {
		href string
		want bool
	}{
		{"https://example.com/word?q=a&b=c", true}, {"/en/article", true}, {"another#section", true}, {"#id", true},
		{"//example.com/word", false}, {"/%2fexample.com/", false}, {"http://example.com/", false},
		{"javascript:alert(1)", false}, {"java\nscript:alert(1)", false}, {"\\example.com", false},
		{"https:without-a-host", false}, {"https://a@example.com/", false},
	} {
		raw, err := json.Marshal(tt.href)
		if err != nil {
			t.Fatal(err)
		}
		node := []byte(fmt.Sprintf(`{"type":"text","text":"link","marks":[{"type":"link","attrs":{"href":%s}}]}`, raw))
		run, err := prepareRun(node)
		if (err == nil) != tt.want || (tt.want && run.Href != tt.href) {
			t.Errorf("link %q: got %q, %v", tt.href, run.Href, err)
		}
	}
}

func TestRichBaselineMarks(t *testing.T) {
	const emphasis = `{"type":"bold"},{"type":"italic"},{"type":"strike"},{"type":"code"},` +
		`{"type":"link","attrs":{"href":"/read","target":"_blank","rel":"me"}}`
	for _, mark := range []string{"superscript", "subscript"} {
		node := fmt.Appendf(nil, `{"type":"text","text":"Read","marks":[%s,{"type":%q}]}`, emphasis, mark)
		run, err := prepareRun(node)
		if err != nil || run.Text != "Read" || run.Href != "/read" || run.Target != "_blank" || run.Rel != "me noopener" ||
			!run.Bold || !run.Italic || !run.Strike || !run.Code ||
			run.Superscript != (mark == "superscript") || run.Subscript != (mark == "subscript") {
			t.Fatalf("six marks including %s = %+v (%v)", mark, run, err)
		}
	}
	for _, tc := range []struct {
		marks, wantError string
	}{
		{`{"type":"superscript"},{"type":"subscript"}`, "conflicting superscript and subscript"},
		{`{"type":"subscript"},{"type":"superscript"}`, "conflicting superscript and subscript"},
		{`{"type":"subscript","attrs":{}}`, "unexpected attributes"},
		{`{"type":"superscript","attrs":null}`, "unexpected attributes"},
		{`{"type":"superscript"},{"type":"superscript"}`, "repeated mark"},
		{emphasis + `,{"type":"superscript"},{"type":"subscript"}`, "at most six marks"},
	} {
		node := fmt.Appendf(nil, `{"type":"text","text":"Read","marks":[%s]}`, tc.marks)
		if _, err := prepareRun(node); err == nil || !strings.Contains(err.Error(), tc.wantError) {
			t.Fatalf("mark array %s returned %v, want %q", tc.marks, err, tc.wantError)
		}
	}
	legacy, err := prepareRun([]byte(`{"type":"text","text":"Read","marks":[{"type":"link","attrs":{"href":"/read"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(legacy)
	const oldProjection = `{"Text":"Read","Href":"/read","Break":false,"Bold":false,"Italic":false,"Strike":false,"Code":false}`
	if err != nil || string(encoded) != oldProjection {
		t.Fatalf("old run projection changed: %s (%v)", encoded, err)
	}
	body := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[
		{"id":"` + blockID + `","type":"core.rich-text","version":1,"attrs":{"document":{"type":"doc","content":[
			{"type":"paragraph","content":[{"type":"text","text":"2","marks":[{"type":"superscript"}]}]}
		]}}}
	]}`)
	field := "block:" + blockID + ":rich:0:0"
	if fields, ok := SelectDraftText("Unused title", body, []string{field}); !ok || len(fields) != 1 || fields[field] != "2" {
		t.Fatalf("baseline markup changed selected wording: %v, %v", fields, ok)
	}
}

func TestRichLinkAttributes(t *testing.T) {
	for _, tc := range []struct {
		attrs, target, rel string
	}{
		{`{"href":"/read"}`, "", ""},
		{`{"href":"/read","target":"_SELF","rel":"UGC sponsored UGC"}`, "_self", "ugc sponsored"},
		{`{"href":"/read","target":"_blank","rel":"nofollow\tNOFOLLOW\r\nnoreferrer"}`, "_blank", "nofollow noreferrer noopener"},
		{`{"href":"/read","target":"_blank","rel":"noopener sponsored"}`, "_blank", "noopener sponsored"},
		{`{"href":"/read","rel":"me FRIEND attachment xfn.friend legacy_link-1 Me"}`, "", "me friend attachment xfn.friend legacy_link-1"},
	} {
		run, err := prepareRun([]byte(`{"type":"text","text":"Read","marks":[{"type":"link","attrs":` + tc.attrs + `}]}`))
		if err != nil || run.Href != "/read" || run.Target != tc.target || run.Rel != tc.rel {
			t.Errorf("prepared link from %s = %+v, %v", tc.attrs, run, err)
		}
	}
	for _, options := range []string{`"target":"_parent"`, `"target":"_blanK"`, `"target":null`,
		`"rel":"opener"`, `"rel":"nofollow ugc"`, `"rel":"x:legacy"`, `"rel":".friend"`,
		`"rel":"` + strings.Repeat("a", 65) + `"`, `"rel":null`, `"class":"external"`,
		`"target":"_self","target":"_blank"`} {
		node := `{"type":"text","text":"Read","marks":[{"type":"link","attrs":{"href":"/read",` + options + `}}]}`
		if _, err := prepareRun([]byte(node)); err == nil {
			t.Errorf("accepted unsupported link option %s", options)
		}
	}
}

func TestImageBlockContract(t *testing.T) {
	const source = "019ab080-0000-7000-8000-000000000002"
	doc := func(imageAttrs string) []byte {
		return fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[
			{"id":"%s","type":"core.image","version":1,"attrs":%s},
			{"id":"%s","type":"core.paragraph","version":1,"attrs":{"text":"Neighbor"}}]}`, blockID, imageAttrs, source)
	}
	attrs := func(alt, caption string) string {
		raw, err := json.Marshal(map[string]string{"version_id": source, "alt": alt, "caption": caption})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	boundary := strings.Repeat("é", MaxImageAltBytes/2)
	blocks, native, err := ParseBlocks(doc(attrs(boundary, "")))
	if err != nil || !native || len(blocks) != 2 || blocks[0].Alt != boundary || blocks[0].ImageVersionID.String() != source || blocks[0].Image != nil {
		t.Fatalf("image at UTF-8 byte limit: %v", err)
	}
	decorative := doc(`{"version_id":"` + source + `","alt":"","caption":"Seasonal divider","decorative":true}`)
	blocks, _, err = ParseBlocks(decorative)
	if err != nil || !blocks[0].Decorative || blocks[0].Alt != "" || !PublicBlocks(decorative)[0].Decorative {
		t.Fatalf("image lost its editorial accessibility intent: %v", err)
	}
	for _, invalid := range []string{
		attrs(boundary+"a", ""), attrs("", strings.Repeat("é", MaxImageCaptionBytes/2+1)), attrs("", "a\x00b"),
		`{"version_id":"00000000-0000-0000-0000-000000000000","alt":"","caption":""}`,
		`{"version_id":"` + source + `","alt":null,"caption":""}`,
		`{"version_id":"` + source + `","alt":"Conflicting alternative","caption":"","decorative":true}`,
		`{"version_id":"` + source + `","alt":"","caption":"","url":"/image.jpg"}`,
		`{"url":"/old-extension-image.png"}`,
	} {
		raw := doc(invalid)
		if _, _, err := ParseBlocks(raw); err == nil {
			t.Fatal("malformed image accepted for a new write")
		}
		read := PublicBlocks(raw)
		if len(read) != 1 || read[0].Text != "Neighbor" {
			t.Fatal("an opaque historical image hid its adjacent text")
		}
	}
}

func TestRejectIncompleteNativeDocument(t *testing.T) {
	for _, raw := range []string{
		`{"seo":{"description":"hi"}}`,
		`{"excerpt":"hi"}`,
		`{"blocks":[]}`,
		`{"sticky":true}`,
		`{"list_blocks":[]}`,
		`{"field_row_blocks":[]}`,
		`{"design":{}}`,
		`{"version":1,"seo":{"description":"hi"}}`,
		`{"format":"other","version":1,"blocks":[]}`,
		`{"format":123}`,
		`{"format":"pressprout.blocks","seo":{}}`,
	} {
		_, _, err := ParseBlocks([]byte(raw))
		if err == nil {
			t.Errorf("incomplete native document accepted: %s", raw)
			continue
		}
		for _, want := range []string{"format", "version", "blocks"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error for %s = %q, want mention of %q", raw, err.Error(), want)
			}
		}
	}
	for _, opaque := range []string{`[]`, `{"custom":123}`} {
		if blocks, native, err := ParseBlocks([]byte(opaque)); native || err != nil || len(blocks) != 0 {
			t.Errorf("opaque body %s = (%v, %v, %v), want non-native nil error", opaque, blocks, native, err)
		}
	}
	valid := []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"description":"hi"}}`)
	if _, native, err := ParseBlocks(valid); !native || err != nil {
		t.Fatalf("valid native document rejected: native=%v err=%v", native, err)
	}
}
