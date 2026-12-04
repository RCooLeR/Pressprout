package forms

import (
	"errors"
	"net/http"
	"strings"

	"pressprout/internal/origin"
)

// ValidateOrigins validates only the independent public form command policy.
// It grants no public reader access and is not shared with discussion or Desk.
func ValidateOrigins(origins []string) error {
	_, err := formOrigins(origins)
	return err
}

func formOrigins(origins []string) (map[string]struct{}, error) {
	if len(origins) > 32 {
		return nil, errors.New("public-form-origin allows at most 32 origins")
	}
	allowed := make(map[string]struct{}, len(origins))
	for _, raw := range origins {
		canonical, err := origin.Network(raw)
		if len(raw) > 512 || err != nil {
			return nil, errors.New("public-form-origin requires an exact HTTPS or loopback HTTP origin")
		}
		allowed[canonical] = struct{}{}
	}
	return allowed, nil
}

func (h *handler) commandCORS(w http.ResponseWriter, r *http.Request) bool {
	if len(h.allowedOrigins) != 0 {
		w.Header().Add("Vary", "Origin")
	}
	origins := r.Header.Values("Origin")
	if len(origins) != 1 {
		formError(w, r, http.StatusForbidden)
		return false
	}
	if r.Method == http.MethodPost && origins[0] == h.origin {
		return true
	}
	canonical, err := origin.Network(origins[0])
	_, allowed := h.allowedOrigins[canonical]
	if err != nil || canonical != origins[0] || !allowed {
		formError(w, r, http.StatusForbidden)
		return false
	}
	if len(r.Header.Values("Authorization")) != 0 || len(r.Header.Values("Cookie")) != 0 {
		formError(w, r, http.StatusForbidden)
		return false
	}
	if r.Method == http.MethodOptions {
		w.Header().Add("Vary", "Access-Control-Request-Method")
		w.Header().Add("Vary", "Access-Control-Request-Headers")
		methods := r.Header.Values("Access-Control-Request-Method")
		headers := r.Header.Values("Access-Control-Request-Headers")
		if len(methods) != 1 || methods[0] != http.MethodPost || len(headers) > 1 {
			formError(w, r, http.StatusForbidden)
			return false
		}
		if len(headers) == 1 {
			if len(headers[0]) > 128 {
				formError(w, r, http.StatusForbidden)
				return false
			}
			for _, header := range strings.Split(headers[0], ",") {
				if name := strings.TrimSpace(header); !strings.EqualFold(name, "accept") && !strings.EqualFold(name, "content-type") {
					formError(w, r, http.StatusForbidden)
					return false
				}
			}
		}
		w.Header().Set("Access-Control-Allow-Methods", "POST")
		w.Header().Set("Access-Control-Allow-Headers", "Accept, Content-Type")
		w.Header().Set("Access-Control-Max-Age", "0")
	} else {
		accept := r.Header.Values("Accept")
		if len(accept) != 1 || accept[0] != resultMediaType {
			formError(w, r, http.StatusForbidden)
			return false
		}
	}
	w.Header().Set("Access-Control-Allow-Origin", canonical)
	w.Header().Set("Access-Control-Expose-Headers", "Content-Language, Retry-After")
	return true
}
