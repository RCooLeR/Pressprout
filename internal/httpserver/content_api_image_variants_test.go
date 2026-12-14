package httpserver

import (
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

func TestContentAPIImageVariantsUseConfiguredOrigin(t *testing.T) {
	origin, _ := url.Parse("https://public.example")
	api := ContentAPI{origin: *origin, images: true}
	native := content.InlineImagePath(uuid.New(), uuid.New(), content.JPEGRendition)
	got := api.image(content.BlockImage{URL: native, Width: 1280, Height: 720})
	if got == nil || len(got.Variants) != 4 || got.Variants[0].Width != 320 || got.Variants[0].Height != 180 {
		t.Fatalf("wrong image projection: %#v", got)
	}
	for _, variant := range got.Variants {
		if !strings.HasPrefix(variant.URL, "https://public.example/_media/") {
			t.Fatal("candidate escaped configured origin")
		}
	}
	if !strings.HasPrefix(got.SrcSet, "https://public.example/") || !strings.Contains(got.SrcSet, " 320w, ") {
		t.Fatal("invalid absolute srcset")
	}
	for _, raw := range []string{"https://other.example" + native, "https://public.example" + native, "/api/v1/private-files/preview"} {
		got := api.image(content.BlockImage{URL: raw, Width: 1280, Height: 720})
		if got != nil && (len(got.Variants) != 0 || got.SrcSet != "") {
			t.Fatalf("inferred native candidates for %q", raw)
		}
	}
	api.images = false
	if api.image(content.BlockImage{URL: native, Width: 1280, Height: 720}) != nil {
		t.Fatal("image policy ignored")
	}
}
