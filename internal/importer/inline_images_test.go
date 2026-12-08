package importer

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestGutenbergInlineImagesReconcileVerifiedVersions(t *testing.T) {
	const first = `<!-- wp:image {"id":42,"sizeSlug":"large","linkDestination":"none"} -->
<figure class="wp-block-image size-large"><img src="https://unused.invalid/original.png" class="wp-image-42" alt="Tree &amp; stream"/><figcaption class="wp-element-caption">Pine &amp; cedar</figcaption></figure>
<!-- /wp:image -->`
	const second = `<!-- wp:core/image {"id":42} --><figure><img src="https://unused.invalid/preview.png" /></figure><!-- /wp:core/image -->`
	const text = `<!-- wp:paragraph --><p>Keep the native text ID.</p><!-- /wp:paragraph -->`
	source := first + text + second
	item := strings.Replace(offlineItem(1, "post", ""), "</item>",
		`<content:encoded xmlns:content="http://purl.org/rss/1.0/modules/content/"><![CDATA[`+source+`]]></content:encoded></item>`, 1)
	wxr := offlineWXR(item, offlineItem(42, "attachment", offlineMeta("_wp_attached_file", "2025/file.png")))
	mapping := Mapping{SourceKey: "inline-images", Types: map[string]TypeMapping{"post": {TypeID: uuid.New(), Locale: "en"}}}
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New()}
	target := &attachmentTarget{
		nestedFixtureTarget: nestedFixtureTarget{fakeTarget: *newFakeTarget(mapping)},
		versionSites:        map[uuid.UUID]uuid.UUID{},
		contentType:         "image/png",
	}
	apply := func() (Report, error) {
		t.Helper()
		return Apply(t.Context(), target, strings.NewReader(wxr), nil, mapping, opts)
	}
	store := func(action string) []content.Block {
		t.Helper()
		report, err := apply()
		if err != nil || report.Outcomes[action] != 1 {
			t.Fatalf("expected %s, got %+v (%v)", action, report, err)
		}
		if opts.InlineImages && (report.Inventory.Blocks["converted_inline_images"] != 2 || report.Inventory.Unsupported["inline_images_unconverted"] != 0) {
			t.Fatalf("unexpected image accounting: %+v", report.Inventory)
		}
		body := target.items[1].Draft.Body
		blocks, native, err := content.ParseBlocks(body)
		if !native || err != nil {
			t.Fatalf("invalid native document: %v", err)
		}
		encoded, err := json.Marshal(source)
		if err != nil || !strings.Contains(string(body), string(encoded)) {
			t.Fatal("original WordPress body was lost")
		}
		return blocks
	}
	legacy := store("created")
	if len(legacy) != 1 {
		t.Fatalf("legacy import materialized an image: %+v", legacy)
	}
	store("unchanged")
	opts.InlineImages = true
	offline := uuid.New()
	attempts := 0
	opts.ImportAttachment = func(_ context.Context, id int64, path string) (storage.PrivateFileVersion, bool, error) {
		if id != 42 || path != "2025/file.png" {
			t.Fatalf("wrong upload selected: %d %q", id, path)
		}
		attempts++
		if attempts == 1 {
			return storage.PrivateFileVersion{}, false, ErrOfflineAttachmentMissing
		}
		return storage.PrivateFileVersion{ID: offline, ContentType: "image/png"}, attempts == 2, nil
	}
	report, err := apply()
	if !errors.Is(err, ErrUnreconciled) || report.Outcomes["conflict"] != 1 ||
		report.Inventory.Unsupported["inline_image_unmapped"] != 2 || report.Attachments.Outcomes["missing"] != 1 {
		t.Fatalf("missing upload did not leave the article pending: %+v (%v)", report, err)
	}
	valid := store("updated")
	if len(valid) != 3 || valid[0].Type != "image" || valid[1].ID != legacy[0].ID || valid[2].Type != "image" ||
		valid[0].ID == valid[2].ID || valid[0].ImageVersionID != offline || valid[2].ImageVersionID != offline ||
		valid[0].Alt != "Tree & stream" || valid[0].Caption != "Pine & cedar" || valid[2].Alt != "" || valid[2].Caption != "" {
		t.Fatalf("did not preserve order, distinct block IDs, version pins and plain labels: %+v", valid)
	}
	store("unchanged")
	replacement := uuid.New()
	mapping.Attachments = map[string]uuid.UUID{"42": replacement}
	target.versionSites[replacement] = opts.SiteID
	target.contentType = "application/pdf"
	report, err = apply()
	if !errors.Is(err, ErrUnreconciled) || report.Outcomes["conflict"] != 1 ||
		report.Inventory.Unsupported["inline_image_type_mismatch"] != 2 || attempts != 3 {
		t.Fatalf("non-image explicit mapping did not take precedence: %+v (%v)", report, err)
	}
	target.contentType = "image/png"
	updated := store("updated")
	if len(updated) != 3 || updated[0].ID != valid[0].ID || updated[2].ID != valid[2].ID ||
		updated[0].ImageVersionID != replacement || updated[2].ImageVersionID != replacement {
		t.Fatalf("remapped version changed native identities or failed to update: %+v", updated)
	}
	store("unchanged")
}

func TestGutenbergInlineImageUnsupportedData(t *testing.T) {
	const image = `<figure><img src="https://unused.invalid/example.png"/></figure>`
	for _, tc := range []struct{ name, block, counter string }{
		{"without source ID", `<!-- wp:image -->` + image + `<!-- /wp:image -->`, "inline_image_missing_source_id"},
		{"custom width", `<!-- wp:image {"id":42,"width":"300px"} -->` + image + `<!-- /wp:image -->`, "inline_image_complex"},
		{"ambiguous source ID", `<!-- wp:image {"id":42,"id":43} -->` + image + `<!-- /wp:image -->`, "inline_image_complex"},
		{"linked image", `<!-- wp:image {"id":42} --><figure><a href="/article"><img/></a></figure><!-- /wp:image -->`, "inline_image_complex"},
		{"formatted caption", `<!-- wp:image {"id":42} --><figure><img/><figcaption><strong>caption</strong></figcaption></figure><!-- /wp:image -->`, "inline_image_complex"},
		{"conflicting class ID", `<!-- wp:image {"id":42} --><figure><img class="wp-image-43"/></figure><!-- /wp:image -->`, "inline_image_complex"},
		{"nested image", `<!-- wp:group --><!-- wp:image {"id":42} -->` + image + `<!-- /wp:image --><!-- /wp:group -->`, "inline_image_complex"},
		{"self closing", `<!-- wp:image {"id":42} /-->`, "inline_image_complex"},
		{"missing closing marker", `<!-- wp:image {"id":42} -->` + image, "inline_image_complex"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			counters := map[string]int{}
			inline := inlineImageConversion{
				attachments: map[string]verifiedAttachment{"42": {version: uuid.New(), image: true}},
				counters:    counters,
			}
			body, converted, inert, err := convertBody(uuid.New(), sourceItem{Body: tc.block}, &inline, nil, nil)
			if err != nil || converted != 0 || inert != 1 || inline.conflict != "" || counters[tc.counter] != 1 ||
				counters["inline_images_unconverted"] != 1 || !strings.Contains(string(body), "wordpress.source") {
				t.Fatalf("unsupported image was not accounted for and kept inert: %s, %v, %v", body, counters, err)
			}
		})
	}
}
