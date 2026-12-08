package importer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type offlineAttachmentTarget struct {
	attachmentTarget
	order []int64
}

func (f *offlineAttachmentTarget) ImportWordPressItem(ctx context.Context, in storage.WordPressImportInput) (storage.WordPressImportResult, error) {
	f.order = append(f.order, in.ExternalID)
	return f.fakeTarget.ImportWordPressItem(ctx, in)
}

func TestOfflineAttachmentsAndPostObjectOrder(t *testing.T) {
	const schema = `{"key":"group_sample","fields":[
		{"key":"field_gallery","name":"gallery","type":"gallery"},
		{"key":"field_image","name":"image","type":"image"},
		{"key":"field_related","name":"related","type":"post_object"}]}`
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New(), FeaturedImages: true}
	definition := storage.TypeDefinition{SiteID: opts.SiteID, TypeID: uuid.New(), Namespace: "test", Key: "articles", Label: "Articles"}
	compiled, err := CompileACFWithOptions(strings.NewReader(schema), definition, ACFCompileOptions{MapAttachments: true, MapPostObjects: true})
	if err != nil {
		t.Fatal(err)
	}
	version, manual := uuid.New(), uuid.New()
	mapping := Mapping{
		SourceKey: "offline", Types: map[string]TypeMapping{"post": {TypeID: definition.TypeID, Locale: "en", Fields: compiled.Fields}},
		Attachments: map[string]uuid.UUID{"43": manual, "44": manual},
	}
	target := &offlineAttachmentTarget{attachmentTarget: attachmentTarget{
		nestedFixtureTarget: nestedFixtureTarget{fakeTarget: fakeTarget{items: map[int64]storage.WordPressImportInput{}}, definition: compiled.Definition},
		versionSites:        map[uuid.UUID]uuid.UUID{manual: opts.SiteID},
		contentType:         "image/png",
	}}
	calls := 0
	opts.ImportAttachment = func(_ context.Context, id int64, path string) (storage.PrivateFileVersion, bool, error) {
		if id != 42 || path != "2026/07/original.png" {
			t.Fatalf("unexpected attachment source: %d %q", id, path)
		}
		calls++
		return storage.PrivateFileVersion{ID: version, ContentType: "image/png"}, calls == 1, nil
	}
	wxr := offlineWXR(
		offlineItem(1, "post", offlineMeta("gallery", "a:2:{i:0;i:42;i:1;i:44;}")+offlineMeta("image", "42")+offlineMeta("related", "2")+offlineMeta("_thumbnail_id", "42")),
		offlineItem(2, "post", offlineMeta("image", "44")+offlineMeta("_thumbnail_id", "44")),
		offlineItem(42, "attachment", offlineMeta("_wp_attached_file", "2026/07/original.png")),
		offlineItem(43, "attachment", offlineMeta("_wp_attached_file", "../must-not-read.png")),
	)
	apply := func(input string) (Report, error) {
		return Apply(t.Context(), target, strings.NewReader(input), strings.NewReader(schema), mapping, opts)
	}
	if _, err := apply(strings.TrimSuffix(wxr, "</rss>")); err == nil || calls != 0 || len(target.order) != 0 {
		t.Fatalf("incomplete export performed target writes: calls=%d, order=%v, err=%v", calls, target.order, err)
	}
	report, err := apply(wxr)
	if err != nil || !report.Complete || calls != 1 || report.Outcomes["created"] != 2 ||
		report.Attachments.Outcomes["imported"] != 1 || report.Attachments.Outcomes["mapped"] != 1 || !slices.Equal(target.order, []int64{2, 1}) {
		t.Fatalf("unexpected offline materialization: %+v, order=%v, err=%v", report, target.order, err)
	}
	for id, want := range map[int64]uuid.UUID{1: version, 2: manual} {
		featured := target.items[id].Draft.FeaturedImageVersionID
		if featured == nil || *featured != want {
			t.Fatalf("post %d did not pin the expected featured image", id)
		}
		image := compiled.Fields["field_image"].FieldID
		values := target.items[id].Draft.Values
		if !slices.ContainsFunc(values, func(value storage.FieldValue) bool {
			return value.FieldID == image && value.Reference != nil && *value.Reference == want
		}) {
			t.Fatalf("post %d did not pin the expected version", id)
		}
	}
	var gallery []uuid.UUID
	for _, value := range target.items[1].Draft.Values {
		if value.FieldID == compiled.Fields["field_gallery"].FieldID && value.Reference != nil {
			gallery = append(gallery, *value.Reference)
		}
	}
	if !slices.Equal(gallery, []uuid.UUID{version, manual}) {
		t.Fatal("offline and explicitly mapped images did not form one ordered gallery")
	}
	report, err = apply(wxr)
	if err != nil || report.Attachments.Outcomes["unchanged"] != 1 || report.Outcomes["unchanged"] != 2 {
		t.Fatalf("unexpected resume report: %+v, err=%v", report, err)
	}

	target.order = nil
	opts.ImportAttachment = func(context.Context, int64, string) (storage.PrivateFileVersion, bool, error) {
		return storage.PrivateFileVersion{ID: uuid.New(), ContentType: "application/pdf"}, true, nil
	}
	for _, tc := range []struct{ key, counter string }{
		{"image", "acf_attachment_type_mismatch"},
		{"_thumbnail_id", "featured_image_type_mismatch"},
	} {
		cycle := offlineWXR(
			offlineItem(1, "post", offlineMeta(tc.key, "42")+offlineMeta("related", "2")),
			offlineItem(2, "post", offlineMeta("related", "1")),
			offlineItem(42, "attachment", offlineMeta("_wp_attached_file", "2026/07/not-an-image.pdf")),
		)
		report, err = apply(cycle)
		if !errors.Is(err, ErrUnreconciled) || len(target.order) != 0 || report.Outcomes["conflict"] != 2 ||
			report.Inventory.Unsupported[tc.counter] != 1 {
			t.Fatalf("%s type mismatch did not stop the entire post-object cycle: %+v, order=%v, err=%v", tc.key, report, target.order, err)
		}
	}
}

