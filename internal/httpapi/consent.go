package httpapi

import (
	"errors"
	"net/http"

	"github.com/RCooLeR/consent"
	"github.com/google/uuid"
	"pressprout/internal/access"
	"pressprout/internal/storage"
)

func (a *API) registerConsent() {
	a.mux.HandleFunc("GET /api/v1/consent/settings", a.auth(a.consentSettings))
	a.mux.HandleFunc("PUT /api/v1/consent/settings", a.auth(a.consentSettings))
	a.mux.HandleFunc("GET /api/v1/consent/policies", a.auth(a.consentPolicies))
	a.mux.HandleFunc("GET /api/v1/consent/receipts", a.auth(a.consentReceipts))
}

func (a *API) consentSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "Consent settings require a site-wide operator grant.")
		return
	}
	if r.Method == http.MethodPut {
		expected, ok := requiredVersion(w, r, 0, "consent settings")
		if !ok {
			return
		}
		var in struct {
			Enabled              *bool                     `json:"enabled"`
			Notices              map[string]consent.Notice `json:"notices"`
			ChoiceTTLDays        int                       `json:"choice_ttl_days"`
			ReceiptRetentionDays int                       `json:"receipt_retention_days"`
			Services             []consent.Service         `json:"services"`
			Regional             *consent.RegionalPolicy   `json:"regional"`
		}
		if !decode(w, r, &in, consent.MaxPolicyBytes) {
			return
		}
		if in.Enabled == nil {
			problem(w, 422, "consent", "Choose whether to enable consent controls.")
			return
		}
		_, err := a.store.SetConsentSetting(r.Context(), a.siteID, expected, storage.ConsentSetting{Enabled: *in.Enabled, Notices: in.Notices, ChoiceTTLDays: in.ChoiceTTLDays, ReceiptRetentionDays: in.ReceiptRetentionDays, Services: in.Services, Regional: in.Regional})
		if errors.Is(err, storage.ErrConflict) {
			if current, e := a.store.GetConsentSetting(r.Context(), a.siteID); e == nil {
				w.Header().Set("ETag", versionTag(current.Version))
			}
			problem(w, 409, "stale", "Consent settings changed. Reload before saving.")
			return
		}
		if errors.Is(err, storage.ErrInvalid) {
			problem(w, 422, "consent", "Provide valid notices, optional service declarations and retention durations. Configure GA4 through measurement settings.")
			return
		}
		if err != nil {
			failure(w, err)
			return
		}
	}
	setting, policy, err := a.store.ConsentPolicy(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	slot := "unknown"
	if a.currentTheme != nil {
		if theme, e := a.currentTheme(r.Context()); e == nil && theme != nil {
			if present, e := theme.DefaultConsentSlot(); e == nil {
				slot = "missing"
				if present {
					slot = "present"
				}
			}
		}
	}
	w.Header().Set("ETag", versionTag(setting.Version))
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, 200, struct {
		storage.ConsentSetting
		Policy             consent.Policy `json:"policy"`
		DefaultArticleSlot string         `json:"default_article_slot"`
	}{setting, policy, slot})
}

func (a *API) consentPolicies(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		problem(w, 403, "forbidden", "Consent policy history requires a site-wide operator grant.")
		return
	}
	policies, err := a.store.ConsentPolicies(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, 200, struct {
		Policies []consent.Policy `json:"policies"`
	}{policies})
}

func (a *API) consentReceipts(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		problem(w, 403, "forbidden", "Consent receipt history requires a site-wide operator grant.")
		return
	}
	receipts, err := a.store.ConsentReceipts(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, 200, struct {
		Receipts []storage.ConsentReceiptSummary `json:"receipts"`
	}{receipts})
}
