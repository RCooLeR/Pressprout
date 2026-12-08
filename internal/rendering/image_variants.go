package rendering

import article "github.com/RCooLeR/Pressprout/internal/content"

// Featured candidates are computed from the same approved placement metadata
// already supplied to the template. Private preview URLs remain unchanged.
func (c content) FeaturedImageVariants() []article.ImageVariant {
	return article.PublicImageVariants(c.FeaturedImageURL, c.FeaturedImageWidth, c.FeaturedImageHeight)
}
func (c content) FeaturedImageSrcSet() string { return article.ImageSrcSet(c.FeaturedImageVariants()) }
