package importer

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestWordPressExcerptImport(t *testing.T) {
	wxr, acf, mapping := fixture(t)
	target := newFakeTarget(mapping)
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New()}
	apply := func(source string) (Report, error) {
		t.Helper()
		return Apply(t.Context(), target, strings.NewReader(source), strings.NewReader(string(acf)), mapping, opts)
	}
	long := strings.Repeat("Авторський опис. ", 60)
	rich := `<p>Opening &amp; <em>hours</em><br>Read &lt;details&gt;.</p><script>private()</script><p>Next paragraph.</p>`
	source := strings.Replace(string(wxr), "http://wordpress.org/export/1.2/excerpt/", "https://wordpress.org/export/1.2/excerpt/", 1)
	source = strings.Replace(source, "<title>Library opening</title>", "<title>Library opening</title><excerpt:encoded><![CDATA["+rich+"]]></excerpt:encoded>", 1)
	source = strings.Replace(source, "<title>Відкриття бібліотеки</title>", "<title>Відкриття бібліотеки</title><excerpt:encoded>"+long+"</excerpt:encoded>", 1)
	source = strings.Replace(source, "<title>Protected catalog</title>", "<title>Protected catalog</title><excerpt:encoded>Custom type</excerpt:encoded>", 1)
	source = strings.Replace(source, "<title>Reference photograph</title>", "<title>Reference photograph</title><excerpt:encoded>Attachment caption</excerpt:encoded>", 1)
	if report, err := apply(source); err != nil || report.Outcomes["created"] != 3 {
		t.Fatalf("seed source checkpoints: %+v, %v", report.Outcomes, err)
	}
	for id, item := range target.items {
		// Older imports retained the source block without a native excerpt.
		body := item.Draft.Body
		last := bytes.LastIndex(body, []byte(`,"excerpt":`))
		if last == -1 || !json.Valid(append(bytes.Clone(body[:last]), '}')) {
			t.Fatalf("cannot model legacy body for %d", id)
		}
		item.Draft.Body = append(bytes.Clone(body[:last]), '}')
		fingerprint, err := importFingerprint(item.Draft, false)
		if err != nil {
			t.Fatal(err)
		}
		item.Fingerprint = fingerprint
		target.items[id] = item
	}
	report, err := apply(source)
	if err != nil || report.Outcomes["updated"] != 3 || report.Outcomes["skipped"] != 1 ||
		report.Inventory.Unsupported["wordpress_excerpt_source_retained"] != 1 {
		t.Fatalf("excerpt upgrade: %+v, %v", report, err)
	}
	for id, want := range map[int64]string{
		100: "Opening & hours\nRead <details>.\nNext paragraph.",
		101: long,
		102: "Custom type",
	} {
		var draft struct {
			Excerpt string `json:"excerpt"`
			Blocks  []struct {
				Type  string     `json:"type"`
				Attrs sourceItem `json:"attrs"`
			} `json:"blocks"`
		}
		if err := json.Unmarshal(target.items[id].Draft.Body, &draft); err != nil || draft.Excerpt != want {
			t.Fatalf("item %d: got excerpt %q, want %q (%v)", id, draft.Excerpt, want, err)
		}
		sourceBlock := draft.Blocks[len(draft.Blocks)-1]
		if id == 100 && (sourceBlock.Type != "wordpress.source" || sourceBlock.Attrs.Excerpt != rich) {
			t.Fatal("rich excerpt source was lost")
		}
	}
	if report, err := apply(source); err != nil || report.Outcomes["unchanged"] != 3 {
		t.Fatalf("repeat excerpt import: %+v, %v", report.Outcomes, err)
	}
	if report, err := apply(string(wxr)); err != nil || report.Outcomes["updated"] != 3 {
		t.Fatalf("remove source excerpts: %+v, %v", report.Outcomes, err)
	}
	target.edited = 100
	if report, err := apply(source); !errors.Is(err, ErrUnreconciled) || report.Outcomes["conflict"] != 1 {
		t.Fatalf("edited target excerpt upgrade: %+v, %v", report.Outcomes, err)
	}
}

func TestWordPressExcerptRejection(t *testing.T) {
	wxr, acf, mapping := fixture(t)
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New()}
	for name, elements := range map[string]string{
		"overlong":  "<excerpt:encoded>" + strings.Repeat("é", 8193) + "</excerpt:encoded>",
		"duplicate": "<excerpt:encoded>First</excerpt:encoded><excerpt:encoded>Second</excerpt:encoded>",
		"nested":    "<excerpt:encoded><title>Nested XML</title></excerpt:encoded>",
		"control":   "<excerpt:encoded><![CDATA[Loss &#127;]]></excerpt:encoded>",
	} {
		t.Run(name, func(t *testing.T) {
			target := newFakeTarget(mapping)
			source := strings.Replace(string(wxr), "<title>Library opening</title>", "<title>Library opening</title>"+elements, 1)
			report, err := Apply(t.Context(), target, strings.NewReader(source), strings.NewReader(string(acf)), mapping, opts)
			if !errors.Is(err, ErrUnreconciled) || report.Outcomes["rejected"] != 1 || report.Outcomes["created"] != 2 {
				t.Fatalf("excerpt validation: %+v, %v", report.Outcomes, err)
			}
			if _, written := target.items[100]; written {
				t.Fatal("invalid excerpt was written")
			}
		})
	}
}

func TestWordPressExcerptGroupReplay(t *testing.T) {
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New()}
	mapping, definitions := templateCycleMapping(t, opts.SiteID)
	target := &templateCycleTarget{definitions: definitions, screenFixtureTarget: screenFixtureTarget{
		nestedFixtureTarget: nestedFixtureTarget{fakeTarget: *newFakeTarget(mapping)},
	}}
	source := templateCycleWXR("draft", "publish", "")
	source = strings.Replace(source, `xmlns:wp=`, `xmlns:excerpt="http://wordpress.org/export/1.2/excerpt/" xmlns:wp=`, 1)
	source = strings.Replace(source, "<title>Object fixture 2</title>",
		"<title>Object fixture 2</title><excerpt:encoded>Grouped excerpt</excerpt:encoded>", 1)
	if _, err := Apply(t.Context(), target, strings.NewReader(source), strings.NewReader(templateCycleACF), mapping, opts); err != nil {
		t.Fatal(err)
	}
	var draft struct {
		Excerpt string `json:"excerpt"`
	}
	if err := json.Unmarshal(target.items[2].Draft.Body, &draft); err != nil || target.groups != 1 || draft.Excerpt != "Grouped excerpt" {
		t.Fatalf("group replay lost excerpt: %q (groups %d, %v)", draft.Excerpt, target.groups, err)
	}
}
