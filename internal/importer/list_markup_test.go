package importer

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/content"
)

func TestGutenbergListConversion(t *testing.T) {
	const body = `<!-- wp:list {"ordered":true,"start":-2,"reversed":true,"type":"lower-roman"} -->
<ol class="wp-block-list" start="-2" reversed style="list-style-type:lower-roman"><!-- wp:list-item -->
<li>First <strong>bold</strong><br><a href="/dest">link</a><!-- wp:list -->
<ul class="wp-block-list"><li>Nested &amp; decoded</li></ul>
<!-- /wp:list --></li>
<!-- /wp:list-item -->
<!-- wp:list-item --><li>Second</li><!-- /wp:list-item --></ol>
<!-- /wp:list -->
<!-- wp:paragraph --><p>Stable paragraph</p><!-- /wp:paragraph -->`
	namespace := uuid.New()
	source := sourceItem{Body: body}
	var stats listConversion
	raw, count, inert, err := convertBody(namespace, source, nil, nil, &stats)
	if err != nil || count != 2 || inert != 0 || stats.observed != 1 || stats.converted != 1 {
		t.Fatalf("unexpected list conversion: %d native, %d inert, %+v, %v", count, inert, stats, err)
	}
	blocks, ids, _ := convertBlocks(namespace, body, nil, new(listConversion))
	legacy, _, _ := convertBlocks(namespace, body, nil, nil)
	if blocks[1].ID != legacy[0].ID || ids[0] != blocks[0].ID {
		t.Fatal("list conversion changed a paragraph ID or failed to mark its own ID")
	}
	list := blocks[0].Attrs.(*importedList)
	first := list.Items[0]
	if !list.Ordered || list.Start == nil || *list.Start != -2 || !list.Reversed || list.Type != "i" ||
		len(list.Items) != 2 || list.Items[1].Content[0].Text != "Second" ||
		first.Content[0].Text != "First " || first.Content[1].Marks[0].Type != "bold" ||
		first.Content[2].Type != "hardBreak" || first.Content[3].Marks[0].Attrs["href"] != "/dest" ||
		first.List.Ordered || first.List.Items[0].Content[0].Text != "Nested & decoded" ||
		first.ID == first.List.Items[0].ID || first.ID == list.Items[1].ID {
		t.Fatalf("unexpected native list: %+v, first item %+v", list, first)
	}
	again, _, _, err := convertBody(namespace, source, nil, nil, new(listConversion))
	if err != nil || !bytes.Equal(raw, again) {
		t.Fatal("list replay changed serialized identity")
	}
	var doc struct {
		ListBlocks []uuid.UUID `json:"list_blocks"`
		Blocks     []struct {
			Attrs struct {
				Source string `json:"source_html"`
			} `json:"attrs"`
		} `json:"blocks"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.ListBlocks) != 1 ||
		doc.ListBlocks[0] != ids[0] || doc.Blocks[2].Attrs.Source != body {
		t.Fatalf("missing list identity or original source: %+v (%v)", doc, err)
	}
	prepared, native, err := content.ParseBlocks(raw)
	if err != nil || !native || len(prepared) != 2 || prepared[0].List == nil ||
		prepared[0].Text != "First bold\nlink\nNested & decoded\nSecond" {
		t.Fatalf("imported document failed native preparation: %+v (%v)", prepared, err)
	}
}

func TestGutenbergListUnsupportedMarkupStaysInert(t *testing.T) {
	wrap := func(fragment string) string { return "<!-- wp:list -->" + fragment + "<!-- /wp:list -->" }
	for name, fragment := range map[string]string{
		"marker mismatch":      `<ul><!-- wp:list-item --><li>x</li><!-- /wp:paragraph --></ul>`,
		"list tag mismatch":    `<ul><li>x</li></ol>`,
		"item missing close":   `<ul><li>first<li>second</li></ul>`,
		"item numbering":       `<ol><li value="7">numbered</li></ol>`,
		"custom style":         `<ul class="wp-block-list custom"><li>x</li></ul>`,
		"unsafe link":          `<ul><li><a href="//example.invalid">x</a></li></ul>`,
		"nested link":          `<ul><li><a href="/a"><a href="/b">x</a></a></li></ul>`,
		"duplicate href":       `<ul><li><a href=/a HREF=/b>x</a></li></ul>`,
		"duplicate target":     `<ul><li><a href="/a" target = "_blank" TARGET=_self>x</a></li></ul>`,
		"duplicate nested rel": `<ul><li>Parent<ol><li><a href="/a?x=>1" rel="me" REL=attachment>Nested</a></li></ol></li></ul>`,
		"nested script marks":  `<ul><li><sup><strong><sub>Conflicting shift</sub></strong></sup></li></ul>`,
		"attributed script":    `<ul><li>H<sub class="label">2</sub>O</li></ul>`,
		"shortcode":            `<ul><li>&#91;legacy<strong>_widget</strong>&#93;</li></ul>`,
		"post-nesting text":    `<ul><li><ul><li>nested</li></ul>trailing</li></ul>`,
		"multiple child lists": `<ul><li><ul><li>x</li></ul><ol><li>x</li></ol></li></ul>`,
		"excessive depth":      strings.Repeat("<ul><li>", maxImportedListDepth+1) + "deep" + strings.Repeat("</li></ul>", maxImportedListDepth+1),
	} {
		t.Run(name, func(t *testing.T) {
			var stats listConversion
			body := wrap(fragment) + "<!-- wp:paragraph --><p>Sibling retained</p><!-- /wp:paragraph -->"
			_, count, inert, err := convertBody(uuid.New(), sourceItem{Body: body}, nil, nil, &stats)
			if err != nil || count != 1 || inert != 1 || stats.observed != 1 || stats.converted != 0 {
				t.Fatalf("unsupported list was not kept as one inert fragment: %d native, %d inert, %+v (%v)", count, inert, stats, err)
			}
		})
	}
	const item = "<li>x</li>"
	withinBudget := wrap("<ul>" + strings.Repeat(item, maxImportedListItems) + "</ul>")
	var stats listConversion
	_, count, inert, err := convertBody(uuid.New(), sourceItem{Body: withinBudget + wrap("<ul>"+item+"</ul>")}, nil, nil, &stats)
	if err != nil || count != 1 || inert != 1 || stats.observed != 2 || stats.converted != 1 {
		t.Fatalf("list item budget was not shared across the document: %d native, %d inert, %+v (%v)", count, inert, stats, err)
	}
}

