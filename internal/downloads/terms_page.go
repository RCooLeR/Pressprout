package downloads

import (
	"html/template"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"pressprout/internal/i18n"
	"pressprout/internal/storage"
)

type termsMessages struct {
	Title, Token, Continue, Accepted, Submit, Download, Review, Pending, Stale, Unavailable string
}

var downloadTermsMessages = map[string]termsMessages{
	"en": {
		Title: "Download terms", Token: "Download token", Continue: "Review terms",
		Accepted: "I accept these download terms.", Submit: "Accept terms", Download: "Download file",
		Review: "Review download terms", Pending: "Review and accept the terms before downloading.",
		Stale: "The download terms changed. Review the current terms before accepting.", Unavailable: "The download terms are unavailable.",
	},
	"uk": {
		Title: "Умови завантаження", Token: "Токен завантаження", Continue: "Переглянути умови",
		Accepted: "Я приймаю ці умови завантаження.", Submit: "Прийняти умови", Download: "Завантажити файл",
		Review: "Переглянути умови завантаження", Pending: "Перегляньте й прийміть умови перед завантаженням.",
		Stale: "Умови завантаження змінилися. Перегляньте чинні умови, перш ніж приймати їх.", Unavailable: "Умови завантаження недоступні.",
	},
}

var downloadTermsPage = template.Must(template.New("terms").Parse(`<!doctype html>
<html lang="{{.Locale}}">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>{{.Messages.Title}}</title></head>
<body><main>
<h1>{{.Messages.Title}}</h1>
{{if eq .Mode "token"}}
<form method="post" action="{{.TermsPath}}">
<label>{{.Messages.Token}} <input type="password" name="token" required maxlength="128" autocomplete="off" spellcheck="false"></label>
<button type="submit">{{.Messages.Continue}}</button>
</form>
{{else if eq .Mode "terms"}}
{{if .Text}}<p>{{range $index, $line := .Lines}}{{if $index}}<br>{{end}}{{$line}}{{end}}</p>{{end}}
{{if .Accepted}}<p><a href="{{.DownloadPath}}">{{.Messages.Download}}</a></p>{{else}}
<form method="post" action="{{.TermsPath}}">
<input type="hidden" name="version" value="{{.Version}}">
<label><input type="checkbox" name="accepted" value="true" required> {{.Messages.Accepted}}</label>
<button type="submit">{{.Messages.Submit}}</button>
</form>
{{end}}
{{else}}<p>{{.Message}}</p>{{if .Review}}<p><a href="{{.TermsPath}}">{{.Messages.Review}}</a></p>{{end}}
{{end}}
</main></body></html>`))

func writeTermsPage(w http.ResponseWriter, r *http.Request, id uuid.UUID, status int, mode string, terms storage.DownloadGrantTerms) {
	locale := i18n.NegotiateLocale(r.Header.Values("Accept-Language"), []string{"en", "uk"}, "en")
	messages := downloadTermsMessages[locale]
	data := struct {
		Locale, Mode, Message, TermsPath, DownloadPath string
		Messages                                       termsMessages
		Review                                         bool
		Lines                                          []string
		storage.DownloadGrantTerms
	}{
		Locale: locale, Mode: mode, Message: messages.Unavailable,
		TermsPath: PathPrefix + id.String() + "/terms", DownloadPath: PathPrefix + id.String(),
		Messages: messages, DownloadGrantTerms: terms, Lines: strings.Split(terms.Text, "\n"),
	}
	switch status {
	case http.StatusPreconditionRequired:
		data.Message, data.Review = messages.Pending, true
	case http.StatusPreconditionFailed:
		data.Message, data.Review = messages.Stale, true
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Language", locale)
	w.Header().Add("Vary", "Accept-Language")
	if mode != "error" {
		// Native form navigation needs its Origin header for the POST check.
		// The same-origin referrer policy still withholds the grant path from other sites.
		w.Header().Set("Referrer-Policy", "same-origin")
	}
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_ = downloadTermsPage.Execute(w, data)
	}
}
