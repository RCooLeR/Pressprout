package downloads

import (
	"context"
	"errors"
	"html/template"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/i18n"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (h *downloadHandler) passwordCookie(id uuid.UUID) string {
	name := "pressprout-download-proof-" + id.String()
	if h.origin.Scheme == "https" {
		name = "__Secure-" + name
	}
	return name
}

func (h *downloadHandler) downloadPasswordProof(r *http.Request, id uuid.UUID) storage.DownloadPasswordProof {
	if !h.secureTermsForm() {
		return storage.DownloadPasswordProof{}
	}
	cookies := r.CookiesNamed(h.passwordCookie(id))
	if len(cookies) != 1 {
		return storage.DownloadPasswordProof{}
	}
	return storage.DownloadPasswordProof{Origin: h.origin.String(), Cookie: cookies[0].Value}
}

func passwordLink(w http.ResponseWriter, id uuid.UUID) {
	w.Header().Set("Link", "<"+PathPrefix+id.String()+`/unlock>; rel="authenticate"`)
}

func (h *downloadHandler) passwordRequired(w http.ResponseWriter, r *http.Request, id uuid.UUID, api bool) {
	if !h.secureTermsForm() {
		downloadError(w, r, http.StatusServiceUnavailable)
		return
	}
	termsHeaders(w)
	passwordLink(w, id)
	if api || termsJSONRequested(r) {
		writeTermsJSON(w, r, http.StatusPreconditionRequired, map[string]string{"error": "package_password_required"})
		return
	}
	writePasswordPage(w, r, id, http.StatusPreconditionRequired)
}

func (h *downloadHandler) servePasswordUnlock(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	termsHeaders(w)
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, HEAD, POST")
		downloadError(w, r, http.StatusMethodNotAllowed)
		return
	}
	credential := h.downloadCredential(r, id)
	if credential.digest == "" || !h.secureTermsForm() {
		downloadError(w, r, http.StatusNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	gate, err := h.store.DownloadGrantPassword(ctx, h.siteID, id, credential.digest)
	if err != nil {
		downloadError(w, r, termsStatus(err))
		return
	}
	if gate.Verifier == "" {
		downloadError(w, r, http.StatusNotFound)
		return
	}
	if r.Method != http.MethodPost {
		writePasswordPage(w, r, id, http.StatusOK)
		return
	}
	h.unlockPassword(w, r.WithContext(ctx), id, credential.digest, gate)
}

func (h *downloadHandler) unlockPassword(w http.ResponseWriter, r *http.Request, id uuid.UUID, digest string, gate storage.DownloadGrantPassword) {
	if origins := r.Header.Values("Origin"); len(origins) != 1 || origins[0] != h.origin.String() {
		downloadError(w, r, http.StatusForbidden)
		return
	}
	if media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || media != "application/x-www-form-urlencoded" {
		downloadError(w, r, http.StatusUnsupportedMediaType)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxTermsRequestBytes)
	if r.ParseForm() != nil || len(r.PostForm) != 1 || len(r.PostForm["password"]) != 1 {
		downloadError(w, r, http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	wait, err := h.store.ReserveSignIn(ctx, h.siteID, time.Now(), storage.DownloadPasswordSourceLimit.Window,
		storage.DownloadPasswordSourceLimit.Bucket(h.siteID, httpserver.ClientIP(r).String()),
		storage.DownloadPasswordPackageLimit.Bucket(h.siteID, gate.PackageID.String()))
	if err != nil {
		downloadError(w, r, http.StatusServiceUnavailable)
		return
	}
	if wait > 0 {
		w.Header().Set("Retry-After", strconv.FormatInt(int64((wait+time.Second-1)/time.Second), 10))
		downloadError(w, r, http.StatusTooManyRequests)
		return
	}
	select {
	case h.passwordSlots <- struct{}{}:
	case <-ctx.Done():
		downloadError(w, r, http.StatusServiceUnavailable)
		return
	}
	matched := access.PasswordMatches(gate.Verifier, r.PostForm.Get("password"))
	<-h.passwordSlots
	if !matched {
		writePasswordPage(w, r, id, http.StatusForbidden)
		return
	}
	// Hashing can outlive a policy change or grant/account revocation.
	current, err := h.store.DownloadGrantPassword(ctx, h.siteID, id, digest)
	if err != nil {
		downloadError(w, r, termsStatus(err))
		return
	}
	if current != gate {
		downloadError(w, r, http.StatusConflict)
		return
	}
	proof, expires, err := current.Proof(h.origin.String(), time.Now())
	if errors.Is(err, storage.ErrNotFound) {
		downloadError(w, r, http.StatusNotFound)
		return
	}
	if err != nil {
		downloadError(w, r, http.StatusServiceUnavailable)
		return
	}
	path := PathPrefix + id.String()
	http.SetCookie(w, &http.Cookie{Name: h.passwordCookie(id), Value: proof, Path: path,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, Expires: expires})
	w.Header().Set("Location", path+"/terms")
	w.WriteHeader(http.StatusSeeOther)
}

var downloadPasswordPage = template.Must(template.New("download-password").Funcs(template.FuncMap{"rtl": i18n.RTL}).Parse(`<!doctype html>
<html lang="{{.Locale}}"{{if rtl .Locale}} dir="rtl"{{end}}>
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>{{.Title}}</title></head>
<body><main>
<h1>{{.Title}}</h1>
{{if .Wrong}}<p role="alert">{{.Incorrect}}</p>{{end}}
<form method="post" action="{{.Action}}">
<label>{{.Label}} <input type="password" name="password" required autocomplete="current-password"></label>
<button type="submit">{{.Submit}}</button>
</form>
</main></body></html>`))

func writePasswordPage(w http.ResponseWriter, r *http.Request, id uuid.UUID, status int) {
	locale := i18n.NegotiateLocale(r.Header.Values("Accept-Language"), i18n.Public.Locales(), "en")
	text := func(english string) string { return i18n.Public.Get(locale, "downloads", english) }
	data := struct {
		Locale, Title, Label, Submit, Incorrect, Action string
		Wrong                                           bool
	}{locale, text("Password-protected download"), text("Package password"), text("Unlock download"), text("The package password did not match."),
		PathPrefix + id.String() + "/unlock", status == http.StatusForbidden}
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Language", locale)
	w.Header().Add("Vary", "Accept-Language")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_ = downloadPasswordPage.Execute(w, data)
	}
}
