package rendering

import (
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"maps"
	"slices"
	"strings"

	article "github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/i18n"
)

//go:embed default-flexible.html
var defaultFlexibleHTML string

const flexibleDocument = `<!doctype html>
<html lang="{{.Row.Locale}}"{{if rtl .Row.Locale}} dir="rtl"{{end}}>
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>{{.Row.Label}}</title>%s</head>
<body><main>{{if .Render}}{{template %q .Row}}{{end}}</main></body>
</html>`

const flexibleFallbackStyle = `<style>
body { font: 1rem/1.5 system-ui, sans-serif; overflow-wrap: anywhere; }
main { max-width: 70ch; margin: auto; padding: 1rem; }
dt { font-weight: 600; }
dd { margin: 0 0 1rem; }
img, video { max-width: 100%; height: auto; }
</style>`

type flexiblePresentation struct {
	Locale, Layout, Label string
	Fields                article.ThemeFields
	Order                 []string
	// Design is the row's design settings; a layout partial puts
	// {{.Design.Class}} on its outer element and {{.Design.Element "title"}}
	// on its elements.
	Design article.DesignView
}

func flexibleRow(locale string, row *article.FlexibleRow) *flexiblePresentation {
	if row == nil {
		return nil
	}
	label := row.Label
	if label == "" {
		label = row.Key
	}
	return &flexiblePresentation{Locale: locale, Layout: row.Key, Label: label, Fields: row.Fields, Order: row.Order, Design: row.Design}
}

type flexiblePage struct {
	Render bool
	Row    *flexiblePresentation
}

func compileFlexibleEntries(partials sharedPartials, funcs template.FuncMap, budget *int) (map[string]*template.Template, *template.Template, error) {
	const builtin = "default-flexible"
	fallback, err := template.New(builtin).Funcs(template.FuncMap{
		"rtl":            i18n.RTL,
		"renderField":    renderField,
		"flexibleValue":  flexibleValue,
		"flexibleFields": orderedFlexibleFields,
	}).Parse(fmt.Sprintf(flexibleDocument, flexibleFallbackStyle, builtin+"-row") + defaultFlexibleHTML)
	if err != nil {
		return nil, nil, err
	}
	if err := fallback.Execute(io.Discard, flexiblePage{Render: true, Row: &flexiblePresentation{Locale: "en"}}); err != nil {
		return nil, nil, err
	}
	entries := make(map[string]*template.Template)
	for _, name := range slices.Sorted(maps.Keys(partials)) {
		key := flexiblePartialLayout(strings.TrimPrefix(name, partPrefix))
		if key == "" {
			continue
		}
		entry, err := template.New("flexible-row").Funcs(funcs).Option("missingkey=error").Parse(fmt.Sprintf(flexibleDocument, "", name))
		if err != nil {
			return nil, nil, err
		}
		if err := partials.compose(entry, budget); err != nil {
			return nil, nil, err
		}
		// Check the HTML contexts with the real partial graph without requiring
		// a theme's schema-specific fields to exist in a synthetic row.
		if err := entry.Execute(io.Discard, flexiblePage{Row: &flexiblePresentation{Locale: "en"}}); err != nil {
			return nil, nil, fmt.Errorf("validate flexible layout partial %q: %w", name, err)
		}
		entries[key] = entry
	}
	return entries, fallback, nil
}

// RenderFlexibleRow writes a standalone HTML document for an approved row.
func (r *Renderer) RenderFlexibleRow(w io.Writer, locale string, row article.FlexibleRow) error {
	if tag, err := i18n.ParseLocale(locale); err == nil {
		locale = tag.String()
	} else {
		locale = r.themeBundle.DefaultLocale()
	}
	entry := r.flexibleEntries[row.Key]
	if entry == nil {
		entry = r.flexibleFallback
	}
	return entry.Execute(&pageWriter{w: w, remaining: maxPageBytes}, flexiblePage{Render: true, Row: flexibleRow(locale, &row)})
}

func (r *Renderer) renderFlexibleFragment(w io.Writer, locale string, row *article.FlexibleRow) error {
	data := flexibleRow(locale, row)
	if entry := r.flexibleEntries[row.Key]; entry != nil {
		return entry.ExecuteTemplate(w, partPrefix+"layout-"+row.Key+".html", data)
	}
	return r.flexibleFallback.ExecuteTemplate(w, "default-flexible-inline", data)
}

type keyedFlexibleField struct {
	Key   string
	Field *article.ThemeField
}

func orderedFlexibleFields(fields article.ThemeFields, order []string) []keyedFlexibleField {
	if len(order) == 0 {
		order = slices.Sorted(maps.Keys(fields))
	}
	selected := make([]keyedFlexibleField, 0, len(order))
	for _, key := range order {
		if field := fields[key]; field != nil {
			selected = append(selected, keyedFlexibleField{Key: key, Field: field})
		}
	}
	return selected
}

type flexibleFieldValue struct {
	Scalar template.HTML
	Links  []article.ArticleLink
	Images []article.BlockImage
	Rows   []article.ThemeRow
}

func flexibleValue(field *article.ThemeField) *flexibleFieldValue {
	if field == nil || field.State == "null" {
		return nil
	}
	switch value := field.Value.(type) {
	case []article.ArticleLink:
		if len(value) > 0 {
			return &flexibleFieldValue{Links: value}
		}
	case []article.BlockImage:
		if len(value) > 0 {
			return &flexibleFieldValue{Images: value}
		}
	case []article.ThemeRow:
		if len(value) > 0 {
			return &flexibleFieldValue{Rows: value}
		}
	default:
		if scalar := renderField(field); scalar != "" {
			return &flexibleFieldValue{Scalar: scalar}
		}
	}
	return nil
}