func TestOfflineAttachmentFailures(t *testing.T) {
	const unavailable = "D:/operator/uploads/private.pdf"
	fatal := errors.New("database unavailable")
	for _, tc := range []struct {
		name, metadata, outcome string
		loadErr                 error
		calls                   int
	}{
		{name: "URL only", outcome: "rejected"},
		{name: "repeated metadata", metadata: offlineMeta("_wp_attached_file", "a.png") + offlineMeta("_wp_attached_file", "a.png"), outcome: "rejected"},
		{name: "traversal", metadata: offlineMeta("_wp_attached_file", "a/../b.png"), outcome: "rejected"},
		{name: "Windows path", metadata: offlineMeta("_wp_attached_file", unavailable), outcome: "rejected"},
		{name: "control character", metadata: offlineMeta("_wp_attached_file", "a\nb.png"), outcome: "rejected"},
		{name: "long UTF-8 name", metadata: offlineMeta("_wp_attached_file", strings.Repeat("é", 128)+".png"), outcome: "rejected"},
		{name: "missing", metadata: offlineMeta("_wp_attached_file", "a.png"), loadErr: fmt.Errorf("%w: %s", ErrOfflineAttachmentMissing, unavailable), outcome: "missing", calls: 1},
		{name: "size", metadata: offlineMeta("_wp_attached_file", "a.png"), loadErr: fmt.Errorf("%w: %s", ErrOfflineAttachmentSize, unavailable), outcome: "rejected", calls: 1},
		{name: "changed", metadata: offlineMeta("_wp_attached_file", "a.png"), loadErr: storage.ErrConflict, outcome: "conflict", calls: 1},
		{name: "infrastructure", metadata: offlineMeta("_wp_attached_file", "a.png"), loadErr: fatal, calls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mapping := Mapping{SourceKey: "offline", Types: map[string]TypeMapping{"post": {TypeID: uuid.New(), Locale: "en"}}}
			target := newFakeTarget(mapping)
			opts := Options{SiteID: uuid.New(), ActorID: uuid.New()}
			calls := 0
			opts.ImportAttachment = func(context.Context, int64, string) (storage.PrivateFileVersion, bool, error) {
				calls++
				return storage.PrivateFileVersion{}, false, tc.loadErr
			}
			wx := offlineWXR(offlineItem(1, "post", ""), offlineItem(2, "attachment", tc.metadata))
			report, err := Apply(t.Context(), target, strings.NewReader(wx), nil, mapping, opts)
			if calls != tc.calls {
				t.Fatalf("unexpected loader calls: %d", calls)
			}
			if tc.loadErr == fatal {
				if !errors.Is(err, fatal) || report.Complete || len(target.items) != 0 {
					t.Fatalf("infrastructure failure did not stop articles: %+v, err=%v", report, err)
				}
				return
			}
			if !errors.Is(err, ErrUnreconciled) || !report.Complete || len(target.items) != 1 ||
				report.Attachments.Outcomes[tc.outcome] != 1 || strings.Contains(report.Attachments.Details[0].Reason, unavailable) {
				t.Fatalf("attachment issue did not allow independent progress: %+v, err=%v", report, err)
			}
			if errors.Is(tc.loadErr, ErrOfflineAttachmentSize) && (!errors.Is(tc.loadErr, ErrOfflineAttachmentRejected) ||
				report.Attachments.Details[0].Reason != ErrOfflineAttachmentSize.Error()) {
				t.Fatalf("fixed size rejection was lost: %q", report.Attachments.Details[0].Reason)
			}
		})
	}
}

