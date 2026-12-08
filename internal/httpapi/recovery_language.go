package httpapi

import (
	"github.com/RCooLeR/Pressprout/internal/i18n"
	"github.com/RCooLeR/Pressprout/internal/mail/templates"
)

// The locale is negotiated for each mail at the point where the reader
// requests it, among the languages the built-in mail texts have catalogs for
// (internal/mail/templates/locales). The mail worker only delivers the
// immutable queued copy.
func recoveryLanguage(values []string) string {
	return i18n.NegotiateLocale(values, templates.Locales(), "en")
}
