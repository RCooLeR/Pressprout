package httpserver

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/seo"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type patternRedirectReader interface {
	ResolvePatternRedirect(context.Context, uuid.UUID, uuid.UUID, string) (string, int, error)
}

func (h *publicHandler) servePatternRedirect(w http.ResponseWriter, r *http.Request, path string) bool {
	if h.patternRedirects == nil || diagnostics.ArticleProbeFrom(r.Context()) != nil ||
		r.URL.Query().Has(passwordArticleAssetParam) {
		return false
	}
	prefix, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if prefix == "" || reservedArticlePrefix(prefix) {
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
	defer cancel()
	target, status, err := h.patternRedirects.ResolvePatternRedirect(ctx, h.siteID, h.hostID, path)
	if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrInvalid) {
		return false
	}
	canonical, ok := seo.AbsoluteURL(h.origin, target)
	if err != nil || !ok || !storage.ValidArticleRedirectStatus(status) || canonical.EscapedPath() == path {
		publicError(w, r, http.StatusServiceUnavailable)
		return true
	}
	location := canonical
	location.RawQuery = r.URL.RawQuery
	w.Header().Set("Location", location.String())
	diagnostics.FromContext(ctx).Decision("pattern_redirect", "live_pattern", 0, 0, 0, 0, 0)
	w.WriteHeader(status)
	return true
}
