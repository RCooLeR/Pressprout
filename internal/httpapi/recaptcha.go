package httpapi

import (
	"errors"
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/recaptcha"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) registerRecaptcha() {
	a.mux.HandleFunc("GET /api/v1/recaptcha/settings", a.auth(a.readRecaptchaSettings))
	a.mux.HandleFunc("PUT /api/v1/recaptcha/settings", a.auth(a.saveRecaptchaSettings))
}

// recaptchaView pairs the public settings with what only the server knows: whether a
// secret key was loaded. The secret itself is never returned.
type recaptchaView struct {
	Settings         storage.RecaptchaSettings `json:"settings"`
	SecretConfigured bool                      `json:"secret_configured"`
	TestKey          bool                      `json:"test_key"`
}

func (a *API) recaptchaView(settings storage.RecaptchaSettings) recaptchaView {
	return recaptchaView{Settings: settings, SecretConfigured: a.recaptchaSecretConfigured, TestKey: settings.SiteKey == recaptcha.TestSiteKey}
}

// formsOperator is the authority that manages public forms: a site-wide forms or settings grant.
func formsOperator(w http.ResponseWriter, p access.Principal) bool {
	if p.Access.Site(access.Settings) || p.Access.Site(access.Forms) {
		return true
	}
	problem(w, http.StatusForbidden, "forbidden", "Public form protection requires a site-wide forms or settings grant.")
	return false
}

func (a *API) readRecaptchaSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !formsOperator(w, p) {
		return
	}
	settings, err := a.store.ReadRecaptchaSettings(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a.recaptchaView(settings))
}

func (a *API) saveRecaptchaSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !formsOperator(w, p) {
		return
	}
	var in struct {
		ExpectedVersion *int64 `json:"expected_version"`
		Enabled         bool   `json:"enabled"`
		SiteKey         string `json:"site_key"`
	}
	if !decode(w, r, &in, 2<<10) {
		return
	}
	if in.ExpectedVersion == nil || *in.ExpectedVersion < 0 {
		problem(w, http.StatusUnprocessableEntity, "expected-version", "Provide the current reCAPTCHA settings version (0 before the first save).")
		return
	}
	saved, err := a.store.SaveRecaptchaSettings(r.Context(), a.siteID, *in.ExpectedVersion, storage.RecaptchaSettings{Enabled: in.Enabled, SiteKey: in.SiteKey})
	switch {
	case errors.Is(err, storage.ErrInvalid):
		problem(w, http.StatusUnprocessableEntity, "invalid-recaptcha-settings", err.Error())
		return
	case errors.Is(err, storage.ErrConflict):
		problem(w, http.StatusConflict, "stale", "reCAPTCHA settings changed elsewhere. Reload and try again.")
		return
	case err != nil:
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a.recaptchaView(saved))
}
