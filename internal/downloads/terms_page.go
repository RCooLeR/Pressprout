package downloads

import (
	"html/template"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/i18n"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type termsMessages struct {
	Title, Token, Continue, Accepted, Submit, Download, Review, Pending, Stale, Unavailable, Notes string
}

// downloadTermsMessages are the page's texts in a language, from the public text catalogs.
func downloadTermsMessages(locale string) termsMessages {
	text := func(english string) string { return i18n.Public.Get(locale, "downloads", english) }
	return termsMessages{
		Title: text("Download terms"), Token: text("Download token"), Continue: text("Review terms"),
		Accepted: text("I accept these download terms."), Submit: text("Accept terms"), Download: text("Download file"),
		Review: text("Review download terms"), Pending: text("Review and accept the terms before downloading."),
		Stale: text("The download terms changed. Review the current terms before accepting."), Unavailable: text("The download terms are unavailable."),
		Notes: text("What is new in this version"),
	}
}

var downloadTermsPage = template.Must(template.New("terms").Funcs(template.FuncMap{"rtl": i18n.RTL}).Parse(`<!doctype html>
<html lang="{{.Locale}}"{{if rtl .Locale}} dir="rtl"{{end}}>
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>{{.Messages.Title}}</title></head>
<body><main>
<h1>{{.Messages.Title}}</h1>
{{if eq .Mode "token"}}
<form method="post" action="{{.TermsPath}}">
<label>{{.Messages.Token}} <input type="password" name="token" required maxlength="128" autocomplete="off" spellcheck="false"></label>
<button type="submit">{{.Messages.Continue}}</button>
</form>
{{else if eq .Mode "terms"}}
{{if .Notes}}<section><h2>{{.Messages.Notes}}</h2><p>{{range $index, $line := .NoteLines}}{{if $index}}<br>{{end}}{{$line}}{{end}}</p></section>{{end}}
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
	locale := i18n.NegotiateLocale(r.Header.Values("Accept-Language"), i18n.Public.Locales(), "en")
	messages := downloadTermsMessages(locale)
	data := struct {
		Locale, Mode, Message, TermsPath, DownloadPath string
		Messages                                       termsMessages
		Review                                         bool
		Lines, NoteLines                               []string
		storage.DownloadGrantTerms
	}{
		Locale: locale, Mode: mode, Message: messages.Unavailable,
		TermsPath: PathPrefix + id.String() + "/terms", DownloadPath: PathPrefix + id.String(),
		Messages: messages, DownloadGrantTerms: terms, Lines: strings.Split(terms.Text, "\n"),
		NoteLines: strings.Split(strings.ReplaceAll(terms.Notes, "\r\n", "\n"), "\n"),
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
