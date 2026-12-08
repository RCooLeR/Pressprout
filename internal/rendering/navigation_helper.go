package rendering

import (
	"html/template"
	"strings"

	article "github.com/RCooLeR/Pressprout/internal/content"
)

// Shared theme partials deliberately cannot recurse. This host helper renders
// the already authorized menu tree without dropping deeper menu levels.
var navigationTemplate = template.Must(template.New("navigation").Parse(`{{if .Items}}<nav aria-label="{{.Label}}">{{template "items" .Items}}</nav>{{end}}
{{define "items"}}<ul>{{range .}}<li{{with .Class}} class="{{.}}"{{end}}>{{if .Group}}<span>{{.Label}}</span>{{else}}<a href="{{.URL}}"{{if .NewTab}} target="_blank"{{end}}{{with .LinkRel}} rel="{{.}}"{{end}}{{with .Title}} title="{{.}}"{{end}}>{{.Label}}</a>{{end}}{{with .Children}}{{template "items" .}}{{end}}</li>{{end}}</ul>{{end}}`))

func renderNavigation(items []article.NavigationLink, label string) (template.HTML, error) {
	var result strings.Builder
	err := navigationTemplate.Execute(&pageWriter{w: &result, remaining: maxPageBytes}, struct {
		Items []article.NavigationLink
		Label string
	}{items, label})
	if err != nil {
		return "", err
	}
	// Only this contextually escaped host template creates the HTML value.
	return template.HTML(result.String()), nil
}
