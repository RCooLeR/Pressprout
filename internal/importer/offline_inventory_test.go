package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const offlineInventoryHeader = `<rss xmlns:wp="http://wordpress.org/export/1.2/"><channel><wp:wxr_version>1.2</wp:wxr_version>`
const offlineInventoryFooter = `</channel></rss>`

func inventoryAttachment(id int, path string) string {
	return fmt.Sprintf(`<item><wp:post_id>%d</wp:post_id><wp:post_type>attachment</wp:post_type>
		<wp:attachment_url>https://invalid.example/not-used</wp:attachment_url>
		<wp:postmeta><wp:meta_key>_wp_attached_file</wp:meta_key><wp:meta_value>%s</wp:meta_value></wp:postmeta></item>`, id, path)
}

func TestInspectWithUploads(t *testing.T) {
	input := offlineInventoryHeader + inventoryAttachment(1, "2026/available.png") + inventoryAttachment(2, "2026/missing.png") +
		inventoryAttachment(3, "2026/unreadable.png") + inventoryAttachment(4, "../escape.png") + offlineInventoryFooter
	var checked []string
	check := func(path string) error {
		checked = append(checked, path)
		switch path {
		case "2026/missing.png":
			return &fs.PathError{Op: "open", Path: "redacted-missing", Err: fs.ErrNotExist}
		case "2026/unreadable.png":
			return fmt.Errorf("redacted-unreadable: %w", ErrOfflineAttachmentNotRegular)
		}
		return nil
	}
	got, err := InspectWithUploads(strings.NewReader(input), nil, check)
	if !errors.Is(err, ErrUnreconciled) || got.Items != 4 || got.Uploads == nil {
		t.Fatalf("inventory: %+v, %v", got, err)
	}
	if !slices.Equal(checked, []string{"2026/available.png", "2026/missing.png", "2026/unreadable.png"}) {
		t.Fatalf("checked paths: %v", checked)
	}
	want := &AttachmentReport{
		Outcomes: map[string]int{"available": 1, "missing": 1, "rejected": 2},
		Details: []AttachmentResult{
			{ExternalID: 1, Outcome: "available"},
			{ExternalID: 2, Outcome: "missing", Reason: ErrOfflineAttachmentMissing.Error()},
			{ExternalID: 3, Outcome: "rejected", Reason: ErrOfflineAttachmentNotRegular.Error()},
			{ExternalID: 4, Outcome: "rejected", Reason: "_wp_attached_file must be a nonempty uploads-relative slash path"},
		},
	}
	if !reflect.DeepEqual(got.Uploads, want) {
		t.Fatalf("attachment report: %+v", got.Uploads)
	}
	plain, err := Inspect(strings.NewReader(input), nil)
	if err != nil {
		t.Fatal(err)
	}
	withoutCheck, err := InspectWithUploads(strings.NewReader(input), nil, nil)
	if err != nil || !reflect.DeepEqual(plain, withoutCheck) {
		t.Fatalf("nil checker: %+v, %v", withoutCheck, err)
	}
	encoded, err := json.Marshal(withoutCheck)
	if err != nil || strings.Contains(string(encoded), `"uploads"`) {
		t.Fatalf("nil checker receipt: %s, %v", encoded, err)
	}
}

func TestInspectWithUploadsStructuralAndCheckerErrors(t *testing.T) {
	duplicate := offlineInventoryHeader + inventoryAttachment(1, "a.png") + inventoryAttachment(1, "b.png")
	missing := func(string) error { return ErrOfflineAttachmentMissing }
	info, err := InspectWithUploads(strings.NewReader(duplicate+offlineInventoryFooter), nil, missing)
	want := []DuplicatePostID{{PostID: 1, FirstRecord: 1, RepeatedRecord: 2}}
	if !errors.Is(err, ErrDuplicatePostIDs) || !errors.Is(err, ErrUnreconciled) ||
		!slices.Equal(info.DuplicatePostIDExamples, want) || info.Uploads.Outcomes["missing"] != 2 {
		t.Fatalf("duplicate receipt: %+v, %v", info, err)
	}
	if _, err := InspectWithUploads(strings.NewReader(duplicate), nil, missing); err == nil ||
		errors.Is(err, ErrDuplicatePostIDs) || errors.Is(err, ErrUnreconciled) {
		t.Fatalf("incomplete export: %v", err)
	}
	for _, failure := range []error{context.Canceled, errors.New("uploads filesystem offline")} {
		checked := 0
		_, err := InspectWithUploads(strings.NewReader(duplicate+offlineInventoryFooter), nil, func(string) error {
			checked++
			return failure
		})
		if !errors.Is(err, failure) || checked != 1 {
			t.Fatalf("checker failure: %v, %d paths checked", err, checked)
		}
	}
}
