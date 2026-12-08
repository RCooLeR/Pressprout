package httpserver

import (
	"errors"
	"net/http"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/origin"
)

// VisitorCommandOrigins is the CMS's explicit, credential-free browser command
// admission policy. Each visitor feature owns its own configured origin set.
type VisitorCommandOrigins map[string]struct{}

func NewVisitorCommandOrigins(flag string, origins []string) (VisitorCommandOrigins, error) {
	if len(origins) > 32 {
		return nil, errors.New(flag + " allows at most 32 origins")
	}
	allowed := make(VisitorCommandOrigins, len(origins))
	for _, raw := range origins {
		canonical, err := origin.Network(raw)
		if len(raw) > 512 || err != nil {
			return nil, errors.New(flag + " requires an exact HTTPS or loopback HTTP origin")
		}
		allowed[canonical] = struct{}{}
	}
	return allowed, nil
}

// Check preserves ordinary same-origin form navigation and admits external
// commands only with their feature's exact result media type and no credentials.
// The caller writes its native error response when a nonzero status is returned.
func (allowedOrigins VisitorCommandOrigins) Check(w http.ResponseWriter, r *http.Request, nativeOrigin, resultMediaType string) int {
	if r.Method != http.MethodPost && r.Method != http.MethodOptions {
		return http.StatusMethodNotAllowed
	}
	if len(allowedOrigins) != 0 {
		contentAPIVary(w.Header(), "Origin")
	}
	origins := r.Header.Values("Origin")
	if len(origins) != 1 {
		return http.StatusForbidden
	}
	if r.Method == http.MethodPost && origins[0] == nativeOrigin {
		return 0
	}
	canonical, err := origin.Network(origins[0])
	_, allowed := allowedOrigins[canonical]
	if err != nil || canonical != origins[0] || !allowed {
		return http.StatusForbidden
	}
	if len(r.Header.Values("Authorization")) != 0 || len(r.Header.Values("Cookie")) != 0 {
		return http.StatusForbidden
	}
	if r.Method == http.MethodOptions {
		contentAPIVary(w.Header(), "Access-Control-Request-Method")
		contentAPIVary(w.Header(), "Access-Control-Request-Headers")
		methods := r.Header.Values("Access-Control-Request-Method")
		headers := r.Header.Values("Access-Control-Request-Headers")
		if len(methods) != 1 || methods[0] != http.MethodPost || len(headers) > 1 {
			return http.StatusForbidden
		}
		if len(headers) == 1 {
			if len(headers[0]) > 128 {
				return http.StatusForbidden
			}
			for _, header := range strings.Split(headers[0], ",") {
				if name := strings.TrimSpace(header); !strings.EqualFold(name, "accept") && !strings.EqualFold(name, "content-type") {
					return http.StatusForbidden
				}
			}
		}
		w.Header().Set("Access-Control-Allow-Methods", "POST")
		w.Header().Set("Access-Control-Allow-Headers", "Accept, Content-Type")
		w.Header().Set("Access-Control-Max-Age", "0")
	} else {
		accept := r.Header.Values("Accept")
		if len(accept) != 1 || accept[0] != resultMediaType {
			return http.StatusForbidden
		}
	}
	w.Header().Set("Access-Control-Allow-Origin", canonical)
	w.Header().Set("Access-Control-Expose-Headers", "Content-Language, Retry-After")
	return 0
}
