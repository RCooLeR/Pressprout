package content

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/RCooLeR/kit/imagevariant"
	"github.com/google/uuid"
)

// ImagePreset is host-owned policy. Requests select a name, never dimensions,
// quality, source URLs or output formats.
type ImagePreset struct {
	Name   string
	Recipe imagevariant.Recipe
}

// MaxConfigurableImageEdge is the hard server ceiling for approved rendition
// width and height (supporting up to 4K imagery when configured).
const MaxConfigurableImageEdge = 4096

func ImagePresets() []ImagePreset {
	return []ImagePreset{
		{Name: "small", Recipe: imagevariant.Recipe{MaxWidth: 320, MaxHeight: MaxConfigurableImageEdge, Quality: 82}},
		{Name: "medium", Recipe: imagevariant.Recipe{MaxWidth: 640, MaxHeight: MaxConfigurableImageEdge, Quality: 82}},
		{Name: "large", Recipe: imagevariant.Recipe{MaxWidth: 960, MaxHeight: MaxConfigurableImageEdge, Quality: 82}},
		{Name: "xlarge", Recipe: imagevariant.Recipe{MaxWidth: 1920, MaxHeight: MaxConfigurableImageEdge, Quality: 82}},
	}
}
func NamedImagePreset(name string) (ImagePreset, bool) {
	for _, preset := range ImagePresets() {
		if name == preset.Name {
			return preset, true
		}
	}
	return ImagePreset{}, false
}

type ImageVariant struct {
	Preset string `json:"preset"`
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// PublicImageVariants describes only native public placement URLs. Preview,
// password, private-file and external URLs do not gain public candidates.
// Dimensions come from approved rendition metadata; no transform is scheduled.
// An SVG rendition scales by itself: it has only the approved candidate.
func PublicImageVariants(raw string, width, height int) []ImageVariant {
	if width < 1 || height < 1 || width > MaxConfigurableImageEdge || height > MaxConfigurableImageEdge {
		return nil
	}
	base, err := url.Parse(raw)
	if err != nil || base.User != nil || base.Opaque != "" || base.RawQuery != "" || base.ForceQuery || base.Fragment != "" || strings.ContainsAny(base.Host, " ,\t\r\n") || base.RawPath != "" {
		return nil
	}
	if base.Scheme != "" || base.Host != "" {
		return nil
	}
	suffix, ok := publicImageBasePath(base.Path)
	if !ok {
		return nil
	}
	if suffix == ".svg" {
		return []ImageVariant{{Preset: "approved", URL: base.String(), Width: width, Height: height}}
	}
	result := []ImageVariant{}
	last := 0
	for _, preset := range ImagePresets() {
		dimensions, err := imagevariant.Fit(width, height, preset.Recipe)
		if err != nil {
			return nil
		}
		if dimensions.Width >= width || dimensions.Width == last {
			continue
		}
		variant := *base
		variant.Path = strings.TrimSuffix(base.Path, suffix) + "/" + preset.Name + suffix
		result = append(result, ImageVariant{Preset: preset.Name, URL: variant.String(), Width: dimensions.Width, Height: dimensions.Height})
		last = dimensions.Width
	}
	return append(result, ImageVariant{Preset: "approved", URL: base.String(), Width: width, Height: height})
}

// publicImageBasePath reports whether path is a native rendition URL and
// returns its format suffix (".jpg", ".webp", or ".svg"). Site SEO images
// always use ".jpg".
func publicImageBasePath(path string) (suffix string, ok bool) {
	var rest string
	site := false
	switch {
	case strings.HasPrefix(path, FeaturedImagePrefix):
		rest = strings.TrimPrefix(path, FeaturedImagePrefix)
	case strings.HasPrefix(path, InlineImagePrefix):
		rest = strings.TrimPrefix(path, InlineImagePrefix)
	case strings.HasPrefix(path, GalleryImagePrefix):
		rest = strings.TrimPrefix(path, GalleryImagePrefix)
	case strings.HasPrefix(path, SiteImagePrefix):
		rest = strings.TrimPrefix(path, SiteImagePrefix)
		site = true
	default:
		return "", false
	}
	parts := strings.Split(rest, "/")
	if site && len(parts) != 1 || !site && len(parts) != 2 {
		return "", false
	}
	for index, part := range parts {
		if index == len(parts)-1 {
			switch {
			case strings.HasSuffix(part, ".jpg"):
				part, suffix = strings.TrimSuffix(part, ".jpg"), ".jpg"
			case !site && strings.HasSuffix(part, ".webp"):
				part, suffix = strings.TrimSuffix(part, ".webp"), ".webp"
			case !site && strings.HasSuffix(part, ".svg"):
				part, suffix = strings.TrimSuffix(part, ".svg"), ".svg"
			default:
				return "", false
			}
		}
		id, err := uuid.Parse(part)
		if err != nil || id == uuid.Nil || id.String() != part {
			return "", false
		}
	}
	return suffix, true
}

func ImageSrcSet(variants []ImageVariant) string {
	var out strings.Builder
	for index, variant := range variants {
		if index > 0 {
			out.WriteString(", ")
		}
		fmt.Fprintf(&out, "%s %dw", variant.URL, variant.Width)
	}
	return out.String()
}

func (image BlockImage) Variants() []ImageVariant {
	return PublicImageVariants(image.URL, image.Width, image.Height)
}
func (image BlockImage) SrcSet() string { return ImageSrcSet(image.Variants()) }
