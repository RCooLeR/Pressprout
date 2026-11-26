package importer

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestFeaturedImageMetadata(t *testing.T) {
	const thumbnail = "_thumbnail_id"
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New(), FeaturedImages: true}
	version := uuid.New()
	mapping := Mapping{SourceKey: "native-image", Types: map[string]TypeMapping{"post": {TypeID: uuid.New(), Locale: "en"}},
		Attachments: map[string]uuid.UUID{"42": version}}
	for _, tc := range []struct {
		name, meta, contentType, outcome, counter string
		selected                                  bool
	}{
		{name: "absent", outcome: "created"},
		{name: "zero", meta: offlineMeta(thumbnail, "0"), outcome: "created"},
		{name: "mapped image", meta: offlineMeta(thumbnail, "42"), contentType: "image/png", outcome: "created", selected: true},
		{name: "wrong MIME", meta: offlineMeta(thumbnail, "42"), contentType: "application/pdf", outcome: "conflict", counter: "featured_image_type_mismatch"},
		{name: "unmapped", meta: offlineMeta(thumbnail, "43"), outcome: "conflict", counter: "featured_image_unmapped"},
		{name: "duplicate", meta: offlineMeta(thumbnail, "0") + offlineMeta(thumbnail, "42"), outcome: "rejected", counter: "featured_image_ambiguous"},
		{name: "malformed", meta: offlineMeta(thumbnail, "042"), outcome: "rejected", counter: "featured_image_invalid"},
		{name: "empty", meta: offlineMeta(thumbnail, ""), outcome: "rejected", counter: "featured_image_invalid"},
		{name: "URL", meta: offlineMeta(thumbnail, "https://invalid.example/image.png"), outcome: "rejected", counter: "featured_image_invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := &attachmentTarget{
				nestedFixtureTarget: nestedFixtureTarget{fakeTarget: *newFakeTarget(mapping)},
				versionSites:        map[uuid.UUID]uuid.UUID{version: opts.SiteID},
				contentType:         tc.contentType,
			}
			input := offlineWXR(offlineItem(1, "post", tc.meta))
			report, err := Apply(t.Context(), target, strings.NewReader(input), nil, mapping, opts)
			if !report.Complete || report.Outcomes[tc.outcome] != 1 {
				t.Fatalf("unexpected report: %+v, %v", report, err)
			}
			if tc.counter != "" {
				if !errors.Is(err, ErrUnreconciled) || report.Inventory.Unsupported[tc.counter] != 1 || len(target.items) != 0 || report.Details[0].Reason == "" {
					t.Fatalf("invalid metadata was not reported for the article: %+v, %v", report, err)
				}
				return
			}
			got := target.items[1].Draft.FeaturedImageVersionID
			if err != nil || (got != nil) != tc.selected || (got != nil && *got != version) {
				t.Fatalf("wrong image selection: %v, %v", got, err)
			}
			if report.Inventory.Unsupported["featured_attachment_references"] != 0 {
				t.Fatalf("handled selection counted as unsupported: %+v", report.Inventory.Unsupported)
			}
			if !tc.selected {
				return
			}
			prior := target.items[1].Fingerprint
			next := uuid.New()
			target.versionSites[next] = opts.SiteID
			remapped := mapping
			remapped.Attachments = map[string]uuid.UUID{"42": next}
			report, err = Apply(t.Context(), target, strings.NewReader(input), nil, remapped, opts)
			updated := target.items[1]
			if err != nil || report.Outcomes["updated"] != 1 || updated.Fingerprint == prior ||
				updated.Draft.FeaturedImageVersionID == nil || *updated.Draft.FeaturedImageVersionID != next {
				t.Fatalf("new destination version was not reconciled: %+v, %v", report, err)
			}
		})
	}
}

func TestFeaturedImagesOptInPreservesLegacyReceipts(t *testing.T) {
	mapping := Mapping{SourceKey: "native-image", Types: map[string]TypeMapping{"post": {TypeID: uuid.New(), Locale: "en"}}}
	target := newFakeTarget(mapping)
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New()}
	apply := func(meta string) (Report, error) {
		input := offlineWXR(offlineItem(1, "post", meta))
		return Apply(t.Context(), target, strings.NewReader(input), nil, mapping, opts)
	}
	bad := offlineMeta("_thumbnail_id", "unmapped")
	report, err := apply(bad)
	if err != nil || report.Outcomes["created"] != 1 || report.Inventory.Unsupported["featured_attachment_references"] != 1 ||
		target.items[1].Draft.FeaturedImageVersionID != nil || target.items[1].FeaturedImages {
		t.Fatalf("legacy apply interpreted featured image metadata: %+v, %v", report, err)
	}
	empty := offlineMeta("_thumbnail_id", "0")
	report, err = apply(empty)
	if err != nil || report.Outcomes["updated"] != 1 {
		t.Fatalf("legacy import did not retain the changed raw metadata: %+v, %v", report, err)
	}
	legacy := target.items[1].Fingerprint
	opts.FeaturedImages = true
	report, err = apply(empty)
	if err != nil || report.Outcomes["unchanged"] != 1 || target.items[1].Fingerprint != legacy || !target.items[1].FeaturedImages {
		t.Fatalf("an empty featured image changed the checkpoint: %+v, %v", report, err)
	}
}
