package importer

import (
	jsonv2 "encoding/json/v2"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/net/html"

	"github.com/RCooLeR/Pressprout/internal/content"
)

type inlineImageConversion struct {
	attachments map[string]verifiedAttachment
	counters    map[string]int
	observed    int
	examined    int
	converted   int
	conflict    string
}

type inlineImageAttrs struct {
	VersionID uuid.UUID `json:"version_id"`
	Alt       string    `json:"alt"`
	Caption   string    `json:"caption"`
}

func (c *inlineImageConversion) convert(namespace uuid.UUID, attributes, fragment string, maxBlocks int) (nativeBlock, bool) {
	c.examined++
	id, issue := inlineImageSourceID(attributes)
	if issue != "" {
		c.counters[issue]++
		return nativeBlock{}, false
	}
	alt, caption, ok := inlineImageText(fragment, id)
	if !ok {
		c.counters["inline_image_complex"]++
		return nativeBlock{}, false
	}
	if c.converted >= maxBlocks {
		c.counters["inline_image_limit"]++
		return nativeBlock{}, false
	}
	attachment, exists := c.attachments[id]
	switch {
	case !exists:
		c.counters["inline_image_unmapped"]++
		if c.conflict == "" {
			c.conflict = fmt.Sprintf("inline image attachment %s has no destination media version mapping", id)
		}
	case !attachment.image:
		c.counters["inline_image_type_mismatch"]++
		if c.conflict == "" {
			c.conflict = fmt.Sprintf("inline image attachment %s maps to a non-image media version", id)
		}
	default:
		c.converted++
		return nativeBlock{
			ID: uuid.NewSHA1(namespace, []byte("image:"+strconv.Itoa(c.examined-1))), Type: "core.image", Version: 1,
			Attrs: inlineImageAttrs{VersionID: attachment.version, Alt: alt, Caption: caption},
		}, true
	}
	return nativeBlock{}, false
}

func (c *inlineImageConversion) finish() {
	if other := c.observed - c.examined; other != 0 {
		// Nested, self-closing and incomplete image blocks keep their source only.
		c.counters["inline_image_complex"] += other
	}
	if inert := c.observed - c.converted; inert != 0 {
		c.counters["inline_images_unconverted"] += inert
	}
}

func inlineImageSourceID(raw string) (string, string) {
	var attrs struct {
		ID              *int64 `json:"id"`
		SizeSlug        string `json:"sizeSlug"`
		LinkDestination string `json:"linkDestination"`
	}
	if raw != "" && jsonv2.Unmarshal([]byte(raw), &attrs, jsonv2.RejectUnknownMembers(true)) != nil {
		return "", "inline_image_complex"
	}
	if attrs.LinkDestination != "" && attrs.LinkDestination != "none" {
		return "", "inline_image_complex"
	}
	if attrs.ID == nil || *attrs.ID < 1 {
		return "", "inline_image_missing_source_id"
	}
	return strconv.FormatInt(*attrs.ID, 10), ""
}

// Read exactly one figure with an unlinked image and an optional plain caption.
// Image URLs and browser sizing hints never participate in source resolution.
func inlineImageText(fragment, id string) (string, string, bool) {
	z := html.NewTokenizer(strings.NewReader(fragment))
	next := func() html.Token {
		for {
			kind := z.Next()
			token := z.Token()
			if kind != html.TextToken || strings.TrimSpace(token.Data) != "" {
				return token
			}
		}
	}
	figure := next()
	if figure.Type != html.StartTagToken || figure.Data != "figure" {
		return "", "", false
	}
	if _, ok := inlineImageHTMLAttrs(figure, id); !ok {
		return "", "", false
	}
	img := next()
	if (img.Type != html.StartTagToken && img.Type != html.SelfClosingTagToken) || img.Data != "img" {
		return "", "", false
	}
	alt, ok := inlineImageHTMLAttrs(img, id)
	if !ok || !inlineImagePlainText(alt, content.MaxImageAltBytes) {
		return "", "", false
	}
	closeFigure := next()
	var caption string
	if closeFigure.Type == html.StartTagToken && closeFigure.Data == "figcaption" {
		if _, ok := inlineImageHTMLAttrs(closeFigure, id); !ok {
			return "", "", false
		}
		token := next()
		if token.Type == html.TextToken {
			caption = strings.TrimSpace(token.Data)
			token = next()
		}
		if token.Type != html.EndTagToken || token.Data != "figcaption" ||
			!inlineImagePlainText(caption, content.MaxImageCaptionBytes) {
			return "", "", false
		}
		closeFigure = next()
	}
	if closeFigure.Type != html.EndTagToken || closeFigure.Data != "figure" {
		return "", "", false
	}
	return alt, caption, next().Type == html.ErrorToken && z.Err() == io.EOF
}

func inlineImagePlainText(text string, limit int) bool {
	return wordpressMarkup.plainText(text, limit)
}

func (m sourceMarkup) plainText(text string, limit int) bool {
	return len(text) <= limit && utf8.ValidString(text) && !strings.ContainsRune(text, 0) && !m.held(text)
}

func inlineImageHTMLAttrs(token html.Token, id string) (string, bool) {
	seen := make(map[string]bool, len(token.Attr))
	var alt string
	for _, attr := range token.Attr {
		if attr.Namespace != "" || seen[attr.Key] {
			return "", false
		}
		seen[attr.Key] = true
		if attr.Key == "class" {
			for _, class := range strings.Fields(attr.Val) {
				switch token.Data {
				case "figure":
					if class != "wp-block-image" && !strings.HasPrefix(class, "size-") {
						return "", false
					}
				case "img":
					if class != "wp-image-"+id {
						return "", false
					}
				case "figcaption":
					if class != "wp-element-caption" {
						return "", false
					}
				}
			}
			continue
		}
		if token.Data != "img" {
			return "", false
		}
		switch attr.Key {
		case "alt":
			alt = attr.Val
		case "src", "srcset", "sizes", "width", "height", "loading", "decoding", "fetchpriority":
		default:
			return "", false
		}
	}
	return alt, true
}
