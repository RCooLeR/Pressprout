package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/consentservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/consent"
)

func (a *API) registerConsent() {
	a.mux.HandleFunc("GET /api/v1/consent/settings", a.auth(a.consentSettings))
	a.mux.HandleFunc("PUT /api/v1/consent/settings", a.auth(a.consentSettings))
	a.mux.HandleFunc("GET /api/v1/consent/policies", a.auth(a.consentPolicies))
	a.mux.HandleFunc("GET /api/v1/consent/receipts", a.auth(a.consentReceipts))
}
func (a *API) consentSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	op := "getConsentSettings"
	if r.Method == http.MethodPut {
		op = "setConsentSettings"
	}
	a.sessionConsent(w, r, p, op)
}
func (a *API) consentPolicies(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionConsent(w, r, p, "getConsentPolicies")
}
func (a *API) consentReceipts(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionConsent(w, r, p, "getConsentReceipts")
}
func (a *API) sessionConsent(w http.ResponseWriter, r *http.Request, p access.Principal, op string) {
	if !p.Access.Site(access.Settings) {
		problem(w, 403, "forbidden", "Consent settings and history require a site-wide operator grant.")
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	a.authorityConsent(w, r, storage.OperationAuthority(authority), op)
}
func (a *API) authorityConsent(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, op string) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	ctx := r.Context()
	service := consentservice.Service{Store: a.store, CurrentTheme: a.currentTheme}
	// Authenticate before reporting parser or precondition errors.
	if _, err := a.store.PrepareSiteOperation(ctx, authority, op); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	if op == "getConsentPolicies" || op == "getConsentReceipts" {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(query) > 0 && (len(query) != 1 || len(query["cursor"]) != 1) {
			problem(w, 400, "query", "Only a single consent history cursor is allowed.")
			return
		}
	} else if authority.Kind != storage.EditorialSession && (r.URL.RawQuery != "" || r.URL.ForceQuery) {
		problem(w, 400, "query", "Consent operations do not accept query parameters.")
		return
	}
	var body []byte
	var release storage.OperationRelease
	var err error
	var conflict bool
	var version int64
	switch op {
	case "getConsentSettings":
		var result consentservice.Result[consentservice.Settings]
		result, err = service.Read(ctx, authority)
		if err == nil {
			release = result.Release
			version = result.Data.Version
			body, err = consentservice.EncodeAndFence(ctx, service, result)
		}
	case "getConsentPolicies":
		var result consentservice.Result[consentservice.Policies]
		result, err = service.HistoryPolicies(ctx, authority, r.URL.Query().Get("cursor"))
		if err == nil {
			release = result.Release
			body, err = consentservice.EncodeAndFence(ctx, service, result)
		}
	case "getConsentReceipts":
		var result consentservice.Result[consentservice.Receipts]
		result, err = service.HistoryReceipts(ctx, authority, r.URL.Query().Get("cursor"))
		if err == nil {
			release = result.Release
			body, err = consentservice.EncodeAndFence(ctx, service, result)
		}
	case "setConsentSettings":
		var expected int64
		var ok bool
		expected, ok = requiredVersion(w, r, 0, "consent settings")
		if !ok {
			return
		}
		var input consentservice.Input
		if !decode(w, r, &input, consent.MaxPolicyBytes) {
			return
		}
		var setting storage.ConsentSetting
		setting, err = input.Setting()
		if err != nil {
			problem(w, 422, "consent", "Choose whether to enable consent controls.")
			return
		}
		var result consentservice.Result[consentservice.Settings]
		result, conflict, err = service.Write(ctx, authority, expected, setting)
		if err == nil {
			release = result.Release
			version = result.Data.Version
			body, err = consentservice.EncodeAndFence(ctx, service, result)
		}
	default:
		err = storage.ErrEditorialCredentials
	}
	if err != nil {
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) || release.Committed() {
			problem(w, 503, "outcome-unknown", "Consent settings may have been saved. Reload before retrying.")
			return
		}
		if op == "setConsentSettings" && errors.Is(err, storage.ErrInvalid) {
			problem(w, 422, "consent", "Provide valid notices, optional service declarations and retention durations. Configure GA4 through measurement settings.")
			return
		}
		editorialAuthorityFailure(w, err)
		return
	}
	if op == "getConsentSettings" || op == "setConsentSettings" {
		w.Header().Set("ETag", versionTag(version))
	}
	if conflict {
		problem(w, 409, "stale", "Consent settings changed. Reload before saving.")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	audit, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(audit, release)
}