func TestOfflineAttachmentSelectiveIndex(t *testing.T) {
	path := "2026/family-👨‍👩‍👦.png"
	wxr := offlineWXR(offlineItem(1, "post", ""), offlineItem(2, "attachment", offlineMeta("_wp_attached_file", path)))
	index := wxrItemIndex{attachmentsOnly: true, splitAttachments: true}
	input := strings.NewReader(wxr)
	if err := scanIndexedWXR(input, nil, nil, nil, &index); err != nil {
		t.Fatal(err)
	}
	if len(index.items) != 1 || len(index.order) != 0 || !slices.Equal(index.attachmentOrder, []int64{2}) {
		t.Fatalf("offline-only scan did not index attachments selectively: %+v", index)
	}
	item, err := index.read(input, 2)
	if err != nil || item.Type != "attachment" || len(item.Meta) != 1 {
		t.Fatalf("attachment index selected the wrong item: %+v, err=%v", item, err)
	}
	if got, reason := offlineAttachmentPath(item); got != path || reason != "" {
		t.Fatalf("normal Unicode path changed: %q, reason=%q", got, reason)
	}
}

func TestOfflineAttachmentFailureDetailsRetainedBeforeFatalError(t *testing.T) {
	wxrItems := make([]string, 0, maxReportDetails+4)
	for id := int64(1); id <= maxReportDetails+1; id++ {
		wxrItems = append(wxrItems, offlineItem(id, "attachment", offlineMeta("_wp_attached_file", "success.png")))
	}
	for index, name := range []string{"missing.png", "rejected.png", "fatal.png"} {
		wxrItems = append(wxrItems, offlineItem(int64(maxReportDetails+2+index), "attachment", offlineMeta("_wp_attached_file", name)))
	}
	document := offlineWXR(wxrItems...)
	fatal := errors.New("filesystem unavailable")
	check := func(path string) error {
		switch path {
		case "missing.png":
			return ErrOfflineAttachmentMissing
		case "rejected.png":
			return ErrOfflineAttachmentSize
		case "fatal.png":
			return fatal
		default:
			return nil
		}
	}
	assertReceipt := func(t *testing.T, got *AttachmentReport, err error, success string) {
		t.Helper()
		if !errors.Is(err, fatal) || got == nil {
			t.Fatalf("fatal return lost the partial report: %v", err)
		}
		if len(got.Details) != maxReportDetails || got.OmittedDetails != 3 || got.Outcomes[success] != maxReportDetails+1 ||
			got.Outcomes["missing"] != 1 || got.Outcomes["rejected"] != 1 {
			t.Fatalf("wrong partial counts: outcomes=%v details=%d omitted=%d", got.Outcomes, len(got.Details), got.OmittedDetails)
		}
		for i, detail := range got.Details[:maxReportDetails-2] {
			if detail.ExternalID != int64(i+1) || detail.Outcome != success {
				t.Fatalf("early detail %d is out of order: %+v", i, detail)
			}
		}
		failed := got.Details[maxReportDetails-2:]
		if failed[0].ExternalID != maxReportDetails+2 || failed[0].Outcome != "missing" ||
			failed[1].ExternalID != maxReportDetails+3 || failed[1].Outcome != "rejected" {
			t.Fatalf("late failures were omitted or reordered: %+v", failed)
		}
	}
	t.Run("inventory", func(t *testing.T) {
		info, err := InspectWithUploads(strings.NewReader(document), nil, check)
		assertReceipt(t, info.Uploads, err, "available")
	})
	t.Run("apply", func(t *testing.T) {
		mapping := Mapping{SourceKey: "offline", Types: map[string]TypeMapping{"post": {TypeID: uuid.New(), Locale: "en"}}}
		opts := Options{SiteID: uuid.New(), ActorID: uuid.New()}
		opts.ImportAttachment = func(_ context.Context, _ int64, path string) (storage.PrivateFileVersion, bool, error) {
			return storage.PrivateFileVersion{ID: uuid.New()}, true, check(path)
		}
		report, err := Apply(t.Context(), newFakeTarget(mapping), strings.NewReader(document), nil, mapping, opts)
		if report.Complete {
			t.Fatal("fatal run reported complete")
		}
		assertReceipt(t, report.Attachments, err, "imported")
	})
}

func offlineWXR(items ...string) string {
	return `<rss xmlns:wp="http://wordpress.org/export/1.2/"><channel><wp:wxr_version>1.2</wp:wxr_version>` +
		strings.Join(items, "") + "</channel></rss>"
}

func offlineItem(id int64, kind, metadata string) string {
	return fmt.Sprintf(`<item><title>Fixture %d</title><wp:post_id>%d</wp:post_id><wp:post_type>%s</wp:post_type>
		<wp:status>draft</wp:status><wp:attachment_url>https://invalid.example/untrusted.png</wp:attachment_url>%s</item>`, id, id, kind, metadata)
}

func offlineMeta(key, value string) string {
	return fmt.Sprintf(`<wp:postmeta><wp:meta_key>%s</wp:meta_key><wp:meta_value>%s</wp:meta_value></wp:postmeta>`, key, value)
}
