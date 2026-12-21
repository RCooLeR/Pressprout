package mail

import (
	"net/url"
	"strconv"

	"github.com/RCooLeR/Pressprout/internal/mail/templates"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// SampleValues fills a notification's variables for previews and tests. The
// reset link points at this desk but carries a token that never works.
func SampleValues(n templates.Notification, origin *url.URL) map[string]string {
	values := n.Samples()
	if _, ok := values["reset_link"]; ok && origin != nil && origin.Host != "" {
		link := url.URL{Scheme: origin.Scheme, Host: origin.Host, Path: "/admin/", Fragment: "reset-password=sample-link-for-preview"}
		values["reset_link"] = link.String()
	}
	if _, ok := values["expires_minutes"]; ok {
		values["expires_minutes"] = strconv.Itoa(storage.PasswordResetMinutes)
	}
	if _, ok := values["confirm_link"]; ok && origin != nil && origin.Host != "" {
		link := url.URL{Scheme: origin.Scheme, Host: origin.Host, Path: "/admin/", Fragment: "confirm-recovery-email=sample-link-for-preview"}
		values["confirm_link"] = link.String()
	}
	if _, ok := values["expires_hours"]; ok {
		values["expires_hours"] = strconv.Itoa(storage.RecoveryEmailConfirmationHours)
	}
	for _, name := range []string{"review_link", "article_link"} {
		if _, ok := values[name]; ok && origin != nil && origin.Host != "" {
			link := url.URL{Scheme: origin.Scheme, Host: origin.Host, Path: "/admin/articles/019ac000-0000-7000-8000-00000000a0a0"}
			values[name] = link.String()
		}
	}
	return values
}
