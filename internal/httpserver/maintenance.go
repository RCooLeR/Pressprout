package httpserver

import (
	"html"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
)

// MaintenanceMiddleware serves HTTP 503 with a clean maintenance page to anonymous
// visitors whenever MaintenanceMode is active in LiveOptions, while allowing
// authenticated staff sessions to bypass so they can inspect and edit the site.
// When the Desk runs on a dedicated hostname (separate from public-origin),
// staff cookies are host-only on the Desk origin and do not bypass public pages.
func MaintenanceMiddleware(live *LiveOptions, siteID uuid.UUID, identity *access.Service, next http.Handler) http.Handler {
	if live == nil || next == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		snap := live.Snapshot()
		if !snap.MaintenanceMode {
			next.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, AdminBarAssetPath) {
			next.ServeHTTP(w, r)
			return
		}
		if identity != nil && siteID != uuid.Nil {
			if token := sessionCookieToken(r); token != "" {
				if _, err := identity.Authenticate(r.Context(), siteID, token); err == nil {
					next.ServeHTTP(w, r)
					return
				}
			}
		}
		msg := snap.MaintenanceMessage
		if msg == "" {
			msg = "This site is temporarily undergoing scheduled maintenance. Please check back shortly."
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Retry-After", "300")
		w.WriteHeader(http.StatusServiceUnavailable)
		if r.Method == http.MethodHead {
			return
		}
		_, _ = w.Write([]byte(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Maintenance</title><style>body{margin:0;font-family:system-ui,-apple-system,sans-serif;background:#f7f7f5;color:#1e2328;display:grid;place-items:center;min-height:100vh;padding:24px}main{max-width:34rem;background:#fff;border:1px solid #e1e4e8;border-radius:12px;padding:32px;box-shadow:0 4px 20px rgba(0,0,0,.06)}h1{margin:0 0 12px;font-size:1.5rem}p{margin:0;line-height:1.6;color:#4a5568}@media(prefers-color-scheme:dark){body{background:#12161c;color:#e5eaf0}main{background:#1b222c;border-color:#2d3748}p{color:#a0aec0}}</style></head><body><main><h1>Scheduled Maintenance</h1><p>` + html.EscapeString(msg) + `</p></main></body></html>`))
	})
}
