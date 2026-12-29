package remotemcp

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"
)

// AllowsCallback keeps a client listener outside the desk cookie's host.
// Browsers share host-only cookies across ports, including on loopback.
func (s *Server) AllowsCallback(raw string) bool {
	desk, err := url.Parse(s.Origin)
	if err != nil || desk.Hostname() == "" {
		return false
	}
	target, err := url.Parse(raw)
	if err != nil || target.Hostname() == "" {
		return false
	}
	host := func(u *url.URL) string {
		name := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
		if ip, err := netip.ParseAddr(name); err == nil {
			return ip.Unmap().String()
		}
		return name
	}
	return host(desk) != host(target)
}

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

// authorizationPageStyle lays out the two pages the authorization endpoint draws itself (a
// refused agent, and the step on to the desk) in the desk's colours. They load nothing, so the
// policy allows exactly this block by its hash and still forbids every script.
const authorizationPageStyle = `body{margin:0;min-height:100vh;display:grid;place-items:center;background:#f4f6f3;color:#14201a;font:16px/1.5 system-ui,-apple-system,"Segoe UI",sans-serif}` +
	`main{box-sizing:border-box;width:min(32rem,calc(100% - 2rem));padding:1.75rem 2rem;border:1px solid #d9e0da;border-radius:10px;background:#fff}` +
	`h1{margin:0 0 .75rem;font-size:1.35rem;line-height:1.25}p{margin:0 0 1rem}p:last-child{margin-bottom:0}code{font-size:.9em}` +
	`a.button{display:inline-block;padding:.6rem 1.15rem;border-radius:6px;background:#2e7d4f;color:#fff;font-weight:600;text-decoration:none}` +
	`a.button:focus-visible{outline:3px solid #14201a;outline-offset:2px}` +
	`@media (prefers-color-scheme:dark){body{background:#0d1210;color:#e8efe9}main{background:#151c18;border-color:#2a352f}a.button{background:#5cc983;color:#0d1210}a.button:focus-visible{outline-color:#e8efe9}}`

// authorizationPolicy is the Content-Security-Policy of every authorization response.
var authorizationPolicy = func() string {
	sum := sha256.Sum256([]byte(authorizationPageStyle))
	return "default-src 'none'; style-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'"
}()

// authorizationPage is one of those pages: title is plain text, body is escaped HTML.
func authorizationPage(title, body string) string {
	title = html.EscapeString(title)
	return `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">` +
		`<title>` + title + `</title><style>` + authorizationPageStyle + `</style><main><h1>` + title + `</h1>` + body + `</main></html>`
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
	_, _ = fmt.Fprint(w, authorizationPage("Agent not connected", `<p>`+html.EscapeString(message)+`</p>`+detail))
}

// refuseRequest answers an authorization request that cannot start. The page is
// plain text and never repeats what the request sent.
func refuseRequest(w http.ResponseWriter, reason string) {
	http.Error(w, "invalid request: "+reason+".", http.StatusBadRequest)
}

// refusedBecause says what was wrong with a request the protocol package
// refused without a reason.
func (s *Server) refusedBecause(query url.Values) string {
	_, accepted := s.Protocol.Metadata()
	seen := map[string]bool{}
	for _, scope := range strings.Split(query.Get("scope"), " ") {
		if seen[scope] || !slices.Contains(accepted.ScopesSupported, scope) {
			return "scope must list, once each, scopes this site accepts: " + strings.Join(accepted.ScopesSupported, " ")
		}
		seen[scope] = true
	}
	return "check client_id, redirect_uri, response_type=code, resource=" + accepted.Resource + ", state and the S256 code_challenge, and send no other parameter"
}

// scopeConflict says why this client cannot request these accepted scopes
// together, or returns "". Names with a colon share one saved article; the
// others are the capabilities of an agent connection.
func scopeConflict(client string, scopes []string) string {
	article := 0
	for _, scope := range scopes {
		if strings.Contains(scope, ":") {
			article++
		}
	}
	switch {
	case article == 0:
		return ""
	case article < len(scopes):
		return "article:* scopes share one saved article and cannot be requested with agent scopes; request one kind"
	case oauthserver.IsClientIDMetadataURL(client):
		return "article:* scopes are only for clients registered in the site's configuration; request agent scopes: " + strings.Join(storage.AgentScopeNames(), " ")
	case !slices.Contains(scopes, "article:full-read") && (slices.Contains(scopes, "article:save") || slices.Contains(scopes, "article:history")):
		return "article:save and article:history need article:full-read"
	}
	return ""
}

func (s *Server) AuthorizationHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.allowRequest(w, r) {
			return
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", authorizationPolicy)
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
		ctx, cancel := context.WithTimeout(r.Context(), s.requestTimeout())
		defer cancel()
		r = r.WithContext(ctx)
		request, err := s.Protocol.AuthorizationContext(ctx, r.URL.RawQuery)
		if errors.Is(err, storage.ErrAgentClient) {
			refuseAgent(w, "This agent is not on the site's list of allowed agents. An administrator can allow its host under Settings, Agents.", r.URL.Query().Get("client_id"))
			return
		}
		if errors.Is(err, oauthserver.ErrInvalid) {
			refuseRequest(w, s.refusedBecause(r.URL.Query()))
			return
		}
		if err != nil {
			http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		if !s.AllowsCallback(request.RedirectURI) {
			refuseRequest(w, "use a callback host different from the publishing desk host, even if the port is different")
			return
		}
		if reason := scopeConflict(request.ClientID, request.Scopes); reason != "" {
			refuseRequest(w, reason)
			return
		}
		// One kind of scope by now, so the first names it.
		if !strings.Contains(request.Scopes[0], ":") && !s.Store.ModuleOn(ctx, builtinmodules.Agents) {
			refuseAgent(w, "Agent connections are turned off on this site. An administrator can turn on the agents module under Settings, Modules.", "")
			return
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
		_, _ = fmt.Fprint(w, authorizationPage("Connect client", `<p>Continue to the publishing desk to review the requested access.</p><p><a class="button" href="/admin/remote-mcp/consent">Continue to the desk</a></p>`))
	})
}
