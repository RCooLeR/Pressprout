package importer

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type attachmentTarget struct {
	nestedFixtureTarget
	versionSites map[uuid.UUID]uuid.UUID
	contentType  string
}

func (f *attachmentTarget) EditorialMediaSummaries(_ context.Context, site uuid.UUID, versions []uuid.UUID, includePrivate bool) ([]storage.EditorialMediaVersion, error) {
	var found []storage.EditorialMediaVersion
	for _, version := range versions {
		if includePrivate && f.versionSites[version] == site {
			found = append(found, storage.EditorialMediaVersion{VersionID: version, DetectedType: f.contentType})
		}
	}
	return found, nil
}

func TestACFAttachmentMapping(t *testing.T) {
	const image = `{"key":"field_image","name":"image","type":"image"}`
	const file = `{"key":"field_file","name":"file","type":"file"}`
	const absent = `{"key":"field_absent","name":"absent","type":"file"}`
	const wxr = `<rss version="2.0" xmlns:wp="http://wordpress.org/export/1.2/"><channel>
		<wp:wxr_version>1.2</wp:wxr_version><item><title>Attachment fixture</title><wp:post_id>1</wp:post_id>
		<wp:post_type>post</wp:post_type><wp:status>draft</wp:status><wp:post_name>attachment-fixture</wp:post_name>%s</item></channel></rss>`
	meta := func(key, value string) string {
		return fmt.Sprintf(`<wp:postmeta><wp:meta_key>%s</wp:meta_key><wp:meta_value>%s</wp:meta_value></wp:postmeta>`, key, value)
	}
	for _, scenario := range []string{"flat", "nested"} {
		t.Run(scenario, func(t *testing.T) {
			fields, prefix, values := image+","+file+","+absent, "", ""
			if scenario == "nested" {
				fields = `{"key":"field_details","name":"details","type":"group","sub_fields":[` + fields + `]}`
				prefix, values = "details_", meta("_details", "field_details")
			}
			schema := `{"key":"group_sample","fields":[` + fields + `]}`
			opts := Options{SiteID: uuid.New(), ActorID: uuid.New()}
			definition := storage.TypeDefinition{SiteID: opts.SiteID, TypeID: uuid.New(), Namespace: "synthetic", Key: "resources", Label: "Resources"}
			old, err := CompileACF(strings.NewReader(schema), definition)
			if err != nil || old.Review.Unsupported["image"] != 1 || old.Review.Unsupported["file"] != 2 {
				t.Fatalf("default attachment review changed: %v, %v", old.Review, err)
			}
			compiled, err := CompileACFWithOptions(strings.NewReader(schema), definition, ACFCompileOptions{MapAttachments: true})
			if err != nil || compiled.Fields["field_image"].Kind != "reference" || compiled.Review.Unsupported["file"] != 0 {
				t.Fatalf("opt-in attachment compilation failed: %v", err)
			}
			for _, field := range compiled.Definition.Fields {
				if field.Public {
					t.Fatal("import compilation enabled public disclosure")
				}
				if acfAttachment(field.Key) && field.ReferenceEditor != field.Key {
					t.Fatal("image or file field lost its typed version picker")
				}
			}
			values += meta(prefix+"image", "42") + meta(prefix+"file", "")
			input := fmt.Sprintf(wxr, values)
			version := uuid.New()
			mapping := Mapping{SourceKey: "attachment-fixture", Types: map[string]TypeMapping{"post": {TypeID: definition.TypeID, Locale: "en", Fields: compiled.Fields}}}
			target := &attachmentTarget{nestedFixtureTarget: nestedFixtureTarget{fakeTarget: fakeTarget{items: map[int64]storage.WordPressImportInput{}}, definition: compiled.Definition},
				versionSites: map[uuid.UUID]uuid.UUID{version: uuid.New()}}
			apply := func(data string) (Report, error) {
				return Apply(t.Context(), target, strings.NewReader(data), strings.NewReader(schema), mapping, opts)
			}
			review, err := apply(input)
			if !errors.Is(err, ErrUnreconciled) || review.Outcomes["conflict"] != 1 || review.Inventory.Unsupported["acf_unmapped_attachments"] != 1 || len(target.items) != 0 {
				t.Fatalf("unmapped positive ID did not stop materialization: %+v, %v", review.Outcomes, err)
			}
			mapping.Attachments = map[string]uuid.UUID{"42": version}
			if _, err := apply(input); !errors.Is(err, storage.ErrNotFound) || len(target.items) != 0 {
				t.Fatalf("foreign version did not stop the entire run: %v", err)
			}
			target.versionSites[version] = opts.SiteID
			target.contentType = "application/pdf"
			if review, err := apply(input); !errors.Is(err, ErrUnreconciled) || review.Inventory.Unsupported["acf_attachment_type_mismatch"] != 1 || len(target.items) != 0 {
				t.Fatalf("wrong image version type was accepted: %+v, %v", review.Outcomes, err)
			}
			target.contentType = "image/png"
			if _, err := apply(strings.Replace(input, ">42<", ">https://invalid.example/a.png<", 1)); !errors.Is(err, ErrUnreconciled) || len(target.items) != 0 {
				t.Fatalf("non-ID attachment metadata was accepted: %v", err)
			}
			if result, err := apply(input); err != nil || result.Outcomes["created"] != 1 {
				t.Fatalf("mapped version did not import: %v, %v", result.Outcomes, err)
			}
			got := map[uuid.UUID]storage.FieldValue{}
			for _, value := range target.items[1].Draft.Values {
				got[value.FieldID] = value
			}
			imageValue := got[compiled.Fields["field_image"].FieldID]
			fileValue := got[compiled.Fields["field_file"].FieldID]
			if imageValue.Reference == nil || *imageValue.Reference != version || fileValue.State != "null" || got[compiled.Fields["field_absent"].FieldID].ID != uuid.Nil ||
				(scenario == "nested") != (imageValue.ParentID != nil) {
				t.Fatal("mapped, explicitly empty, or absent attachment was not retained correctly")
			}
			if result, err := apply(input); err != nil || result.Outcomes["unchanged"] != 1 {
				t.Fatalf("attachment retry was not idempotent: %v, %v", result.Outcomes, err)
			}
		})
	}
}