func TestGutenbergEmptyListRemainsEditable(t *testing.T) {
	var stats listConversion
	raw, count, inert, err := convertBody(uuid.New(), sourceItem{Body: "<!-- wp:list --><ul></ul><!-- /wp:list -->"}, nil, nil, &stats)
	if err != nil || count != 1 || inert != 0 || stats.converted != 1 {
		t.Fatalf("empty list conversion: native=%d inert=%d err=%v", count, inert, err)
	}
	blocks, _, err := content.ParseBlocks(raw)
	if err != nil || len(blocks) != 1 || blocks[0].List == nil || len(blocks[0].List.Items) != 0 {
		t.Fatal("empty list did not produce native editable data", err)
	}
	nested := listSource{fragment: "<ul><li><ol></ol></li></ul>"}
	if _, _, _, ok := convertList(uuid.New(), nested, 1, 1); ok {
		t.Fatal("empty nested list exceeded the shared node budget")
	}
	if _, nodes, items, ok := convertList(uuid.New(), nested, 2, 1); !ok || nodes != 2 || items != 1 {
		t.Fatal("empty nested list should consume one container and one item")
	}
}

func TestGutenbergListInventoryApplyAndPublicationHold(t *testing.T) {
	wxr, err := os.ReadFile("../../testdata/wordpress/gutenberg.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, _, mapping := fixture(t)
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New(), HostID: uuid.New(), ConvertLists: true}
	info, err := InspectWordPressWithOptions(bytes.NewReader(wxr), nil, nil, opts)
	if err != nil || info.Blocks["converted_lists"] != 2 || info.Unsupported["lists_unconverted"] != 0 {
		t.Fatalf("offline list inventory: %+v (%v)", info, err)
	}
	wxr = bytes.Replace(wxr, []byte("<li>Ordered list item"), []byte(`<li value="7">Ordered list item`), 1)
	wxr = bytes.Replace(wxr, []byte("<wp:status>draft"), []byte("<wp:status>publish"), 1)
	target := newFakeTarget(mapping)
	opts.Publish = true
	mapping.Items = map[string]ItemMapping{"201": {PublishPath: "/en/ordered-test/"}}
	// A persistent mapping must apply the same conversion and publication
	// holds even when a scheduled invocation supplies no command-line flag.
	mapping.ConvertLists = true
	opts.ConvertLists = false
	report, err := Apply(t.Context(), target, bytes.NewReader(wxr), nil, mapping, opts)
	if !errors.Is(err, ErrUnreconciled) || report.ListsPublicationHeld != 1 || report.Inventory.Blocks["converted_lists"] != 1 ||
		report.Inventory.Unsupported["lists_unconverted"] != 1 || target.items[201].PublishPath != "" ||
		!bytes.Contains(target.items[201].Draft.Body, []byte("Ordered list item")) {
		t.Fatalf("apply did not keep the editable draft and hold publication: %+v (%v)", report, err)
	}
}
