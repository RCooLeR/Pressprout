package httpserver

import (
	"html/template"
	"net/http"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/rendering"
)

// The consent control is global. It never broadens service eligibility; the
// first-party configuration endpoint separately rechecks each public article.
func (h *publicHandler) consentSlot(eligible bool) template.HTML {
	if !h.measurement || !eligible {
		return ""
	}
	return publicConsentSlot(eligible)
}

func publicConsentSlot(eligible bool) template.HTML {
	if !eligible {
		return ""
	}
	return template.HTML(`<link rel="stylesheet" href="/_pressprout/consent/consent.css"><script defer src="/_pressprout/consent/consent.js" data-consent-config="/_pressprout/consent/config"></script>`)
}

func consentEligibleRequest(r *http.Request) bool {
	if len(r.Header.Values("Authorization")) != 0 || !builtinmodules.FromContext(r.Context()).On(builtinmodules.Consent) {
		return false
	}
	for _, name := range []string{"__Host-pressprout", "pressprout_dev"} {
		if _, err := r.Cookie(name); err == nil {
			return false
		}
	}
	return true
}
func withArchiveConsent(page rendering.ArchivePage, slot template.HTML) rendering.ArchivePage {
	page.Consent = slot
	return page
}
func withSearchConsent(page rendering.SearchPage, slot template.HTML) rendering.SearchPage {
	page.Consent = slot
	return page
}
func withDiscussionConsent(page rendering.DiscussionPage, slot template.HTML) rendering.DiscussionPage {
	page.Consent = slot
	return page
}
