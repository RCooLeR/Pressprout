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
	"pressprout/internal/rendering"
	"pressprout/internal/seo"
	"pressprout/internal/storage"
)

const articleLanguageParam = "_pressprout_language"

type articleLanguageReader interface {
	PublicArticleLanguages(context.Context, uuid.UUID, uuid.UUID, string) (storage.ArticleLanguages, error)
}

// Older installed themes can still link to the standalone chooser.
var languagePicker = template.Must(template.New("article languages").Funcs(template.FuncMap{"rtl": i18n.RTL}).Parse(`<!doctype html>
<html lang="{{.Locale}}"{{if rtl .Locale}} dir="rtl"{{end}}><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}}</title></head><body><main><h1>{{.Title}}</h1><ul>{{range .Choices}}
<li>{{if .URL}}<a href="{{.URL}}"{{if .Current}} aria-current="page"{{end}}><bdi lang="{{.Locale}}">{{.Label}}</bdi></a>{{else}}<bdi lang="{{.Locale}}">{{.Label}}</bdi>{{end}}
{{with .Note}} ({{.}}){{end}}</li>{{end}}</ul>
</main></body></html>`))

// The URL of a missing edition resolves the choice again when clicked. A newly
// published translation can therefore supersede the fallback on an open page.
func articleLanguageChoices(ui, current, fallback, selector string, locales []string, paths map[string]string) []rendering.ArticleTranslation {
	fallbackAvailable := paths[fallback] != "" && slices.Contains(locales, fallback)
	choices := make([]rendering.ArticleTranslation, 0, len(locales))
	for _, locale := range locales {
		choice := rendering.ArticleTranslation{Locale: locale, Label: display.Self.Name(language.Make(locale)), Current: locale == current}
		switch {
		case paths[locale] != "":
			choice.URL, choice.TargetLocale = paths[locale], locale
		case fallbackAvailable:
			choice.URL, choice.TargetLocale = selector+"="+url.QueryEscape(locale), fallback
			choice.Note = publicText(ui, "Opens in") + " " + display.Self.Name(language.Make(fallback))
		default:
			choice.Note = publicText(ui, "Translation unavailable")
		}
		choices = append(choices, choice)
	}
	return choices
}

func (h *publicHandler) articleTranslations(ctx context.Context, page storage.PublicPage, canonical string, editions []seo.Alternate, layout storage.LanguageLayout) ([]rendering.ArticleTranslation, error) {
	locales := make([]string, 0, len(editions))
	paths := make(map[string]string, len(editions))
	for _, edition := range editions {
		locales = append(locales, edition.Locale)
		paths[edition.Locale] = edition.URL
	}
	if h.articleLanguages != nil {
		locales = layout.Locales
		if !slices.Contains(locales, page.Locale) {
			locales = append(slices.Clone(locales), page.Locale)
		}
		// The SEO list omits very large groups. The bounded lookup also serves
		// readers that provide the selector without a separate host layout.
		_, hasLayout := h.lookup.(languageLayoutReader)
		if len(editions) == 0 || !hasLayout {
			result, err := h.articleLanguages.PublicArticleLanguages(ctx, h.siteID, h.hostID, page.Path)
			if errors.Is(err, storage.ErrNotFound) {
				return nil, nil
			}
			if err != nil {
				return nil, err
			}
			locales = result.Locales
			clear(paths)
			for _, edition := range result.Editions {
				if u, ok := seo.AbsoluteURL(h.origin, edition.Path); ok {
					paths[edition.Locale] = u.String()
				}
			}
		}
	}
	if paths[page.Locale] != canonical {
		return nil, nil
	}
	return articleLanguageChoices(page.Locale, page.Locale, h.contentFallbackLocale, canonical+"?"+articleLanguageParam, locales, paths), nil
}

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
	ui := i18n.NegotiateLocale(r.Header.Values("Accept-Language"), i18n.Public.Locales(), "en")
	data := struct {
		Locale, Title string
		Choices       []rendering.ArticleTranslation
	}{ui, publicText(ui, "Choose a language"), articleLanguageChoices(ui, result.Current, fallback, "?"+articleLanguageParam, result.Locales, paths)}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Language", ui)
	if r.Method != http.MethodHead {
		_ = languagePicker.Execute(w, data)
	}
}
