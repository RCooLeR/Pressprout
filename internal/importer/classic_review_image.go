package importer

import (
	"io"
	"net/url"
	"path"
	"strconv"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"golang.org/x/net/html"

	"github.com/RCooLeR/Pressprout/internal/content"
)

type classicImageAttrs struct {
	inlineImageAttrs
	Decorative bool `json:"decorative,omitempty"`
}

func readClassicImage(id uuid.UUID, markup string) (ClassicReviewImage, bool, bool) {
	image := ClassicReviewImage{ID: id}
	z := html.NewTokenizer(strings.NewReader(markup))
	next := func() html.Token {
		for {
			z.Next()
			token := z.Token()
			if token.Type != html.TextToken || strings.TrimSpace(token.Data) != "" {
				return token
			}
		}
	}
	token := next()
	var wrapper string
	if token.Type == html.StartTagToken && (token.Data == "p" || token.Data == "figure") {
		wrapper = token.Data
		if _, ok := classicImageHTMLAttrs(token); !ok {
			return image, false, false
		}
		token = next()
	}
	if token.Data != "img" || (token.Type != html.StartTagToken && token.Type != html.SelfClosingTagToken) {
		return image, false, false
	}
	attrs, ok := classicImageHTMLAttrs(token)
	if !ok {
		return image, false, false
	}
	src, err := url.Parse(strings.TrimSpace(attrs["src"]))
	if err != nil || src.Path == "" || (src.Scheme != "" && src.Scheme != "https" && src.Scheme != "http") {
		return image, false, false
	}
	image.Filename = classicImageFilename(src)
	alt, altPresent := attrs["alt"]
	image.Alt = alt
	image.AltMissing = !altPresent
	if !inlineImagePlainText(image.Alt, content.MaxImageAltBytes) {
		return image, false, false
	}
	token = next()
	if wrapper == "figure" && token.Type == html.StartTagToken && token.Data == "figcaption" {
		if _, ok := classicImageHTMLAttrs(token); !ok {
			return image, false, false
		}
		token = next()
		if token.Type == html.TextToken {
			image.Caption = strings.TrimSpace(token.Data)
			token = next()
		}
		if token.Type != html.EndTagToken || token.Data != "figcaption" ||
			!inlineImagePlainText(image.Caption, content.MaxImageCaptionBytes) {
			return image, false, false
		}
		token = next()
	}
	if wrapper != "" {
		if token.Type != html.EndTagToken || token.Data != wrapper {
			return image, false, false
		}
		token = next()
	}
	return image, altPresent && alt == "", token.Type == html.ErrorToken && z.Err() == io.EOF
}

func classicImageHTMLAttrs(token html.Token) (map[string]string, bool) {
	attrs := make(map[string]string, len(token.Attr))
	for _, attr := range token.Attr {
		if _, seen := attrs[attr.Key]; seen || attr.Namespace != "" {
			return nil, false
		}
		attrs[attr.Key] = attr.Val
		if attr.Key == "class" {
			for _, class := range strings.Fields(attr.Val) {
				if !classicImageClass(token.Data, class) {
					return nil, false
				}
			}
			continue
		}
		if token.Data != "img" {
			return nil, false
		}
		switch attr.Key {
		case "alt", "src", "srcset", "sizes", "width", "height", "loading", "decoding", "fetchpriority":
		default:
			return nil, false
		}
	}
	return attrs, true
}

func classicImageClass(tag, class string) bool {
	if tag == "figcaption" {
		return class == "wp-element-caption" || class == "wp-caption-text"
	}
	switch class {
	case "alignnone", "alignleft", "alignright", "aligncenter", "alignwide", "alignfull":
		return true
	case "wp-block-image":
		return tag == "figure"
	}
	if tag == "p" {
		return false
	}
	if size, ok := strings.CutPrefix(class, "size-"); ok {
		return size != "" && strings.IndexFunc(size, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_'
		}) == -1
	}
	id, ok := strings.CutPrefix(class, "wp-image-")
	number, err := strconv.ParseUint(id, 10, 64)
	return tag == "img" && ok && err == nil && number > 0
}

func classicCenteredImage(token html.Token) bool {
	for _, attr := range token.Attr {
		if attr.Key != "class" || attr.Namespace != "" {
			continue
		}
		for _, class := range strings.Fields(attr.Val) {
			if class == "aligncenter" {
				return true
			}
		}
	}
	return false
}

func classicImageFilename(source *url.URL) string {
	name := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(" ._-", r) {
			return r
		}
		return '_'
	}, path.Base(strings.ReplaceAll(source.Path, "\\", "/")))
	name = strings.Trim(name, " .")
	if name == "" || len(name) > 255 {
		return "Image"
	}
	return name
}
