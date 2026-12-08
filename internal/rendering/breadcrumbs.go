package rendering

import (
	_ "embed"
	"html/template"
	"strings"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/i18n"
	"github.com/RCooLeR/Pressprout/internal/seo"
)

const breadcrumbHelper = "renderBreadcrumbs"

//go:embed breadcrumbs.html
var breadcrumbHTML string

var breadcrumbTemplate = template.Must(template.New("breadcrumbs").Parse(breadcrumbHTML))

func renderBreadcrumbs(bundle *i18n.Bundle, trail []seo.Breadcrumb, locale string) (template.HTML, error) {
	if len(trail) == 0 {
		return "", nil
	}
	label, err := bundle.Translate(locale, "navigation.breadcrumbs")
	if err != nil {
		return "", err
	}
	var html strings.Builder
	data := struct {
		Label string
		Trail []seo.Breadcrumb
		Last  int
	}{label, trail, len(trail) - 1}
	if err := breadcrumbTemplate.Execute(&pageWriter{w: &html, remaining: maxPageBytes}, data); err != nil {
		return "", err
	}
	// The shared template has contextually escaped every label and URL.
	return template.HTML(html.String()), nil
}

// ArticleUsesBreadcrumbs reports opt-in from the selected article entry.
// Its reachable templates are analyzed once when the theme is loaded.
func (r *Renderer) ArticleUsesBreadcrumbs(contentID uuid.UUID, typeKey, layoutKey, sectionLayout string) bool {
	return r.breadcrumbEntries[r.ArticleTemplateName(contentID, typeKey, layoutKey, sectionLayout)]
}
