package httpserver

import (
	"context"
	"net/url"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/seo"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// languageLayoutReader reads where a host serves each language: the default at /, the others
// below /<tag>/.
type languageLayoutReader interface {
	LanguageLayout(context.Context, uuid.UUID, uuid.UUID) (storage.LanguageLayout, error)
}

// englishOnly is the layout of a host without reading settings.
var englishOnly = storage.LanguageLayout{Default: "en", Locales: []string{"en"}}

// languages reads the host's language layout from whichever reader provides it.
func (h *publicHandler) languages(ctx context.Context) (storage.LanguageLayout, error) {
	for _, candidate := range []any{h.lookup, h.collections} {
		if reader, ok := candidate.(languageLayoutReader); ok {
			return reader.LanguageLayout(ctx, h.siteID, h.hostID)
		}
	}
	return englishOnly, nil
}

// languageURL is the absolute address of a path within a language: below /<tag> for a
// language other than the host's default.
func languageURL(origin url.URL, layout storage.LanguageLayout, locale, rest string) string {
	path := layout.Path(locale, rest)
	if rest == "/" {
		path = layout.Home(locale)
	}
	link, ok := seo.AbsoluteURL(origin, (&url.URL{Path: path}).EscapedPath())
	if !ok {
		return ""
	}
	return link.String()
}
