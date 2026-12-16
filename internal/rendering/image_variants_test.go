package rendering

import (
	"bytes"
	"strings"
	"testing"

	"github.com/google/uuid"

	article "github.com/RCooLeR/Pressprout/internal/content"
)

func TestNativeResponsiveImagesRenderActualWidthDescriptors(t *testing.T) {
	imageID := uuid.New()
	renderer, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	native := article.InlineImagePath(uuid.New(), uuid.New(), article.JPEGRendition)
	featured := article.FeaturedImagePath(uuid.New(), uuid.New(), article.JPEGRendition)
	for _, preview := range []bool{false, true} {
		imageURL, featuredURL := native, featured
		if preview {
			imageURL = "/api/v1/private-files/preview"
			featuredURL = "/_preview/private/image"
		}
		var output bytes.Buffer
		err := renderer.Render(&output, Page{Title: "Image", FeaturedImageAlt: "River & hills", FeaturedImageURL: featuredURL, FeaturedImageWidth: 1280, FeaturedImageHeight: 720, PreparedBlocks: []article.Block{{Type: "image", Alt: "A & B", ImageVersionID: imageID}}, InlineImages: map[uuid.UUID]article.BlockImage{imageID: {URL: imageURL, Width: 1280, Height: 720}}})
		if err != nil {
			t.Fatal(err)
		}
		html := output.String()
		if strings.Contains(html, "ZgotmplZ") || strings.Contains(html, "A & B") {
			t.Fatal("unsafe template attribute escaping")
		}
		if preview {
			if strings.Contains(html, "srcset=") {
				t.Fatal("private preview acquired public candidates")
			}
		} else {
			for _, want := range []string{`alt="River &amp; hills"`, "srcset=", native[:len(native)-4] + "/small.jpg 320w", featured[:len(featured)-4] + "/medium.jpg 640w", "A &amp; B"} {
				if !strings.Contains(html, want) {
					t.Fatalf("missing %q in %s", want, html)
				}
			}
		}
	}
}

func TestThemeChecksGuardedCoverFields(t *testing.T) {
	for _, field := range []string{"FeaturedImageAlt", "FeaturedImageAltText"} {
		entry := "{{if .Content.FeaturedImageURL}}{{.Content." + field + "}}{{end}}"
		_, err := LoadEntries(map[string]string{"single.html": entry}, nil)
		if field == "FeaturedImageAlt" && err != nil || field == "FeaturedImageAltText" && (err == nil || !strings.Contains(err.Error(), "article cover")) {
			t.Fatalf("unexpected cover validation for %s: %v", field, err)
		}
	}
}
