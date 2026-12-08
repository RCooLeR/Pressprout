package rendering

import (
	_ "embed"
	"html/template"
	"io"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	article "github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/i18n"
)

//go:embed default-404.html
var defaultNotFoundHTML string

const (
	notFoundEntryName   = "404.html"
	notFoundBuiltinName = "default-404.html"
)

// notFound only exposes presentation data common to every missing route.
type notFound struct{ Locale, Title string }

func notFoundPresentation(locale string, modules builtinmodules.Set) presentation {
	tag, err := i18n.ParseLocale(locale)
	if err != nil {
		locale = "en"
	} else {
		locale = tag.String()
	}
	title := i18n.Public.Get(locale, "public", "Page not found")
	return presentation{
		Locale: locale, Content: content{Title: title}, Dates: article.SiteDates{}.ForLocale(locale),
		NotFound: &notFound{Locale: locale, Title: title}, Modules: modules.Flags(),
	}
}

func (r *Renderer) notFoundEntry(consulted *[]string) *template.Template {
	return r.selectEntry(consulted, r.notFoundFallback, true, notFoundEntryName)
}

// NotFoundTemplateName reports the selected missing-page entry.
func (r *Renderer) NotFoundTemplateName() string { return r.notFoundEntry(nil).Name() }

// RenderNotFound writes a localized missing page. Callers that require atomic
// output must buffer it before writing HTTP headers or sending any bytes.
// RenderNotFound renders the theme's 404 page with the built-in modules that are on.
func (r *Renderer) RenderNotFound(w io.Writer, locale string, modules builtinmodules.Set) error {
	return execute(w, r.notFoundEntry(nil), notFoundPresentation(locale, modules))
}

func smokeNotFound(entry *template.Template, defaultLocale string) error {
	for _, locale := range [...]string{"en", "uk", defaultLocale} {
		if err := execute(io.Discard, entry, notFoundPresentation(locale, builtinmodules.Set{})); err != nil {
			return err
		}
	}
	return nil
}
