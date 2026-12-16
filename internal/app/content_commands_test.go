package app

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestContentDraftCommandsValidateLayoutFlag(t *testing.T) {
	path := filepath.Join(t.TempDir(), "draft.json")
	if err := os.WriteFile(path, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"create", "save"} {
		err := contentCommand(io.Discard).Run(t.Context(), []string{"content", name, "--file", path, "--layout", "../brief"})
		if err == nil || !strings.Contains(err.Error(), "layout must be a lowercase layout key") {
			t.Errorf("%s accepted an invalid layout or reached storage: %v", name, err)
		}
	}
}

func TestContentChangeCommandsRejectUnknownFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "change.json")
	if err := os.WriteFile(path, []byte(`{"unknown":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"trash", "restore-trash", "transfer-owner"} {
		err := contentCommand(io.Discard).Run(t.Context(), []string{"content", name, "--file", path})
		if err == nil || !strings.Contains(err.Error(), `unknown field "unknown"`) {
			t.Errorf("%s did not validate its input before storage: %v", name, err)
		}
	}
}

func TestReadContentInput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "input.json")
	writeInput := func(value string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeInput(`{
		"expected_version": 9,
		"body": {"number": 9007199254740993},
		"values": [
			{"field_id":"019ab080-0000-7000-8000-000000000001", "value_id":"019ab080-0000-7000-8000-000000000002", "parent_value_id":"019ab080-0000-7000-8000-000000000003", "decimal_value":"12345678901234567890123456.123456789012"},
			{"json_value":{"number":9007199254740993}}
		]
	}`)
	input, err := readContentInput[saveDraftContentInput](path)
	if err != nil {
		t.Fatal(err)
	}
	if input.ExpectedVersion != 9 || string(input.Body) != `{"number": 9007199254740993}` || len(input.Values) != 2 {
		t.Fatalf("saved input decoded incorrectly: %+v", input)
	}
	value := input.Values[0]
	if value.FieldID != uuid.MustParse("019ab080-0000-7000-8000-000000000001") ||
		value.ID != uuid.MustParse("019ab080-0000-7000-8000-000000000002") ||
		value.ParentID == nil || *value.ParentID != uuid.MustParse("019ab080-0000-7000-8000-000000000003") ||
		value.Decimal == nil || *value.Decimal != "12345678901234567890123456.123456789012" ||
		string(input.Values[1].JSON) != `{"number":9007199254740993}` {
		t.Fatalf("field values lost their identifiers or precision: %+v", input.Values)
	}
	for _, bad := range []string{`null`, `[]`, `{} {}`, `{"editorId":"unexpected"}`, `{"values":[{"unknown":1}]}`, `{"values":[{"decimal_value":1.23}]}`} {
		writeInput(bad)
		if _, err := readContentInput[saveDraftContentInput](path); err == nil {
			t.Errorf("accepted invalid content input %s", bad)
		}
	}
}

func TestContentDraftFileFeaturedImage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "draft.json")
	version := uuid.New()
	clear := uuid.Nil
	for _, tc := range []struct {
		name, input string
		want        *uuid.UUID
		reject      bool
	}{
		{name: "omitted", input: `{"title":"Guide"}`},
		{name: "clear", input: `{"title":"Guide","featured_image_version_id":null}`, want: &clear},
		{name: "select", input: `{"title":"Guide","featured_image_version_id":"` + version.String() + `"}`, want: &version},
		{name: "zero", input: `{"featured_image_version_id":"00000000-0000-0000-0000-000000000000"}`, reject: true},
		{name: "malformed", input: `{"featured_image_version_id":"invalid"}`, reject: true},
		{name: "non-string", input: `{"featured_image_version_id":1}`, reject: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.input), 0o600); err != nil {
				t.Fatal(err)
			}
			create, createErr := readContentInput[createDraftContentInput](path)
			save, saveErr := readContentInput[saveDraftContentInput](path)
			if tc.reject {
				if createErr == nil || saveErr == nil {
					t.Fatalf("accepted invalid input: create %v, save %v", createErr, saveErr)
				}
				return
			}
			if createErr != nil || saveErr != nil || create.Title != "Guide" || save.Title != "Guide" {
				t.Fatalf("input failed to decode: create %v, save %v", createErr, saveErr)
			}
			for _, got := range []*uuid.UUID{create.FeaturedImage.VersionID, save.FeaturedImage.VersionID} {
				if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
					t.Fatalf("featured image selection got %v, want %v", got, tc.want)
				}
			}
		})
	}
}
