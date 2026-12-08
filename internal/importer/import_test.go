package importer

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestWordPressFixture(t *testing.T) {
	wxr, acf, mapping := fixture(t)
	info, err := Inspect(bytes.NewReader(wxr), bytes.NewReader(acf))
	if err != nil || info.Items != 4 || info.Types["attachment"] != 1 || info.Blocks["plugin/live-widget"] != 1 ||
		info.Shortcodes["old_widget"] != 1 || info.ACFFields["repeater"] != 1 || info.Unsupported["comments"] != 1 ||
		info.Unsupported["seo_metadata"] != 1 || info.Unsupported["source_password_protection"] != 1 {
		t.Fatalf("unexpected offline inventory: %+v (%v)", info, err)
	}
	store := newFakeTarget(mapping)
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New(), HostID: uuid.New()}
	run := func(data []byte) (Report, error) {
		return Apply(t.Context(), store, bytes.NewReader(data), bytes.NewReader(acf), mapping, opts)
	}
	store.interrupt = 101
	first, err := run(wxr)
	if !errors.Is(err, context.Canceled) || first.Complete || first.Outcomes["created"] != 1 || len(store.items) != 1 {
		t.Fatalf("interrupted run lost checkpoint: %+v (%v)", first, err)
	}
	store.interrupt = 0
	resumed, err := run(wxr)
	if err != nil || !resumed.Complete || resumed.Outcomes["unchanged"] != 1 || resumed.Outcomes["created"] != 2 ||
		resumed.Outcomes["skipped"] != 1 || resumed.Published != 0 || resumed.FileSHA256 != first.FileSHA256 {
		t.Fatalf("unexpected resume report: %+v (%v)", resumed, err)
	}
	opening, translation := store.items[100], store.items[101]
	if opening.GroupKey == "" || opening.GroupKey != translation.GroupKey || translation.Draft.Locale != "uk" || len(opening.Draft.Values) != 1 ||
		opening.Draft.Values[0].Integer == nil || *opening.Draft.Values[0].Integer != 2026 {
		t.Fatalf("source groups or scalar ACF value not mapped")
	}
	opts.Publish = true
	cutover, err := run(wxr)
	if err != nil || cutover.Published != 1 || store.items[100].PublishPath != "/en/library-opening" || store.items[102].PublishPath != "" {
		t.Fatalf("public policy was not limited to explicitly approved source-public records: %+v (%v)", cutover, err)
	}
	changed := bytes.ReplaceAll(wxr, []byte("Opening &amp; hours"), []byte("Updated opening"))
	updated, err := run(changed)
	if err != nil || updated.Outcomes["updated"] != 1 || updated.Published != 1 || updated.FileSHA256 == first.FileSHA256 {
		t.Fatalf("changed source did not update once: %+v (%v)", updated, err)
	}
	store.edited = 100
	conflict, err := run(changed)
	if !errors.Is(err, ErrUnreconciled) || !conflict.Complete || conflict.Outcomes["conflict"] != 1 {
		t.Fatalf("target edits were not surfaced: %+v (%v)", conflict, err)
	}
	if !bytes.Contains(opening.Draft.Body, []byte("wordpress.source")) || !bytes.Contains(opening.Draft.Body, []byte("old_widget")) ||
		bytes.Contains(store.items[102].Draft.Body, []byte("synthetic-unimported-source-password")) {
		t.Fatal("unsupported source payload or source-password handling is wrong")
	}
	renderer, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	var html bytes.Buffer
	if err := renderer.Render(&html, rendering.Page{Body: opening.Draft.Body}); err != nil {
		t.Fatal(err)
	}
	page := html.String()
	for _, text := range []string{"Opening &amp; hours", "&lt;script&gt; is plain text."} {
		if !strings.Contains(page, text) {
			t.Fatalf("missing rendered static content %q", text)
		}
	}
	for _, text := range []string{"<script>", "old_widget", "Unmigrated SEO override"} {
		if strings.Contains(page, text) {
			t.Fatalf("rendered inert WordPress source %q", text)
		}
	}
}

func TestWordPressPreflight(t *testing.T) {
	wxr, acf, mapping := fixture(t)
	store := newFakeTarget(mapping)
	mapping.Items["102"] = ItemMapping{PublishPath: "/en/%6cibrary-opening/"}
	result, err := Apply(t.Context(), store, bytes.NewReader(wxr), bytes.NewReader(acf), mapping, Options{SiteID: uuid.New(), ActorID: uuid.New()})
	if err == nil || len(store.items) != 0 || result.Complete {
		t.Fatalf("conflicting approved routes were written: %+v (%v)", result, err)
	}
	for _, invalid := range [][]byte{
		append([]byte(`<!DOCTYPE rss SYSTEM "https://wordpress.invalid/external">`), wxr...),
		bytes.Replace(wxr, []byte("<wp:post_id>101</wp:post_id>"), []byte("<wp:post_id>100</wp:post_id>"), 1),
		bytes.Replace(wxr, []byte("<wp:wxr_version>1.2</wp:wxr_version>"), []byte("<wp:wxr_version>1.0</wp:wxr_version>"), 1),
	} {
		if _, err := Inspect(bytes.NewReader(invalid), nil); err == nil {
			t.Fatal("accepted invalid or ambiguous WXR input")
		}
	}
}

func fixture(t *testing.T) ([]byte, []byte, Mapping) {
	t.Helper()
	read := func(name string) []byte {
		t.Helper()
		raw, err := os.ReadFile("../../testdata/wordpress/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	mapping, err := ReadMapping(bytes.NewReader(read("mapping.json")))
	if err != nil {
		t.Fatal(err)
	}
	return read("export.xml"), read("acf.json"), mapping
}

type fakeTarget struct {
	field     uuid.UUID
	postType  uuid.UUID
	items     map[int64]storage.WordPressImportInput
	interrupt int64
	edited    int64
}

func newFakeTarget(mapping Mapping) *fakeTarget {
	return &fakeTarget{field: mapping.Types["post"].Fields["field_year"].FieldID, items: map[int64]storage.WordPressImportInput{}}
}

func (f *fakeTarget) TypeSchemaStatus(_ context.Context, _ uuid.UUID, typeID uuid.UUID) (storage.TypeSchemaStatus, error) {
	definition := storage.TypeDefinition{Fields: []storage.FieldDefinition{{ID: f.field, Kind: "integer"}}}
	if typeID == f.postType {
		definition.Namespace, definition.Key = "core", "post"
	}
	return storage.TypeSchemaStatus{Definition: definition}, nil
}

func (f *fakeTarget) ImportWordPressItem(_ context.Context, in storage.WordPressImportInput) (storage.WordPressImportResult, error) {
	if in.ExternalID == f.interrupt {
		return storage.WordPressImportResult{}, context.Canceled
	}
	if in.ExternalID == f.edited {
		return storage.WordPressImportResult{}, storage.ErrImportEdited
	}
	prior, exists := f.items[in.ExternalID]
	result := storage.WordPressImportResult{Action: "created", Published: in.PublishPath != ""}
	if exists && prior.Fingerprint == in.Fingerprint {
		result.Action = "unchanged"
		result.Published = in.PublishPath != "" && prior.PublishPath != in.PublishPath
	} else if exists {
		result.Action = "updated"
	}
	f.items[in.ExternalID] = in
	return result, nil
}
