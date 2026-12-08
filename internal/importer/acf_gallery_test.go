package importer

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestACFGalleryImport(t *testing.T) {
	const gallery = `{"key":"field_gallery","name":"gallery","type":"gallery",
		"required":1,"min":"2","max":2,"return_format":"url","library":"uploadedTo","mime_types":"png"}`
	const sourceOrder = `a:2:{i:0;s:2:"42";i:1;i:43;}`
	const reverseOrder = `a:2:{i:0;i:43;i:1;i:42;}`
	for _, scenario := range []string{"flat", "nested"} {
		t.Run(scenario, func(t *testing.T) {
			fields, path, parentMeta := gallery, "gallery", ""
			if scenario == "nested" {
				fields = `{"key":"field_album","name":"album","type":"repeater","sub_fields":[` + fields + `]}`
				path = "album_0_gallery"
				parentMeta = offlineMeta("album", "2") + offlineMeta("album_1_gallery", sourceOrder)
			}
			schema := `{"key":"group_gallery","fields":[` + fields + `]}`
			opts := Options{SiteID: uuid.New(), ActorID: uuid.New()}
			def := storage.TypeDefinition{SiteID: opts.SiteID, TypeID: uuid.New(), Namespace: "test", Key: "album", Label: "Album"}
			old, err := CompileACF(strings.NewReader(schema), def)
			if err != nil || old.Review.Unsupported["gallery"] != 1 {
				t.Fatalf("default gallery support changed: %v", err)
			}
			compiled, err := CompileACFWithOptions(strings.NewReader(schema), def, ACFCompileOptions{MapAttachments: true})
			if err != nil {
				t.Fatal(err)
			}
			field := compiled.Definition.Fields[len(compiled.Definition.Fields)-1]
			if field.Kind != "reference" || field.ReferenceEditor != "image" || !field.ReferenceList || !field.Required ||
				field.MinRows != 2 || field.MaxRows != 2 || field.Public || compiled.Review.MediaRestrictionsForReview != 2 {
				t.Fatalf("wrong compiled gallery settings: %+v", field)
			}
			first, second := uuid.New(), uuid.New()
			mapping := Mapping{SourceKey: "gallery-test", Types: map[string]TypeMapping{"post": {TypeID: def.TypeID, Locale: "en", Fields: compiled.Fields}},
				Attachments: map[string]uuid.UUID{"42": first, "43": second, "44": first}}
			target := &attachmentTarget{nestedFixtureTarget: nestedFixtureTarget{
				fakeTarget: fakeTarget{items: map[int64]storage.WordPressImportInput{}}, definition: compiled.Definition},
				versionSites: map[uuid.UUID]uuid.UUID{first: opts.SiteID, second: opts.SiteID}, contentType: "image/png"}
			apply := func(id int64, metadata string) (Report, error) {
				wxr := offlineWXR(offlineItem(id, "post", parentMeta+metadata))
				return Apply(t.Context(), target, strings.NewReader(wxr), strings.NewReader(schema), mapping, opts)
			}
			for _, tc := range []struct{ name, metadata, counter string }{
				{"missing mapping", offlineMeta(path, `a:2:{i:0;i:42;i:1;i:99;}`), "acf_unmapped_attachments"},
				{"malformed", offlineMeta(path, `a:2:{i:0;i:42;i:2;i:43;}`), "acf_invalid_reference_lists"},
				{"missing value", offlineMeta("_"+path, "field_gallery"), "acf_invalid_reference_lists"},
				{"wrong key", offlineMeta(path, sourceOrder) + offlineMeta("_"+path, "field_other"), "acf_invalid_reference_lists"},
				{"duplicate ID", offlineMeta(path, `a:2:{i:0;i:42;i:1;i:42;}`), "acf_invalid_reference_lists"},
				{"duplicate version", offlineMeta(path, `a:2:{i:0;i:42;i:1;i:44;}`), "acf_invalid_reference_lists"},
				{"under minimum", offlineMeta(path, `a:1:{i:0;i:42;}`), "acf_invalid_reference_lists"},
				{"over maximum", offlineMeta(path, `a:3:{i:0;i:42;i:1;i:43;i:2;i:44;}`), "acf_invalid_reference_lists"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					report, err := apply(1, tc.metadata)
					if !errors.Is(err, ErrUnreconciled) || report.Inventory.Unsupported[tc.counter] != 1 || len(target.items) != 0 {
						t.Fatalf("invalid gallery was not held for review: %+v, %v", report.Outcomes, err)
					}
				})
			}
			target.contentType = "application/pdf"
			if report, err := apply(1, offlineMeta(path, sourceOrder)); !errors.Is(err, ErrUnreconciled) ||
				report.Inventory.Unsupported["acf_attachment_type_mismatch"] != 1 || len(target.items) != 0 {
				t.Fatal("non-image gallery created a draft")
			}
			target.contentType = "image/png"
			read := func(raw string) []storage.FieldValue {
				t.Helper()
				if _, err := apply(1, offlineMeta(path, raw)); err != nil {
					t.Fatal(err)
				}
				var values []storage.FieldValue
				for _, v := range target.items[1].Draft.Values {
					if v.FieldID == field.ID {
						values = append(values, v)
					}
				}
				return values
			}
			before, after := read(sourceOrder), read(reverseOrder)
			wantCount := 2
			if scenario == "nested" {
				wantCount = 4
			}
			if len(before) != wantCount || len(after) != wantCount {
				t.Fatal("gallery did not retain every selection")
			}
			if *before[0].Reference != first || *before[1].Reference != second || *after[0].Reference != second ||
				*after[1].Reference != first || before[0].ID != after[1].ID || before[1].ID != after[0].ID ||
				after[0].Ordinal != 0 || after[1].Ordinal != 1 {
				t.Fatal("reorder lost the pinned version, identity or ordinal")
			}
			if scenario == "nested" && (before[0].ParentID == nil || before[2].ParentID == nil ||
				*before[0].ParentID == *before[2].ParentID || before[0].ID == before[2].ID || before[2].ID != after[2].ID) {
				t.Fatal("gallery occurrence identities were not scoped to the parent row")
			}
		})
	}
}

func TestACFGalleryDatabaseContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || engine == "" || dsn == "" {
		t.Skip("gallery round-trip requires a configured disposable database")
	}
	ctx := t.Context()
	db, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const schema = `{"key":"group_album","fields":[{"key":"field_album","name":"album","type":"gallery","max":2}]}`
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New()}
	def := storage.TypeDefinition{SiteID: opts.SiteID, TypeID: uuid.New(), Namespace: "test", Key: "album", Label: "Album"}
	compiled, err := CompileACFWithOptions(strings.NewReader(schema), def, ACFCompileOptions{MapAttachments: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ProvisionType(ctx, compiled.Definition); err != nil {
		t.Fatal(err)
	}
	register := func(name, checksum string) uuid.UUID {
		t.Helper()
		version, err := db.RegisterPrivateFileVersion(ctx, opts.SiteID, storage.PrivateFileVersion{
			Name: name, Checksum: strings.Repeat(checksum, 64), Size: 1, ContentType: "image/png",
		})
		if err != nil {
			t.Fatal(err)
		}
		return version.ID
	}
	first, second := register("first.png", "1"), register("second.png", "2")
	mapping := Mapping{SourceKey: "gallery-contract", Types: map[string]TypeMapping{"post": {TypeID: def.TypeID, Locale: "en", Fields: compiled.Fields}},
		Attachments: map[string]uuid.UUID{"42": first, "43": second}}
	apply := func(id int64, raw, outcome string) {
		t.Helper()
		metadata := ""
		if raw != "" {
			metadata = offlineMeta("album", raw)
		}
		wxr := offlineWXR(offlineItem(id, "post", metadata))
		report, err := Apply(ctx, db, strings.NewReader(wxr), strings.NewReader(schema), mapping, opts)
		if err != nil || !report.Complete || report.Outcomes[outcome] != 1 {
			t.Fatalf("gallery import did not produce %q: %+v, %v", outcome, report.Outcomes, err)
		}
	}
	apply(1, `a:2:{i:0;s:2:"42";i:1;i:43;}`, "created")
	const reversed = `a:2:{i:0;i:43;i:1;s:2:"42";}`
	apply(1, reversed, "updated")
	apply(1, reversed, "unchanged")
	contentID := storage.WordPressContentID(opts.SiteID, mapping.SourceKey, 1)
	original, err := db.GetRevision(ctx, contentID, def.TypeID, 1)
	if err != nil || len(original.Values) != 2 {
		t.Fatalf("read original gallery: %v", err)
	}
	reordered, err := db.GetRevision(ctx, contentID, def.TypeID, 2)
	if err != nil || len(reordered.Values) != 2 {
		t.Fatalf("read reordered gallery: %v", err)
	}
	for ordinal, version := range []uuid.UUID{second, first} {
		value := reordered.Values[ordinal]
		if value.ID != original.Values[1-ordinal].ID || value.Reference == nil ||
			*value.Reference != version || value.Ordinal != int64(ordinal) {
			t.Fatalf("wrong gallery occurrence at ordinal %d", ordinal)
		}
	}
	for id, raw := range map[int64]string{2: "a:0:{}", 3: ""} {
		apply(id, raw, "created")
		snapshot, err := db.GetRevision(ctx, storage.WordPressContentID(opts.SiteID, mapping.SourceKey, id), def.TypeID, 1)
		if err != nil {
			t.Fatal(err)
		}
		if raw == "" && len(snapshot.Values) != 0 {
			t.Fatal("absent gallery materialized a value")
		}
		if raw != "" && (len(snapshot.Values) != 1 || snapshot.Values[0].State != "null" || snapshot.Values[0].Reference != nil) {
			t.Fatal("explicit empty gallery lost its null occurrence")
		}
	}
}