func TestACFAttachmentMappingIDs(t *testing.T) {
	typ, version := uuid.New(), uuid.New()
	for _, attachments := range []string{
		fmt.Sprintf(`{"01":%q}`, version), fmt.Sprintf(`{"1":%q,"1":%q}`, version, uuid.New()), fmt.Sprintf(`{"1":%q}`, uuid.Nil),
	} {
		input := fmt.Sprintf(`{"source_key":"sample","types":{"post":{"type_id":%q,"locale":"en"}},"attachments":%s}`, typ, attachments)
		if _, err := ReadMapping(strings.NewReader(input)); err == nil {
			t.Fatalf("accepted ambiguous or invalid attachment mapping %s", attachments)
		}
	}
}

func TestACFAttachmentRestrictionsForReview(t *testing.T) {
	source := `{"key":"group_media","fields":[
		{"key":"field_photo","name":"photo","type":"image","library":"uploadedTo","mime_types":"png","min_width":40,"max_width":80},
		{"key":"field_file","name":"file","type":"file","min_size":"1","max_size":"5"},
		{"key":"field_unrestricted","name":"plain","type":"image","library":"all","min_size":0,"max_height":""}
	]}`
	def := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "test", Key: "media", Label: "Media"}
	got, err := CompileACFWithOptions(strings.NewReader(source), def, ACFCompileOptions{MapAttachments: true})
	if err != nil || got.Review.MediaRestrictionsForReview != 4 || len(got.Definition.Fields) != 3 {
		t.Fatalf("media restriction review: %+v, %v", got.Review, err)
	}
	for _, issue := range got.Issues {
		if issue.Category != "media_restriction" || issue.Path == "" {
			t.Fatalf("missing source path for media restriction: %+v", issue)
		}
	}
}
