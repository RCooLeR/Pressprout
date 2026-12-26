package importer

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestWordPressSEOImageOverrideAndModifiedDate(t *testing.T) {
	imgVer := uuid.New()
	attachments := map[string]verifiedAttachment{
		"42": {version: imgVer, image: true},
	}
	yoast := convertWordPressSEOWithAttachments("yoast", "en", sourceItem{
		Title: "Post",
		Meta: []metaEntry{
			{Key: yoastSEOPrefix + "opengraph-image-id", Value: "42"},
			{Key: yoastSEOPrefix + "opengraph-image", Value: "https://example.org/wp-content/uploads/social.jpg"},
		},
	}, attachments)
	if yoast.Metadata.ImageVersionID != imgVer {
		t.Fatalf("yoast ImageVersionID = %s, want %s", yoast.Metadata.ImageVersionID, imgVer)
	}
	if yoast.Issues["seo_unsupported_social_image"] != 0 {
		t.Fatalf("mapped yoast social image should not emit unsupported issue: %+v", yoast.Issues)
	}

	rank := convertWordPressSEOWithAttachments("rank-math", "en", sourceItem{
		Title: "Post",
		Meta: []metaEntry{
			{Key: rankMathSEOPrefix + "facebook_image_id", Value: "42"},
			{Key: rankMathSEOPrefix + "facebook_image", Value: "https://example.org/wp-content/uploads/social.jpg"},
		},
	}, attachments)
	if rank.Metadata.ImageVersionID != imgVer {
		t.Fatalf("rank-math ImageVersionID = %s, want %s", rank.Metadata.ImageVersionID, imgVer)
	}
	if rank.Issues["seo_unsupported_social_image"] != 0 {
		t.Fatalf("mapped rank-math social image should not emit unsupported issue: %+v", rank.Issues)
	}

	mod := wordPressModifiedDate(sourceItem{ModifiedAt: "2025-06-15 14:30:00"})
	wantMod := time.Date(2025, 6, 15, 14, 30, 0, 0, time.UTC)
	if !mod.Equal(wantMod) {
		t.Fatalf("wordPressModifiedDate = %v, want %v", mod, wantMod)
	}
	if !wordPressModifiedDate(sourceItem{ModifiedAt: "0000-00-00 00:00:00"}).IsZero() {
		t.Fatal("zero MySQL date must map to zero time")
	}
}
