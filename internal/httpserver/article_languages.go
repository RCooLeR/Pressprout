package httpserver

import (
	"context"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"slices"

	"github.com/google/uuid"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
	"pressprout/internal/i18n"
	"pressprout/internal/seo"
	"pressprout/internal/storage"
)

const articleLanguageParam = "_pressprout_language"

type articleLanguageReader interface {
	PublicArticleLanguages(context.Context, uuid.UUID, uuid.UUID, string) (storage.ArticleLanguages, error)
}

var languagePicker = template.Must(template.New("article languages").Parse(`<!doctype html>
<html lang="{{.Locale}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}}</title></head><body><main><h1>{{.Title}}</h1><ul>{{range .Choices}}
<li>{{if .URL}}<a href="{{.URL}}"{{if .Current}} aria-current="page"{{end}}><span lang="{{.Locale}}">{{.Name}}</span></a>{{else}}<span lang="{{.Locale}}">{{.Name}}</span>{{end}}
{{if .Fallback}} ({{$.FallbackLabel}} <span lang="{{.Fallback}}">{{.FallbackName}}</span>){{else if not .URL}} ({{$.MissingLabel}}){{end}}</li>{{end}}</ul>
</main></body></html>`))

func (h *publicHandler) serveArticleLanguage(ctx context.Context, w http.ResponseWriter, r *http.Request, path string) {
	w.Header().Set("X-Robots-Tag", "noindex, follow")
	params, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(params) != 1 || len(params[articleLanguageParam]) != 1 {
		publicError(w, r, http.StatusBadRequest)
		return
	}
	requested := params.Get(articleLanguageParam)
	if requested != "" {
		if locale, err := storage.CanonicalLocale(requested); err != nil || locale != requested {
			publicError(w, r, http.StatusBadRequest)
			return
		}
	}
	result, err := h.articleLanguages.PublicArticleLanguages(ctx, h.siteID, h.hostID, path)
	if errors.Is(err, storage.ErrInvalid) {
		publicError(w, r, http.StatusBadRequest)
		return
	}
	if errors.Is(err, storage.ErrNotFound) {
		publicError(w, r, http.StatusNotFound)
		return
	}
	if err != nil {
		publicError(w, r, http.StatusServiceUnavailable)
		return
	}
	// A language that has no public sibling can be offered only if the site
	// configured it. Draft-only siblings never expand this list.
	paths := make(map[string]string, len(result.Editions))
	for _, edition := range result.Editions {
		if canonical, ok := seo.AbsoluteURL(h.origin, edition.Path); ok {
			if edition.Locale == result.Current && canonical.EscapedPath() != path {
				publicError(w, r, http.StatusNotFound)
				return
			}
			paths[edition.Locale] = canonical.String()
		}
	}
	fallback := h.contentFallbackLocale
	if requested != "" {
		if !slices.Contains(result.Locales, requested) {
			publicError(w, r, http.StatusNotFound)
			return
		}
		destination := paths[requested]
		if destination == "" {
			destination = paths[fallback]
		}
		if destination == "" {
			publicError(w, r, http.StatusNotFound)
			return
		}
		// The reader lands on the real canonical URL. A later publication or
		// withdrawal can change this choice immediately on every serving node.
		w.Header().Set("Location", destination)
		w.WriteHeader(http.StatusFound)
		return
	}
	type choice struct {
		Locale, Name, URL, Fallback, FallbackName string
		Current                                   bool
	}
	ui := i18n.NegotiateLocale(r.Header.Values("Accept-Language"), []string{"en", "uk"}, "en")
	data := struct {
		Locale, Title, FallbackLabel, MissingLabel string
		Choices                                    []choice
	}{Locale: ui, Title: "Choose a language", FallbackLabel: "Opens in", MissingLabel: "Translation unavailable"}
	if ui == "uk" {
		data.Title, data.FallbackLabel, data.MissingLabel = "Обрати мову", "Відкриється мовою", "Переклад недоступний"
	}
	for _, locale := range result.Locales {
		item := choice{Locale: locale, Name: display.Self.Name(language.Make(locale)), Current: locale == result.Current}
		if paths[locale] != "" || paths[fallback] != "" {
			item.URL = "?" + url.Values{articleLanguageParam: {locale}}.Encode()
			if paths[locale] == "" {
				item.Fallback, item.FallbackName = fallback, display.Self.Name(language.Make(fallback))
			}
		}
		data.Choices = append(data.Choices, item)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Language", ui)
	if r.Method != http.MethodHead {
		_ = languagePicker.Execute(w, data)
	}
}
