package httpapi

import (
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
)

// A complete settings object with 256 content types at their text limits,
// with room for JSON escapes of supplementary characters.
const siteSEOBodyLimit = 512 << 10

// siteSEO reads and replaces the site's SEO defaults, the same versioned
// resource as `pressprout seo show` and `seo set`. A PUT sends the complete
// settings object; If-Match carries the version (0 before the first save).
func (a *API) siteSEO(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if r.Method == http.MethodPut {
		a.sessionSEOWrite(w, r, p, "setSiteSEOSettings")
	} else {
		a.sessionSEORead(w, r, p, "getSiteSEOSettings")
	}
}

// seoOverview counts the SEO state of the drafts the reader may edit, for the
// desk's SEO dashboard. It has the scope and capability check of /seo/drafts.
func (a *API) seoOverview(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionSEORead(w, r, p, "getSEOOverview")
}
