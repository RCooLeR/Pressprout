package forms

import (
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/httpserver"
)

// ValidateOrigins validates only the independent public form command policy.
func ValidateOrigins(origins []string) error {
	_, err := formOrigins(origins)
	return err
}
func formOrigins(origins []string) (httpserver.VisitorCommandOrigins, error) {
	return httpserver.NewVisitorCommandOrigins("public-form-origin", origins)
}
func (h *handler) commandCORS(w http.ResponseWriter, r *http.Request) bool {
	if status := h.allowedOrigins.Check(w, r, h.origin, resultMediaType); status != 0 {
		formError(w, r, status)
		return false
	}
	return true
}
