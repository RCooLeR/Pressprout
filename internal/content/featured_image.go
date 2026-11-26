package content

import (
	"encoding/json"
	"errors"

	"github.com/google/uuid"
)

const FeaturedImagePrefix = "/_media/featured/"
const InlineImagePrefix = "/_media/inline/"
const GalleryImagePrefix = "/_media/gallery/"

// Including the owning article in the URL lets delivery check that exact
// article's current publication even when two articles use the same image.
func FeaturedImagePath(article, version uuid.UUID) string {
	return FeaturedImagePrefix + article.String() + "/" + version.String() + ".jpg"
}

func InlineImagePath(article, version uuid.UUID) string {
	return InlineImagePrefix + article.String() + "/" + version.String() + ".jpg"
}

func GalleryImagePath(article, version uuid.UUID) string {
	return GalleryImagePrefix + article.String() + "/" + version.String() + ".jpg"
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
