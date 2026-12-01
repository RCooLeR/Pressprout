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
	base := FeaturedImagePath(article, version)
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
	base := InlineImagePath(article, version)
	for _, path := range []string{"https://other.example" + base, "https://public.example" + base, "//other.example" + base, "/_preview/token" + base, "/api/v1/private-files/" + version.String() + "/preview", base + "?width=1", base + "#fragment", "/approved.jpeg", strings.Replace(base, version.String(), strings.ToUpper(version.String()), 1)} {
		if got := PublicImageVariants(path, 1280, 720); len(got) != 0 {
			t.Fatalf("inferred public candidates for %q", path)
		}
	}
	for _, base := range []string{FeaturedImagePath(article, version), InlineImagePath(article, version), GalleryImagePath(article, version), SiteImagePath(version.String())} {
		if len(PublicImageVariants(base, 1280, 720)) != 4 {
			t.Fatal("native placement missing candidates")
		}
	}
	if len(PublicImageVariants(base, 1281, 720)) != 0 || len(PublicImageVariants(base, 0, 10)) != 0 {
		t.Fatal("unbounded source dimensions accepted")
	}
}
