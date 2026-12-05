package remotemcp

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"
	"pressprout/internal/storage"
)

// FlowCookieName selects a host-only secure production cookie and a loopback-only dev cookie.
func FlowCookieName(secure bool) string {
	if secure {
		return "__Host-pressprout-mcp-flow"
	}
	return "pressprout-mcp-flow"
}

// FlowCookie parses the browser-bound opaque flow cookie without revealing it.
func FlowCookie(r *http.Request, secure bool) (uuid.UUID, [32]byte, error) {
	var empty [32]byte
	c, err := r.Cookie(FlowCookieName(secure))
	if err != nil {
		return uuid.Nil, empty, oauthserver.ErrInvalid
	}
	parts := strings.Split(c.Value, ".")
	if len(parts) != 2 {
		return uuid.Nil, empty, oauthserver.ErrInvalid
	}
	id, err := uuid.Parse(parts[0])
	if err != nil || id == uuid.Nil || id.String() != parts[0] {
		return uuid.Nil, empty, oauthserver.ErrInvalid
	}
	digest, err := oauthserver.DigestSecret(parts[1])
	if err != nil || subtle.ConstantTimeCompare(digest[:], empty[:]) == 1 {
		return uuid.Nil, empty, oauthserver.ErrInvalid
	}
	return id, digest, nil
}

// refuseAgent explains a refused agent on a page of its own: the redirect
// address of an unknown client is never followed.
func refuseAgent(w http.ResponseWriter, message, client string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	detail := ""
	if u, err := url.Parse(client); err == nil && oauthserver.IsClientIDMetadataURL(client) {
		detail = `<p>Agent host: <code>` + html.EscapeString(u.Hostname()) + `</code></p>`
	}
	_, _ = fmt.Fprint(w, `<!doctype html><html lang="en"><meta charset="utf-8"><title>Agent not connected</title><h1>Agent not connected</h1><p>`+html.EscapeString(message)+`</p>`+detail+`</html>`)
}

func (s *Server) AuthorizationHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.allowRequest(w, r) {
			return
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")
		if r.Method != http.MethodGet || r.URL.ForceQuery {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		s.admissionMu.Lock()
		now := time.Now()
		allowed := !now.Before(s.nextAdmission)
		if allowed {
			s.nextAdmission = now.Add(time.Second)
		}
		s.admissionMu.Unlock()
		if !allowed {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "temporarily unavailable", http.StatusTooManyRequests)
			return
		}
		select {
		case s.slots <- struct{}{}:
			defer func() { <-s.slots }()
		default:
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		r = r.WithContext(ctx)
		request, err := s.Protocol.AuthorizationContext(ctx, r.URL.RawQuery)
		if errors.Is(err, storage.ErrAgentClient) {
			refuseAgent(w, "This agent is not on the site's list of allowed agents. An administrator can allow its host under Settings, Agents.", r.URL.Query().Get("client_id"))
			return
		}
		if err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		requested := strings.Join(request.Scopes, " ")
		agent := !strings.Contains(requested, ":")
		if !agent && (oauthserver.IsClientIDMetadataURL(request.ClientID) || strings.Count(requested, ":") != len(request.Scopes)) {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		if agent {
			settings, err := s.Store.AgentSettings(ctx, s.Site)
			if err != nil {
				http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
				return
			}
			if !settings.ConnectionsEnabled {
				refuseAgent(w, "Agent connections are turned off on this site. An administrator can turn them on under Settings, Agents.", "")
				return
			}
		}
		secret, digest, err := oauthserver.NewSecret(nil)
		if err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		id := uuid.New()
		var state *string
		if request.HasState {
			state = &request.State
		}
		_, err = s.Store.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{SiteID: s.Site, ID: id, Configuration: s.Protocol.Fingerprint(), Generation: s.Generation, BrowserDigest: digest, ClientID: request.ClientID, RedirectURI: request.RedirectURI, Resource: request.Resource, Challenge: request.Challenge, RequestedScopes: strings.Join(request.Scopes, " "), State: state})
		if err != nil {
			http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: FlowCookieName(strings.HasPrefix(s.Origin, "https://")), Value: id.String() + "." + secret, Path: "/", HttpOnly: true, Secure: strings.HasPrefix(s.Origin, "https://"), SameSite: http.SameSiteLaxMode, MaxAge: 300})
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<!doctype html><html lang="en"><meta charset="utf-8"><title>Connect client</title><h1>Connect client</h1><p>Continue to the publishing desk to review the requested access.</p><a href="/admin/remote-mcp/consent">Continue to the desk</a></html>`)
	})
}
