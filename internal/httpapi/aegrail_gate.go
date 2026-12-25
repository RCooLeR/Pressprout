package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/access"
)

type gateCaptureWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (g *gateCaptureWriter) Header() http.Header { return g.header }
func (g *gateCaptureWriter) WriteHeader(code int) {
	if g.status == 0 {
		g.status = code
	}
}
func (g *gateCaptureWriter) Write(p []byte) (int, error) {
	if g.status == 0 {
		g.status = http.StatusOK
	}
	return g.body.Write(p)
}

func (a *API) aegrailGate(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Users) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot manage site security.")
		return
	}
	// Only this authenticated, authorized page permits same-origin embedding.
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	if !strings.Contains(r.Header.Get("Accept"), "application/json") {
		a.securityAdmin.ServeHTTP(w, r)
		return
	}
	// Capture Gate's JSON response so Pressprout can enrich traffic hits with
	// offline MaxMind GeoIP metadata without requiring Gate to know about MMDB.
	capture := &gateCaptureWriter{header: make(http.Header)}
	a.securityAdmin.ServeHTTP(capture, r)
	for k, vals := range capture.header {
		if strings.EqualFold(k, "Content-Length") {
			continue
		}
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	status := capture.status
	if status == 0 {
		status = http.StatusOK
	}
	raw := capture.body.Bytes()
	if status == http.StatusOK && strings.Contains(capture.header.Get("Content-Type"), "application/json") && len(raw) > 0 {
		if enriched, ok := a.enrichGateJSON(raw, r.URL.Query().Get("locale")); ok {
			w.WriteHeader(status)
			_, _ = w.Write(enriched)
			return
		}
	}
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func (a *API) enrichGateJSON(raw []byte, locale string) ([]byte, bool) {
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, false
	}
	loaded := a.geoIP.Info().Loaded
	payload["geoip_configured"] = loaded
	sites, ok := payload["sites"].([]any)
	if !ok {
		return nil, false
	}
	for _, s := range sites {
		siteMap, ok := s.(map[string]any)
		if !ok {
			continue
		}
		siteMap["geoip_configured"] = loaded
		traffic, ok := siteMap["traffic"].([]any)
		if !ok {
			continue
		}
		for _, item := range traffic {
			hit, ok := item.(map[string]any)
			if !ok {
				continue
			}
			ip, _ := hit["ip"].(string)
			if ip == "" {
				continue
			}
			if loc := a.geoIP.LookupString(ip, locale); !loc.Empty() {
				hit["geo"] = loc
			}
		}
	}
	out, err := json.Marshal(payload)
	if err != nil {
		return nil, false
	}
	return out, true
}
