package httpapi

import "pressprout/internal/i18n"

// The locale is negotiated for each mail at the point where the reader
// requests it. The mail worker only delivers the immutable queued copy. The
// texts are the notifications' templates (internal/mail/templates).
func recoveryLanguage(values []string) string {
	return i18n.NegotiateLocale(values, []string{"en", "uk", "pl"}, "en")
}
