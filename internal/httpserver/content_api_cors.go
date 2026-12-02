package httpserver

import (
	"errors"
	"net/http"
	"strings"

	"pressprout/internal/origin"
)

const maxContentAPIOrigins = 32

// ValidateContentAPIOrigins runs before serving or opening the database. CORS
// is explicit deployment configuration for anonymous public reads only.
func ValidateContentAPIOrigins(enabled bool, origins []string) error {
	if !enabled && len(origins) != 0 {
		return errors.New("public-content-api-origin requires public-content-api")
	}
	_, err := contentAPIOrigins(origins)
	return err
}

func contentAPIOrigins(origins []string) (map[string]struct{}, error) {
	if len(origins) > maxContentAPIOrigins {
		return nil, errors.New("public-content-api-origin accepts at most 32 origins")
	}
	allowed := make(map[string]struct{}, len(origins))
	for _, raw := range origins {
		if len(raw) > 512 {
			return nil, errors.New("public-content-api-origin exceeds 512 bytes")
		}
		canonical, err := origin.Network(raw)
		if err != nil {
			return nil, errors.New("public-content-api-origin must be an HTTPS origin or a loopback HTTP origin, without a path")
		}
		allowed[canonical] = struct{}{}
	}
	return allowed, nil
}

func contentAPIVary(header http.Header, names ...string) {
	for _, name := range names {
		present := false
		for _, line := range header.Values("Vary") {
			for _, field := range strings.Split(line, ",") {
				if strings.EqualFold(strings.TrimSpace(field), name) || strings.TrimSpace(field) == "*" {
					present = true
				}
			}
		}
		if !present {
			header.Add("Vary", name)
		}
	}
}

// applyCORS runs only after authority and known public route validation. It
// never grants credentials or changes native publication eligibility.
func (a *ContentAPI) applyCORS(w http.ResponseWriter, r *http.Request) bool {
	if len(a.allowedOrigins) == 0 {
		return true
	}
	contentAPIVary(w.Header(), "Origin")
	if r.Method == http.MethodOptions {
		contentAPIVary(w.Header(), "Access-Control-Request-Method", "Access-Control-Request-Headers")
	}
	origins := r.Header.Values("Origin")
	if len(origins) == 0 && r.Method != http.MethodOptions {
		return true // Same-origin and server-side clients retain their contract.
	}
	if len(origins) != 1 || len(origins[0]) > 512 {
		a.problem(w, r, http.StatusForbidden)
		return false
	}
	canonical, err := origin.Network(origins[0])
	if err != nil || canonical != origins[0] {
		a.problem(w, r, http.StatusForbidden)
		return false
	}
	if _, ok := a.allowedOrigins[canonical]; !ok {
		a.problem(w, r, http.StatusForbidden)
		return false
	}
	if r.Method == http.MethodOptions {
		methods := r.Header.Values("Access-Control-Request-Method")
		if len(methods) != 1 || (methods[0] != http.MethodGet && methods[0] != http.MethodHead) {
			a.problem(w, r, http.StatusForbidden)
			return false
		}
		headers := r.Header.Values("Access-Control-Request-Headers")
		if len(headers) > 1 {
			a.problem(w, r, http.StatusForbidden)
			return false
		}
		if len(headers) == 1 {
			// Manual ETag revalidation is the only extra request header this
			// read API needs. Authorization and arbitrary headers stay refused.
			if len(headers[0]) > 64 || !strings.EqualFold(strings.TrimSpace(headers[0]), "If-None-Match") {
				a.problem(w, r, http.StatusForbidden)
				return false
			}
			w.Header().Set("Access-Control-Allow-Headers", "If-None-Match")
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD")
		w.Header().Set("Access-Control-Max-Age", "0")
	}
	w.Header().Set("Access-Control-Allow-Origin", canonical)
	w.Header().Set("Access-Control-Expose-Headers", "ETag, Link, Content-Language, X-Pressprout-Markdown-Version, X-Pressprout-Markdown-Incomplete")
	return true
}
