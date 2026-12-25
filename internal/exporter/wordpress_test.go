package exporter

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type fakeSource struct {
	items []storage.WordPressExportItem
	query storage.WordPressExportQuery
}

func (f *fakeSource) WordPressExportAuthors(_ context.Context, q storage.WordPressExportQuery) ([]string, error) {
	f.query = q
	return []string{"marta"}, nil
}

func (f *fakeSource) WordPressExport(_ context.Context, _ storage.WordPressExportQuery, visit func(storage.WordPressExportItem) error) error {
	for _, item := range f.items {
		if err := visit(item); err != nil {
			return err
		}
	}
	return nil
}

func (f *fakeSource) SiteGeneral(context.Context, uuid.UUID) (storage.SiteGeneralSettings, error) {
	settings := storage.DefaultSiteGeneralSettings()
	settings.TimeZone = "Europe/Kyiv"
	return settings, nil
}

func TestWordPressExportWritesWXRTheImporterReads(t *testing.T) {
	published := time.Date(2026, time.November, 1, 22, 30, 0, 0, time.UTC)
	article, cover, inline := uuid.New(), uuid.New(), uuid.New()
	body := `{"format":"pressprout.blocks","version":1,"excerpt":"Short summary","blocks":[` +
		`{"id":"019ab080-0000-7000-8000-000000000011","type":"core.heading","version":1,"attrs":{"text":"Seeds & soil","level":2}},` +
		`{"id":"019ab080-0000-7000-8000-000000000012","type":"core.paragraph","version":1,"attrs":{"text":"Water ]]> daily."}},` +
		`{"id":"019ab080-0000-7000-8000-000000000013","type":"core.image","version":1,"attrs":{"version_id":"` + inline.String() + `","alt":"Rows","caption":""}}]}`
	source := &fakeSource{items: []storage.WordPressExportItem{{
		ContentID: article, TranslationGroupID: uuid.New(), Namespace: "core", TypeKey: "post", Locale: "uk", Author: "marta", Revision: 3,
		Title: "Насіння & ґрунт", Slug: "nasinnia", Body: []byte(body), CreatedAt: published,
		Published: true, Path: "/uk/nasinnia", Visibility: "public", PublishedAt: published, ModifiedAt: published.Add(time.Hour), Sticky: true,
		FeaturedImage: &storage.WordPressExportImage{VersionID: cover, Width: 1200, Height: 800},
		InlineImages:  map[uuid.UUID]storage.WordPressExportImage{inline: {VersionID: inline, Width: 640, Height: 480}},
		Terms:         []storage.WordPressExportTerm{{Kind: "category", Label: "Сад", Slug: "sad"}, {Kind: "tag", Label: "Весна", Slug: "vesna"}},
	}, {
		ContentID: uuid.New(), TranslationGroupID: uuid.New(), Namespace: "library", TypeKey: "book", Locale: "en", Revision: 1,
		Title: "Draft book", Slug: "draft-book", Body: []byte(`[]`), CreatedAt: published,
	}}}
	origin, _ := url.Parse("https://garden.example")
	var out bytes.Buffer
	err := WordPress(t.Context(), source, &out, WordPressOptions{Query: storage.WordPressExportQuery{SiteID: uuid.New(), Status: "all"},
		Origin: *origin, Title: "Garden", Now: published})
	if err != nil {
		t.Fatal(err)
	}
	document := out.String()
	decoder := xml.NewDecoder(strings.NewReader(document))
	for {
		if _, err := decoder.Token(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("export is not well-formed XML: %v\n%s", err, document)
		}
	}
	for _, part := range []string{
		"<wp:wxr_version>1.2</wp:wxr_version>", "<link>https://garden.example/uk/nasinnia</link>",
		"<wp:post_date><![CDATA[2026-11-02 00:30:00]]></wp:post_date>", "<wp:post_date_gmt><![CDATA[2026-11-01 22:30:00]]></wp:post_date_gmt>",
		"<h2", "Seeds &amp; soil", "Water ]]&gt; daily.", `src="https://garden.example/_media/inline/` + article.String() + "/",
		`<category domain="category" nicename="sad"><![CDATA[Сад]]></category>`, `<category domain="post_tag" nicename="vesna">`,
		"<wp:is_sticky>1</wp:is_sticky>", "<wp:status><![CDATA[draft]]></wp:status>", "<wp:post_type><![CDATA[book]]></wp:post_type>",
		"<wp:meta_value><![CDATA[uk]]></wp:meta_value>", "<wp:post_type>attachment</wp:post_type>",
		"<wp:attachment_url><![CDATA[https://garden.example/_media/featured/" + article.String() + "/",
		"<excerpt:encoded><![CDATA[Short summary]]></excerpt:encoded>", "<wp:author_login><![CDATA[marta]]></wp:author_login>",
	} {
		if !strings.Contains(document, part) {
			t.Errorf("export omits %q", part)
		}
	}
	inventory, err := importer.InspectWordPress(strings.NewReader(document), nil, nil, "")
	if err != nil {
		t.Fatalf("the WordPress importer rejects the export: %v", err)
	}
	if inventory.Types["post"] != 1 || inventory.Types["book"] != 1 || inventory.Types["attachment"] != 2 || inventory.Statuses["publish"] != 1 || inventory.Statuses["draft"] != 1 {
		t.Fatalf("inventory: %+v", inventory)
	}
	if !strings.Contains(document, "<wp:attachment_url><![CDATA[https://garden.example/_media/inline/"+article.String()+"/"+inline.String()+".jpg]]>") {
		t.Fatal("inline rendition lacks a matching attachment")
	}
	source.items[0].HasPagePosition = true
	source.items[0].InlineImages = nil
	preview, err := PreviewWordPress(t.Context(), source, storage.WordPressExportQuery{Status: "all"})
	if err != nil || preview.Articles != 2 || preview.Flattened != 1 || preview.MissingImages != 1 {
		t.Fatalf("preview: %+v %v", preview, err)
	}
	if source.query.Status != "all" {
		t.Fatalf("query: %+v", source.query)
	}
	if err := WordPress(t.Context(), source, io.Discard, WordPressOptions{Query: storage.WordPressExportQuery{SiteID: uuid.New(), Status: "future"}}); err != ErrWordPressSelection {
		t.Fatalf("invalid status: %v", err)
	}
}

