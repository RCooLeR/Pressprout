package themes

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"golang.org/x/net/html"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
)

func TestExampleResponsiveCovers(t *testing.T) {
	for _, example := range []string{"reading-room-react", "field-atlas-vue", "exhibit-bootstrap", "bench-notes-svelte", "signal-desk-htmx"} {
		t.Run(example, func(t *testing.T) {
			repository := newTestRepository(t)
			release, err := repository.Install(filepath.Join("..", "..", "examples", "themes", example, "theme"))
			if err != nil {
				t.Fatal(err)
			}
			if release.Version != "1.1.0" || !slices.Contains(release.Requires, "images.responsive") {
				t.Fatal("responsive example requires its new immutable version and capability")
			}
			renderer, err := repository.Load(release.Reference)
			if err != nil {
				t.Fatal(err)
			}
			public := content.FeaturedImagePath(uuid.New(), uuid.New(), content.JPEGRendition)
			for _, source := range []string{public, "/preview/image.jpg", "https://images.example.test/cover.jpg"} {
				var output bytes.Buffer
				err := renderer.Render(&output, rendering.Page{Locale: "ar", Title: "صور المقالة", SiteTitle: "Example", Body: []byte("[]"), CanonicalURL: "https://example.test/ar/article", FeaturedImageURL: source, FeaturedImageWidth: 1280, FeaturedImageHeight: 640})
				if err != nil {
					t.Fatal(err)
				}
				document, err := html.Parse(bytes.NewReader(output.Bytes()))
				if err != nil {
					t.Fatal(err)
				}
				var covers []map[string]string
				var visit func(*html.Node)
				visit = func(node *html.Node) {
					if node.Type == html.ElementNode && node.Data == "img" {
						attributes := map[string]string{}
						for _, attribute := range node.Attr {
							attributes[attribute.Key] = attribute.Val
						}
						if attributes["src"] == source {
							covers = append(covers, attributes)
						}
					}
					for child := node.FirstChild; child != nil; child = child.NextSibling {
						visit(child)
					}
				}
				visit(document)
				if len(covers) != 1 || covers[0]["width"] != "1280" || covers[0]["height"] != "640" || !strings.Contains(output.String(), `dir="rtl"`) {
					t.Fatal("cover dimensions, fallback source or native RTL changed")
				}
				if source == public {
					want := content.ImageSrcSet(content.PublicImageVariants(public, 1280, 640))
					if covers[0]["srcset"] != want || covers[0]["sizes"] == "" || strings.Contains(covers[0]["srcset"], "ZgotmplZ") {
						t.Fatal("native approved candidates were not rendered as a valid srcset")
					}
				} else if covers[0]["srcset"] != "" || covers[0]["sizes"] != "" {
					t.Fatal("non-public source gained native variant URLs")
				}
			}
		})
	}
}
