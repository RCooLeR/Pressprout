package httpserver

import (
	"net/http"
	"strings"
)

const (
	defaultPublicReferrerPolicy = "strict-origin-when-cross-origin"
	defaultPublicFrameOptions   = "SAMEORIGIN"
)

// PublicSecurityHeadersMiddleware ensures public HTTP responses emit safe
// default security headers (X-Content-Type-Options, Referrer-Policy, framing
// protection via X-Frame-Options, and an optional site-level
// Content-Security-Policy) without overwriting stricter headers already set by
// route-specific handlers such as password-protected articles or discussions.
func PublicSecurityHeadersMiddleware(live *LiveOptions, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		policy := ""
		if live != nil {
			policy = live.Snapshot().PublicContentSecurityPolicy
		}
		sw := &securityHeadersWriter{ResponseWriter: w, policy: policy}
		next.ServeHTTP(sw, r)
	})
}

type securityHeadersWriter struct {
	http.ResponseWriter
	policy      string
	wroteHeader bool
}

func (w *securityHeadersWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *securityHeadersWriter) apply() {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	applyPublicSecurityHeaders(w.Header(), w.policy)
}

func (w *securityHeadersWriter) WriteHeader(status int) {
	w.apply()
	w.ResponseWriter.WriteHeader(status)
}

func (w *securityHeadersWriter) Write(p []byte) (int, error) {
	w.apply()
	return w.ResponseWriter.Write(p)
}

func (w *securityHeadersWriter) Flush() {
	w.apply()
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func applyPublicSecurityHeaders(h http.Header, policy string) {
	if h.Get("X-Content-Type-Options") == "" {
		h.Set("X-Content-Type-Options", "nosniff")
	}
	if h.Get("Referrer-Policy") == "" {
		h.Set("Referrer-Policy", defaultPublicReferrerPolicy)
	}
	if policy != "" && h.Get("Content-Security-Policy") == "" {
		h.Set("Content-Security-Policy", policy)
	}
	if h.Get("X-Frame-Options") == "" && !cspDefinesFrameAncestors(h.Get("Content-Security-Policy")) {
		h.Set("X-Frame-Options", defaultPublicFrameOptions)
	}
}

func cspDefinesFrameAncestors(csp string) bool {
	if csp == "" {
		return false
	}
	for directive := range strings.SplitSeq(csp, ";") {
		fields := strings.Fields(directive)
		if len(fields) > 0 && strings.EqualFold(fields[0], "frame-ancestors") {
			return true
		}
	}
	return false
}
