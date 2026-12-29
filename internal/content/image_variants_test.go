package content

import (
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestApprovedImageCandidatesAndDimensions(t *testing.T) {
	article := uuid.New()
	version := uuid.New()
	base := FeaturedImagePath(article, version, JPEGRendition)
	got := PublicImageVariants(base, 1280, 720)
	want := []ImageVariant{{"small", strings.TrimSuffix(base, ".jpg") + "/small.jpg", 320, 180}, {"medium", strings.TrimSuffix(base, ".jpg") + "/medium.jpg", 640, 360}, {"large", strings.TrimSuffix(base, ".jpg") + "/large.jpg", 960, 540}, {"approved", base, 1280, 720}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("wrong candidates: %#v", got)
	}
	if !strings.Contains(ImageSrcSet(got), "/small.jpg 320w, ") || !strings.HasSuffix(ImageSrcSet(got), base+" 1280w") {
		t.Fatal("incorrect width descriptors")
	}
	if got := PublicImageVariants(base, 100, 50); !reflect.DeepEqual(got, []ImageVariant{{"approved", base, 100, 50}}) {
		t.Fatal("advertised upscaled or duplicate widths")
	}
	portrait := PublicImageVariants(base, 640, 1280)
	if len(portrait) != 2 || portrait[0].Width != 320 || portrait[0].Height != 640 || portrait[1].Width != 640 {
		t.Fatal("portrait geometry differs")
	}
	presets := ImagePresets()
	presets[0].Recipe.MaxWidth = 1
	if preset, ok := NamedImagePreset("small"); !ok || preset.Recipe.MaxWidth != 320 {
		t.Fatal("caller changed host policy")
	}
	if _, ok := NamedImagePreset("width-999999"); ok {
		t.Fatal("accepted arbitrary recipe")
	}
}

func TestImageCandidatesNeverInferExternalOrPrivatePlacement(t *testing.T) {
	article, version := uuid.MustParse("019ab080-aaaa-7000-8000-000000000001"), uuid.MustParse("019ab080-bbbb-7000-8000-000000000002")
	base := InlineImagePath(article, version, JPEGRendition)
	for _, path := range []string{"https://other.example" + base, "https://public.example" + base, "//other.example" + base, "/_preview/token" + base, "/api/v1/private-files/" + version.String() + "/preview", base + "?width=1", base + "#fragment", "/approved.jpeg", strings.Replace(base, version.String(), strings.ToUpper(version.String()), 1)} {
		if got := PublicImageVariants(path, 1280, 720); len(got) != 0 {
			t.Fatalf("inferred public candidates for %q", path)
		}
	}
	for _, base := range []string{FeaturedImagePath(article, version, JPEGRendition), InlineImagePath(article, version, JPEGRendition), GalleryImagePath(article, version, JPEGRendition), SiteImagePath(version.String())} {
		if len(PublicImageVariants(base, 1280, 720)) != 4 {
			t.Fatal("native placement missing candidates")
		}
	}
	if len(PublicImageVariants(base, MaxConfigurableImageEdge+1, 720)) != 0 || len(PublicImageVariants(base, 0, 10)) != 0 {
		t.Fatal("unbounded source dimensions accepted")
	}
}

func TestHighResAndWebPImageVariants(t *testing.T) {
	article, version := uuid.New(), uuid.New()
	jpgBase := FeaturedImagePath(article, version, JPEGRendition)
	gotJPG := PublicImageVariants(jpgBase, 2560, 1440)
	wantJPG := []ImageVariant{
		{"small", strings.TrimSuffix(jpgBase, ".jpg") + "/small.jpg", 320, 180},
		{"medium", strings.TrimSuffix(jpgBase, ".jpg") + "/medium.jpg", 640, 360},
		{"large", strings.TrimSuffix(jpgBase, ".jpg") + "/large.jpg", 960, 540},
		{"xlarge", strings.TrimSuffix(jpgBase, ".jpg") + "/xlarge.jpg", 1920, 1080},
		{"approved", jpgBase, 2560, 1440},
	}
	if !reflect.DeepEqual(gotJPG, wantJPG) {
		t.Fatalf("2560x1440 JPEG candidates = %#v, want %#v", gotJPG, wantJPG)
	}
	webpBase := InlineImagePath(article, version, WebPRendition)
	if !strings.HasSuffix(webpBase, "/"+version.String()+".webp") || !IsWebPRenditionURL(webpBase) {
		t.Fatalf("WebP rendition path %q", webpBase)
	}
	gotWebP := PublicImageVariants(webpBase, 2560, 1440)
	wantWebP := []ImageVariant{
		{"small", strings.TrimSuffix(webpBase, ".webp") + "/small.webp", 320, 180},
		{"medium", strings.TrimSuffix(webpBase, ".webp") + "/medium.webp", 640, 360},
		{"large", strings.TrimSuffix(webpBase, ".webp") + "/large.webp", 960, 540},
		{"xlarge", strings.TrimSuffix(webpBase, ".webp") + "/xlarge.webp", 1920, 1080},
		{"approved", webpBase, 2560, 1440},
	}
	if !reflect.DeepEqual(gotWebP, wantWebP) {
		t.Fatalf("2560x1440 WebP candidates = %#v, want %#v", gotWebP, wantWebP)
	}
	if len(PublicImageVariants(SiteImagePrefix+version.String()+".webp", 640, 360)) != 0 {
		t.Fatal("site SEO image accepted .webp URL")
	}
}

func TestSVGRenditionURLsHaveOnlyTheApprovedCandidate(t *testing.T) {
	article, version := uuid.New(), uuid.New()
	for _, base := range []string{FeaturedImagePath(article, version, SVGRendition), InlineImagePath(article, version, SVGRendition), GalleryImagePath(article, version, SVGRendition)} {
		if !strings.HasSuffix(base, "/"+version.String()+".svg") || !IsSVGRenditionURL(base) {
			t.Fatalf("SVG rendition path %q", base)
		}
		got := PublicImageVariants(base, 1080, 384)
		if !reflect.DeepEqual(got, []ImageVariant{{"approved", base, 1080, 384}}) {
			t.Fatalf("SVG candidates %#v", got)
		}
		if ImageSrcSet(got) != base+" 1080w" {
			t.Fatalf("SVG srcset %q", ImageSrcSet(got))
		}
	}
	if IsSVGRenditionURL(FeaturedImagePath(article, version, JPEGRendition)) || IsSVGRenditionURL(FeaturedImagePath(article, version, "")) {
		t.Fatal("JPEG rendition reported as SVG")
	}
	// Site SEO images are raster only, and an SVG suffix on a variant path is not a rendition.
	for _, path := range []string{SiteImagePrefix + version.String() + ".svg", FeaturedImagePrefix + article.String() + "/" + version.String() + "/small.svg"} {
		if got := PublicImageVariants(path, 100, 100); len(got) != 0 {
			t.Fatalf("candidates for %q: %#v", path, got)
		}
	}
}