func TestWordPressExportStripsIllegalXMLControlChars(t *testing.T) {
	published := time.Date(2026, time.November, 2, 10, 0, 0, 0, time.UTC)
	body := `{"format":"pressprout.blocks","version":1,"excerpt":"Lead\u0007\u000b]]>end","blocks":[` +
		`{"id":"019ab080-0000-7000-8000-000000000021","type":"core.paragraph","version":1,"attrs":{"text":"Bell\u0007Vertical\u000bForm\u000cUnit\u001fTab\tEnd ]]> ok."}}]}`
	source := &fakeSource{items: []storage.WordPressExportItem{{
		ContentID: uuid.New(), TranslationGroupID: uuid.New(), Namespace: "core", TypeKey: "post", Locale: "en", Author: "marta", Revision: 1,
		Title: "Clean\x07Title\x0bHere", Slug: "clean-title", Body: []byte(body), CreatedAt: published,
		Published: true, Path: "/clean-title", Visibility: "public", PublishedAt: published, ModifiedAt: published,
		Terms: []storage.WordPressExportTerm{{Kind: "tag", Label: "Tag\x07Name]]>x", Slug: "tag-name"}},
	}}}
	origin, _ := url.Parse("https://garden.example")
	var out bytes.Buffer
	err := WordPress(t.Context(), source, &out, WordPressOptions{
		Query:  storage.WordPressExportQuery{SiteID: uuid.New(), Status: "all"},
		Origin: *origin, Title: "Garden\x07Site", Now: published,
	})
	if err != nil {
		t.Fatal(err)
	}
	document := out.String()
	for _, bad := range []string{"\x07", "\x0b", "\x0c", "\x1f"} {
		if strings.Contains(document, bad) {
			t.Fatalf("exported XML still contains illegal control char %q", bad)
		}
	}
	decoder := xml.NewDecoder(strings.NewReader(document))
	for {
		if _, err := decoder.Token(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("exported XML failed strict XML 1.0 decode: %v\n%s", err, document)
		}
	}
	if _, err := importer.InspectWordPress(strings.NewReader(document), nil, nil, ""); err != nil {
		t.Fatalf("importer rejected sanitized XML export: %v", err)
	}
	if !strings.Contains(document, "<title>CleanTitleHere</title>") || !strings.Contains(document, "<![CDATA[TagName]]]]><![CDATA[>x]]>") || !strings.Contains(document, "BellVerticalFormUnitTab\tEnd") {
		t.Fatalf("expected sanitized text preserving legal whitespace and split CDATA, got:\n%s", document)
	}
}
