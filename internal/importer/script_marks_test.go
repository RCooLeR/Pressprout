package importer

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

const scriptParagraph = `<p>H<sub>2</sub>O and x<sup><a href="/formula" target="_blank" rel="noreferrer"><em>n</em></a></sup> &amp; y.</p>`
const scriptList = `<ul><li>Scale 10<sup>3</sup><ol><li>H<sub>2</sub>O</li></ol></li></ul>`

func assertRetainedScriptSource(t *testing.T, raw json.RawMessage, want string) {
	t.Helper()
	var document struct {
		Blocks []struct {
			Type  string
			Attrs struct {
				Source string `json:"source_html"`
			}
		}
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	if len(document.Blocks) == 0 {
		t.Fatal("missing retained source")
	}
	if last := document.Blocks[len(document.Blocks)-1]; last.Type != "wordpress.source" || last.Attrs.Source != want {
		t.Fatal("changed retained source")
	}
}

func assertScriptParagraph(t *testing.T, block content.Block) {
	t.Helper()
	if block.Type != "rich-text" || block.Text != "H2O and xn & y." || len(block.Paragraphs) != 1 {
		t.Fatalf("unexpected converted paragraph: %+v", block)
	}
	runs := block.Paragraphs[0].Runs
	if !slices.ContainsFunc(runs, func(run content.Run) bool {
		return run.Text == "2" && run.Subscript && !run.Superscript && run.Href == ""
	}) || !slices.ContainsFunc(runs, func(run content.Run) bool {
		return run.Text == "n" && run.Superscript && !run.Subscript && run.Italic &&
			run.Href == "/formula" && run.Target == "_blank" && run.Rel == "noreferrer noopener"
	}) {
		t.Fatal("scientific marks, emphasis or link changed in the converted paragraph")
	}
}

func assertScriptList(t *testing.T, block content.Block) {
	t.Helper()
	if block.Type != "list" || block.List == nil || len(block.List.Items) != 1 ||
		block.List.Items[0].List == nil || len(block.List.Items[0].List.Items) != 1 {
		t.Fatalf("unexpected converted list: %+v", block)
	}
	item := block.List.Items[0]
	child := item.List.Items[0]
	if !slices.ContainsFunc(item.Runs, func(run content.Run) bool { return run.Text == "3" && run.Superscript }) ||
		!slices.ContainsFunc(child.Runs, func(run content.Run) bool { return run.Text == "2" && run.Subscript }) || item.ID == child.ID {
		t.Fatal("scientific marks or item identities changed in the converted list")
	}
}

func TestGutenbergScriptMarksWXRImportAndReplay(t *testing.T) {
	const source = `<!-- wp:paragraph -->` + scriptParagraph + `<!-- /wp:paragraph --><!-- wp:list -->` + scriptList + `<!-- /wp:list -->`
	const wxr = `<rss version="2.0" xmlns:wp="http://wordpress.org/export/1.2/" xmlns:content="http://purl.org/rss/1.0/modules/content/"><channel><wp:wxr_version>1.2</wp:wxr_version><item><title>Formulae</title><wp:post_id>201</wp:post_id><wp:post_name>formulae</wp:post_name><wp:post_type>post</wp:post_type><wp:status>draft</wp:status><content:encoded><![CDATA[` + source + `]]></content:encoded></item></channel></rss>`
	_, _, mapping := fixture(t)
	target := newFakeTarget(mapping)
	options := Options{SiteID: uuid.New(), ActorID: uuid.New(), ConvertLists: true}
	report, err := Apply(t.Context(), target, strings.NewReader(wxr), nil, mapping, options)
	if err != nil || report.Outcomes["created"] != 1 {
		t.Fatalf("could not import the formula fixture: %v", err)
	}
	body := target.items[201].Draft.Body
	assertRetainedScriptSource(t, body, source)
	blocks, native, err := content.ParseBlocks(body)
	if err != nil || !native || len(blocks) != 2 {
		t.Fatalf("could not prepare the imported paragraph and list: %+v (%v)", blocks, err)
	}
	assertScriptParagraph(t, blocks[0])
	assertScriptList(t, blocks[1])
	again, err := Apply(t.Context(), target, strings.NewReader(wxr), nil, mapping, options)
	if err != nil || again.Outcomes["unchanged"] != 1 || !bytes.Equal(body, target.items[201].Draft.Body) {
		t.Fatalf("replaying the import changed saved content or identities: %v", err)
	}
}

func TestClassicScriptMarksPreview(t *testing.T) {
	const source = scriptParagraph + "<blockquote>" + scriptParagraph + "</blockquote>" + scriptList
	original, native, _, err := convertBody(uuid.New(), sourceItem{ID: "701", Body: source}, nil, nil, nil)
	if err != nil || native != 0 {
		t.Fatalf("expected the multipart Classic source to require review: %v", err)
	}
	review := PreviewClassicBody(original)
	blocks, nativeBody, err := content.ParseBlocks(review.Body)
	if review.Held != "" || review.Blocks != 3 || err != nil || !nativeBody || len(blocks) != 3 || !blocks[1].Blockquote {
		t.Fatalf("could not prepare Classic paragraph, quote and list: %+v (%v)", review, err)
	}
	assertRetainedScriptSource(t, review.Body, source)
	assertScriptParagraph(t, blocks[0])
	assertScriptParagraph(t, blocks[1])
	assertScriptList(t, blocks[2])
	if !bytes.Equal(PreviewClassicBody(original).Body, review.Body) {
		t.Fatal("repeat Classic preview changed saved content or identities")
	}
}
