package importer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestWordPressAuthorMappingRoundTrip(t *testing.T) {
	typeID, authorID := uuid.New(), uuid.New()
	base := fmt.Sprintf(`{"source_key":"fixture","types":{"post":{"type_id":"%s","locale":"en"}}`, typeID)
	for _, tc := range []struct {
		suffix  string
		managed bool
		count   int
	}{
		{"}", false, 0},
		{`,"authors":{}}`, true, 0},
		{fmt.Sprintf(`,"authors":{"Exact.Login":"%s"}}`, authorID), true, 1},
	} {
		mapping, err := ReadMapping(strings.NewReader(base + tc.suffix))
		if err != nil {
			t.Fatal(err)
		}
		write, err := marshalBindingMapping(mapping)
		if err != nil {
			t.Fatal(err)
		}
		again, err := ReadMapping(bytes.NewReader(write))
		if err != nil || (again.Authors != nil) != tc.managed || len(again.Authors) != tc.count ||
			(tc.count == 1 && again.Authors["Exact.Login"] != authorID) {
			t.Fatalf("mapping changed across CLI output and input: %s, %v", write, err)
		}
	}
	for _, suffix := range []string{
		`,"authors":null}`, `,"authors":[]}`,
		`,"authors":{"creator":"00000000-0000-0000-0000-000000000000"}}`,
		fmt.Sprintf(`,"authors":{" creator":"%s"}}`, authorID),
		fmt.Sprintf(`,"authors":{"creator":"%s","creator":"%s"}}`, authorID, authorID),
	} {
		if _, err := ReadMapping(strings.NewReader(base + suffix)); err == nil {
			t.Fatal("malformed author mapping was accepted")
		}
	}
}

func TestWordPressImportSourceAttribution(t *testing.T) {
	const creator = `<dc:creator><![CDATA[Exact.Login]]></dc:creator>`
	const date = `<wp:post_date_gmt>2008-10-11 12:13:14</wp:post_date_gmt>`
	item := func(id int, status, attribution string) string {
		return fmt.Sprintf(`<item><title>Fixture %d</title><wp:post_id>%d</wp:post_id><wp:post_type>post</wp:post_type>
			<wp:status>%s</wp:status><pubDate>Sat, 11 Oct 2008 10:13:14 +0000</pubDate>
			<wp:post_date>2008-10-11 15:13:14</wp:post_date>%s</item>`, id, id, status, attribution)
	}
	const open = `<rss xmlns:wp="https://wordpress.org/export/1.2/" xmlns:dc="http://purl.org/dc/elements/1.1/"><channel><wp:wxr_version>1.2</wp:wxr_version>`
	wxr := open +
		item(1, "publish", creator+date) +
		item(2, "publish", creator+`<wp:post_date_gmt>0000-00-00 00:00:00</wp:post_date_gmt>`) +
		item(3, "publish", creator+`<wp:post_date_gmt>2008-02-30 12:13:14</wp:post_date_gmt>`) +
		item(4, "publish", creator+date+`<wp:post_date_gmt>2012-10-11 12:13:14</wp:post_date_gmt>`) +
		item(5, "draft", creator+date) +
		item(6, "pending", creator+date) +
		item(7, "future", creator+date) +
		item(8, "publish", `<dc:creator>exact.login</dc:creator>`+date) +
		item(9, "publish", date) +
		item(10, "publish", creator+`<dc:creator>Other.Login</dc:creator>`+date) +
		item(11, "private", creator+date) + "</channel></rss>"
	inventory, err := Inspect(strings.NewReader(wxr), nil)
	wantInventory := WordPressAttributionInventory{CreatorsPresent: 9, CreatorsMissing: 1, CreatorsInvalid: 1,
		HistoricalDatesPresent: 4, HistoricalDatesMissing: 1, HistoricalDatesInvalid: 2}
	if err != nil || inventory.Attribution == nil || *inventory.Attribution != wantInventory {
		t.Fatalf("source attribution inventory: %+v, %v", inventory.Attribution, err)
	}
	author, actor, site := uuid.New(), uuid.New(), uuid.New()
	mapping := Mapping{SourceKey: "fixture", Types: map[string]TypeMapping{"post": {TypeID: uuid.New(), Locale: "en"}},
		Authors: WordPressAuthorMappings{"Exact.Login": author}, Items: make(map[string]ItemMapping)}
	for id := 1; id <= 11; id++ {
		mapping.Items[fmt.Sprint(id)] = ItemMapping{PublishPath: fmt.Sprintf("/en/item-%d", id)}
	}
	target := newFakeTarget(mapping)
	report, err := Apply(t.Context(), target, strings.NewReader(wxr), nil, mapping,
		Options{SiteID: site, ActorID: actor, HostID: uuid.New(), Publish: true})
	attribution := report.Attribution
	if !errors.Is(err, ErrUnreconciled) || !report.Complete || report.Outcomes["created"] != 8 ||
		report.Outcomes["conflict"] != 3 || report.Published != 2 || attribution == nil ||
		attribution.AuthorMappingsRequested != 8 || attribution.HistoricalDatesRequested != 1 || attribution.HistoricalDateFallbacks != 1 ||
		attribution.InvalidHistoricalDates != 2 || attribution.HistoricalPublicationHeld != 2 ||
		!slices.Equal(attribution.HistoricalPublicationHeldIDs, []int64{3, 4}) ||
		attribution.MissingCreators != 1 || attribution.UnmappedCreators != 1 || attribution.InvalidCreators != 1 {
		t.Fatalf("apply attribution review differs: %+v, %+v, %v", report.Outcomes, attribution, err)
	}
	wantDate := time.Date(2008, 10, 11, 12, 13, 14, 0, time.UTC)
	first := target.items[1]
	if first.Attribution.AuthorID != author || first.Attribution.PublishedAt != wantDate ||
		first.Draft.EditorID != actor || first.Draft.OwnerID != actor {
		t.Fatalf("prepared import mixed actor and source author or lost UTC chronology: %+v", first.Attribution)
	}
	for _, id := range []int64{3, 4, 5, 6, 7, 11} {
		if in, ok := target.items[id]; !ok || !in.Attribution.PublishedAt.IsZero() || in.PublishPath != "" {
			t.Fatalf("post %d should only have saved a draft", id)
		}
	}
	for _, id := range []int64{8, 9, 10} {
		if _, ok := target.items[id]; ok {
			t.Fatalf("post %d was written with unresolved source author", id)
		}
	}
	raw, err := json.Marshal(report)
	if err != nil || bytes.Contains(raw, []byte("Exact.Login")) || bytes.Contains(raw, []byte("2008-10-11")) ||
		bytes.Contains(raw, []byte(author.String())) {
		t.Fatal("attribution report exposed source data or destination IDs")
	}
	mapping.Authors = nil
	legacy := newFakeTarget(mapping)
	in := open + item(1, "publish", creator+date) + "</channel></rss>"
	if _, err := Apply(t.Context(), legacy, strings.NewReader(in), nil, mapping, Options{SiteID: site, ActorID: actor}); err != nil {
		t.Fatal(err)
	}
	legacyItem := legacy.items[1]
	if legacyItem.Attribution.AuthorID != uuid.Nil || legacyItem.Attribution.PublishedAt != wantDate || legacyItem.Fingerprint != first.Fingerprint {
		t.Fatal("optional attribution changed legacy author fallback or content fingerprint")
	}
}
