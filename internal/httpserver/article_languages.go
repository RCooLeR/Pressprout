package httpserver

import (
	"bytes"
	"context"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/google/uuid"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
	"pressprout/internal/content"
	"pressprout/internal/i18n"
	"pressprout/internal/rendering"
	"pressprout/internal/seo"
	"pressprout/internal/storage"
)

const (
	articleLanguageParam = "_pressprout_language"
	languageChoiceListID = "pressprout-language-choices"
)

type articleLanguageReader interface {
	PublicArticleLanguages(context.Context, uuid.UUID, uuid.UUID, string) (storage.ArticleLanguages, error)
}

var languagePicker = template.Must(template.New("article languages").Parse(`<!doctype html>
<html lang="{{.Locale}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}}</title></head><body><main><h1>{{.Title}}</h1><ul>{{range .Choices}}
<li>{{if .URL}}<a href="{{.URL}}"{{if .Current}} aria-current="page"{{end}}><span lang="{{.Locale}}">{{.Name}}</span></a>{{else}}<span lang="{{.Locale}}">{{.Name}}</span>{{end}}
{{if .Fallback}} ({{$.FallbackLabel}} <span lang="{{.Fallback}}">{{.FallbackName}}</span>){{else if not .URL}} ({{$.MissingLabel}}){{end}}</li>{{end}}</ul>
</main></body></html>`))

var languagePickerHead = template.Must(template.New("language chooser head").Parse(`<title>{{.}}</title><meta name="robots" content="noindex, follow">`))

type languageChoice struct {
	Locale, Name, URL, Fallback, FallbackName string
	Current                                   bool
}

type languagePickerPage struct {
	Locale, Title, FallbackLabel, MissingLabel string
	Choices                                    []languageChoice
}

func languagePickerLabels(locale string, choices []languageChoice) languagePickerPage {
	return languagePickerPage{
		Locale: locale, Title: publicText(locale, "Choose a language"), FallbackLabel: publicText(locale, "Opens in"),
		MissingLabel: publicText(locale, "Translation unavailable"), Choices: choices,
	}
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
	choices := make([]languageChoice, 0, len(result.Locales))
	for _, locale := range result.Locales {
		item := languageChoice{Locale: locale, Name: display.Self.Name(language.Make(locale)), Current: locale == result.Current}
		if paths[locale] != "" || paths[fallback] != "" {
			item.URL = "?" + url.Values{articleLanguageParam: {locale}}.Encode()
			if paths[locale] == "" {
				item.Fallback, item.FallbackName = fallback, display.Self.Name(language.Make(fallback))
			}
		}
		choices = append(choices, item)
	}
	data := languagePickerLabels(result.Current, choices)
	if canonical := paths[result.Current]; canonical != "" {
		if body := h.themedLanguagePicker(ctx, data, canonical+"?"+articleLanguageParam); body != nil {
			writeCollection(w, r, data.Locale, "text/html; charset=utf-8", body)
			return
		}
	}
	ui := i18n.NegotiateLocale(r.Header.Values("Accept-Language"), i18n.Public.Locales(), "en")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Language", ui)
	if r.Method != http.MethodHead {
		_ = languagePicker.Execute(w, languagePickerLabels(ui, choices))
	}
}

// The chooser is system content. Use the theme's generic article entry and
// public branding without loading either edition's article body or fields.
func (h *publicHandler) themedLanguagePicker(ctx context.Context, data languagePickerPage, address string) []byte {
	theme, err := h.theme(ctx)
	if err != nil || theme == nil {
		return nil
	}
	entry := theme.ArticleTemplateName(uuid.Nil, "", "")
	if strings.HasPrefix(theme.TemplateSource(entry), "builtin/") {
		return nil
	}
	navigation, err := h.navigation.links(ctx, data.Locale, theme.NavigationMenu(entry))
	if err != nil {
		return nil
	}
	dates, err := h.navigation.dates(ctx)
	if err != nil {
		return nil
	}
	var profile storage.SiteProfile
	if reader, ok := h.lookup.(searchProfileReader); ok {
		profile, err = reader.PublicSiteProfile(ctx, h.siteID, h.hostID, data.Locale)
		if err != nil {
			return nil
		}
	}
	var head, body bytes.Buffer
	if err := languagePickerHead.Execute(&head, data.Title); err != nil {
		return nil
	}
	err = theme.Render(&body, rendering.Page{
		Locale: data.Locale, Title: data.Title, CanonicalURL: address, Head: template.HTML(head.String()),
		Navigation: navigation, Dates: dates, SiteTitle: profile.SiteTitle, Tagline: profile.Tagline,
		PreparedBlocks: []content.Block{data.languageList()},
	})
	// Older themes that omit body blocks cannot show the chooser. Keep the
	// standalone page available when the theme fails or drops the chooser.
	if err != nil || !bytes.Contains(body.Bytes(), []byte(`id="`+languageChoiceListID+`"`)) {
		return nil
	}
	return body.Bytes()
}

func (data languagePickerPage) languageList() content.Block {
	list := content.List{ID: languageChoiceListID}
	for _, choice := range data.Choices {
		runs := []content.Run{{Text: choice.Name, Href: choice.URL, Language: choice.Locale, Current: choice.Current}}
		switch {
		case choice.Fallback != "":
			runs = append(runs, content.Run{Text: " (" + data.FallbackLabel + " "},
				content.Run{Text: choice.FallbackName, Language: choice.Fallback}, content.Run{Text: ")"})
		case choice.URL == "":
			runs = append(runs, content.Run{Text: " (" + data.MissingLabel + ")"})
		}
		list.Items = append(list.Items, content.ListItem{ID: languageChoiceListID + "-" + choice.Locale, Runs: runs})
	}
	return content.Block{Type: "list", List: &list}
}
