package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	consentbrowser "github.com/RCooLeR/consent/browser"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/i18n"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const measurementPrefix = "/_pressprout/measurement/"

func measurementHandler(site, host uuid.UUID, origin *url.URL, store *storage.Store) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Robots-Tag", "noindex")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.EscapedPath() {
		case measurementPrefix + "runtime.js":
			if r.URL.RawQuery != "" || r.URL.ForceQuery {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			if r.Method == http.MethodGet {
				assetRequest := r.Clone(r.Context())
				assetRequest.URL.Path = "/consent.js"
				assetRequest.URL.RawPath = ""
				consentbrowser.Assets().ServeHTTP(w, assetRequest)
			}
		case measurementPrefix + "config":
			if r.Method != http.MethodGet || len(r.URL.RawQuery) > 4096 || r.URL.ForceQuery {
				http.NotFound(w, r)
				return
			}
			query, err := url.ParseQuery(r.URL.RawQuery)
			if err != nil || len(query) != 2 || len(query["path"]) != 1 || len(query["lang"]) != 1 || len(query["lang"][0]) > 64 {
				http.NotFound(w, r)
				return
			}
			path := query["path"][0]
			decoded, err := url.PathUnescape(path)
			if err != nil || !strings.HasPrefix(decoded, "/") || strings.HasPrefix(decoded, "/_pressprout/") || strings.ContainsAny(decoded, "?#") {
				http.NotFound(w, r)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			policy, err := store.AddressPolicy(ctx, site, host)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			lookupPath := decoded
			if resolved, ok := policy.ResolveRequest(path); ok && !resolved.Platform {
				lookupPath = resolved.InsidePath
			}
			setting, item, err := store.MeasurementPublicSetting(ctx, site, host, lookupPath)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			addr, ok := policy.PublicURL(*origin, item.Path)
			if !ok {
				http.NotFound(w, r)
				return
			}
			if addr.EscapedPath() != path {
				http.NotFound(w, r)
				return
			}
			text := func(key string) string { return i18n.Public.Get(item.Locale, "measurement", key) }
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_ = json.NewEncoder(w).Encode(map[string]any{
				// Pre-cutover runtimes must not authorize tracking without a durable consent receipt.
				"enabled": false, "id": setting.ID, "policy": setting.Version, "scope": site.String(), "epoch": setting.Epoch.String(),
				"text": map[string]string{"title": text("Analytics preferences"), "description": text("Allow this site to use Google Analytics to measure public page visits?"), "accept": text("Allow analytics"), "reject": text("Decline analytics"), "settings": text("Analytics preferences")},
			})
		default:
			http.NotFound(w, r)
		}
	})
}
