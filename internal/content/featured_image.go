package content

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/google/uuid"
)

const FeaturedImagePrefix = "/_media/featured/"
const InlineImagePrefix = "/_media/inline/"
const GalleryImagePrefix = "/_media/gallery/"

// A public rendition is a re-encoded JPEG, a lossless WebP when a raster
// original has transparency, or a sanitized SVG for an SVG original. The URL
// suffix names the format.
const (
	JPEGRendition = "image/jpeg"
	WebPRendition = "image/webp"
	SVGRendition  = "image/svg+xml"
)

// RenditionSuffix is the file suffix of a rendition's public URL.
func RenditionSuffix(mediaType string) string {
	switch mediaType {
	case SVGRendition:
		return ".svg"
	case WebPRendition:
		return ".webp"
	default:
		return ".jpg"
	}
}

// IsSVGRenditionURL reports whether a rendition URL names a sanitized SVG.
// Social cards and responsive variants need raster pixels.
func IsSVGRenditionURL(raw string) bool {
	path, _, _ := strings.Cut(raw, "?")
	return strings.HasSuffix(path, ".svg")
}

// IsWebPRenditionURL reports whether a rendition URL names a lossless WebP rendition.
func IsWebPRenditionURL(raw string) bool {
	path, _, _ := strings.Cut(raw, "?")
	return strings.HasSuffix(path, ".webp")
}

// Including the owning article in the URL lets delivery check that exact
// article's current publication even when two articles use the same image.
func FeaturedImagePath(article, version uuid.UUID, mediaType string) string {
	return FeaturedImagePrefix + article.String() + "/" + version.String() + RenditionSuffix(mediaType)
}

func InlineImagePath(article, version uuid.UUID, mediaType string) string {
	return InlineImagePrefix + article.String() + "/" + version.String() + RenditionSuffix(mediaType)
}

func GalleryImagePath(article, version uuid.UUID, mediaType string) string {
	return GalleryImagePrefix + article.String() + "/" + version.String() + RenditionSuffix(mediaType)
}

// FeaturedImageInput distinguishes an omitted selection from a request to clear it.
type FeaturedImageInput struct {
	VersionID *uuid.UUID
}

func (input *FeaturedImageInput) UnmarshalJSON(data []byte) error {
	var version *uuid.UUID
	if err := json.Unmarshal(data, &version); err != nil {
		return err
	}
	if version == nil {
		empty := uuid.Nil
		input.VersionID = &empty
		return nil
	}
	if *version == uuid.Nil {
		return errors.New("featured_image_version_id must be a nonzero UUID or null")
	}
	input.VersionID = version
	return nil
}
