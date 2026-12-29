// Package remotemcp is the site's remote MCP endpoint: agent connections that
// act with their user's own role, keys of clients that cannot do OAuth, and
// the older grants that share one saved article.
package remotemcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/RCooLeR/Pressprout/internal/analytics"
	"github.com/RCooLeR/Pressprout/internal/backupjob"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/diagnosticsservice"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/editorialmcp"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/imagegen"
	"github.com/RCooLeR/Pressprout/internal/jobs"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/semantic"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
	"github.com/RCooLeR/Pressprout/pkg/extension"
	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"sync/atomic"
)

type Server struct {
	Store  *storage.Store
	Site   uuid.UUID
	HostID uuid.UUID
	// Search is the deployment runtime shared with Desk, set before serving.
	Search *semantic.Search
	// CrawlerReadiness is an immutable native configuration projection.
	CrawlerReadiness *diagnosticsservice.CrawlerReadinessReport
	Protocol         *oauthserver.Server
	Generation       int64
	Origin           string
	host             string
	slots            chan struct{}
	nativeSlotsMu    sync.RWMutex
	nativeSlots      chan struct{}
	Themes           *themes.Repository
	CurrentTheme     func(context.Context) (*rendering.Renderer, error)
	Layouts          func(context.Context) ([]rendering.Layout, error)
	// Clients resolves agents named by client ID metadata document URLs.
	Clients *ClientResolver
	// PrivateFilesDir and ImageGeneration enable the agent media tools.
	PrivateFilesDir string
	// DownloadMirror supplies bundle members missing locally and keeps a copy of each new bundle.
	DownloadMirror  *downloads.S3Mirror
	MailFrom        string
	ImageGeneration *imagegen.Service
	// BackupJobs enables operator backup tools over remote MCP when configured.
	BackupJobs *backupjob.Runner
	// Traces, Logs, Cache, JobPool and Modules enable MCP diagnostics, observability, ops and module tools.
	Traces              *diagnostics.Store
	Logs                *diagnostics.LogStore
	Cache               httpserver.CacheController
	JobPool             *jobs.Pool
	Modules             *extension.Registry
	AnalyticsExclusions *analytics.ExclusionFilter
	PublicOrigin        *url.URL
	PublicHandler       http.Handler
	callsTotal          atomic.Int64
	errorsTotal         atomic.Int64
	// MediaImportClient fetches public assets. The server defaults to the public-address transport.
	MediaImportClient *http.Client
	uploadMu          sync.Mutex
	admissionMu       sync.Mutex
	nextAdmission     time.Time
	nextRegistration  time.Time
	bodyTimeout       time.Duration
	// slotWait bounds how long a call waits for the large-payload slot.
	slotWait time.Duration
	// Previews issues draft preview links for agent connections when the
	// site serves previews.
	Previews PreviewLinks
}

func New(store *storage.Store, site uuid.UUID, protocol *oauthserver.Server, generation int64, origin string, hostIDs ...uuid.UUID) (*Server, error) {
	u, err := url.Parse(origin)
	if store == nil || site == uuid.Nil || protocol == nil || generation < 1 || err != nil || u.String() != origin || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(origin, "#") || u.Hostname() != strings.ToLower(u.Hostname()) {
		return nil, errors.New("invalid remote MCP configuration")
	}
	metadata, resource := protocol.Metadata()
	hostID := uuid.Nil
	if len(hostIDs) > 1 {
		return nil, errors.New("invalid remote MCP host binding")
	}
	if len(hostIDs) == 1 {
		hostID = hostIDs[0]
	}
	for _, scope := range resource.ScopesSupported {
		if !strings.Contains(scope, ":") && hostID == uuid.Nil {
			return nil, errors.New("agent connections require a host binding")
		}
	}
	if metadata.Issuer != origin+"/oauth" || resource.Resource != origin+"/mcp" {
		return nil, errors.New("invalid remote MCP configuration")
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || ip != nil && ip.IsLoopback())) {
		return nil, errors.New("invalid remote MCP configuration")
	}
	limits := store.Limits()
	concurrent := max(1, limits.MCPMaxConcurrentCalls)
	return &Server{Store: store, Site: site, HostID: hostID, Protocol: protocol, Generation: generation, Origin: origin, host: u.Host, slots: make(chan struct{}, max(16, concurrent*4)), nativeSlots: make(chan struct{}, concurrent), bodyTimeout: 15 * time.Second, slotWait: 10 * time.Second, MediaImportClient: publicClient(5 * time.Minute)}, nil
}

// limits returns the site's active runtime limits, or defaults if Store is nil (e.g. in unit tests).
func (s *Server) limits() storage.LimitsSettings {
	if s == nil || s.Store == nil {
		return storage.DefaultLimitsSettings()
	}
	return s.Store.Limits()
}

// requestTimeout returns the active per-request MCP timeout.
func (s *Server) requestTimeout() time.Duration {
	return s.limits().MCPRequestTimeout()
}

// bodyReadTimeout scales the MCP HTTP body read deadline with the active MCP
// request timeout so large base64 uploads on slower links are not cut off at the
// default 15s floor, while respecting explicit non-default test overrides.
func (s *Server) bodyReadTimeout() time.Duration {
	const defaultBodyTimeout = 15 * time.Second
	if s.bodyTimeout > 0 && s.bodyTimeout != defaultBodyTimeout {
		return s.bodyTimeout
	}
	return max(defaultBodyTimeout, s.requestTimeout())
}

// currentSlots returns the outer request concurrency semaphore channel.
func (s *Server) currentSlots() chan struct{} {
	s.nativeSlotsMu.RLock()
	slots := s.slots
	s.nativeSlotsMu.RUnlock()
	return slots
}

// currentNativeSlots returns the active concurrency semaphore channel.
func (s *Server) currentNativeSlots() chan struct{} {
	s.nativeSlotsMu.RLock()
	slots := s.nativeSlots
	s.nativeSlotsMu.RUnlock()
	return slots
}

// SetLimits applies updated site limits live without restarting the MCP server.
func (s *Server) SetLimits(limits storage.LimitsSettings) {
	if s == nil {
		return
	}
	concurrent := max(1, limits.MCPMaxConcurrentCalls)
	outerCap := max(16, concurrent*4)
	s.nativeSlotsMu.Lock()
	if cap(s.nativeSlots) != concurrent {
		s.nativeSlots = make(chan struct{}, concurrent)
	}
	if cap(s.slots) != outerCap {
		s.slots = make(chan struct{}, outerCap)
	}
	s.nativeSlotsMu.Unlock()
}

// allowRequest never consults Forwarded or X-Forwarded-Host.
func (s *Server) allowRequest(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !strings.EqualFold(r.Host, s.host) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return false
	}
	origins := r.Header.Values("Origin")
	if len(origins) > 0 && (len(origins) != 1 || origins[0] != s.Origin) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return false
	}
	return true
}

// TokenHandler delegates all authorization transitions to the CMS transaction store.
func (s *Server) TokenHandler() http.Handler {
	handler := s.Protocol.TokenHandler(func(ctx context.Context, request oauthserver.TokenRequest) (oauthserver.TokenResult, error) {
		if request.GrantType == "refresh_token" {
			return s.refreshAgent(ctx, request)
		}
		if result, err := s.exchangeAgent(ctx, request); !errors.Is(err, storage.ErrNotFound) {
			return result, err
		}
		code, err := oauthserver.DigestSecret(request.Code)
		if err != nil {
			return oauthserver.TokenResult{}, oauthserver.ErrInvalidGrant
		}
		challenge, err := oauthserver.PKCEChallenge(request.Verifier)
		if err != nil {
			return oauthserver.TokenResult{}, oauthserver.ErrInvalidGrant
		}
		token, digest, err := oauthserver.NewSecret(nil)
		if err != nil {
			return oauthserver.TokenResult{}, err
		}
		result, err := s.Store.ExchangeRemoteMCP(ctx, storage.RemoteMCPExchange{SiteID: s.Site, Generation: s.Generation, Configuration: s.Protocol.Fingerprint(), CodeDigest: code, TokenDigest: digest, ClientID: request.ClientID, RedirectURI: request.RedirectURI, Resource: request.Resource, Challenge: challenge})
		if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrConflict) {
			return oauthserver.TokenResult{}, oauthserver.ErrInvalidGrant
		}
		if err != nil {
			return oauthserver.TokenResult{}, err
		}
		scopes := []string{}
		if result.Scope.ShareText {
			scopes = append(scopes, "article:text")
		}
		if result.Scope.ShareSEO {
			scopes = append(scopes, "article:seo")
		}
		if result.Scope.ShareMedia {
			scopes = append(scopes, "article:media")
		}
		if result.Scope.ShareFullRead {
			scopes = append(scopes, "article:full-read")
		}
		if result.Scope.ShareHistory {
			scopes = append(scopes, "article:history")
		}
		if result.Scope.ShareSave {
			scopes = append(scopes, "article:save")
		}
		seconds := int64(time.Until(result.ExpiresAt).Seconds())
		return oauthserver.TokenResult{AccessToken: token, ExpiresIn: seconds, Scopes: scopes}, nil
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.allowRequest(w, r) {
			return
		}
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(s.bodyTimeout))
		slots := s.currentSlots()
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), s.requestTimeout())
		defer cancel()
		handler.ServeHTTP(w, r.WithContext(ctx))
	})
}

type draft struct {
	ContentID      string    `json:"content_id"`
	Locale         string    `json:"locale"`
	Version        int64     `json:"version"`
	Revision       int64     `json:"revision"`
	Title          *string   `json:"title,omitempty"`
	Paragraphs     *[]string `json:"paragraphs,omitempty"`
	SEODescription *string   `json:"seo_description,omitempty"`
	TextTruncated  bool      `json:"text_truncated"`
}
type mediaQuery struct {
	Prefix string `json:"prefix,omitempty" jsonschema:"Optional filename prefix for eligible covers."`
}
type mediaItem struct {
	VersionID string `json:"version_id"`
	Name      string `json:"name"`
}
type mediaPage struct {
	Items []mediaItem `json:"items"`
}

// statelessCapabilities offers tools without list changes. Every request gets
// its own server, so no change can ever be announced, and a client told
// otherwise holds a subscriptions/listen stream open until its deadline.
func statelessCapabilities() *mcp.ServerCapabilities {
	return &mcp.ServerCapabilities{
		Logging:   &mcp.LoggingCapabilities{},
		Tools:     &mcp.ToolCapabilities{},
		Resources: &mcp.ResourceCapabilities{},
		Prompts:   &mcp.PromptCapabilities{},
	}
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.allowRequest(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !validProfileQuery(r) {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(s.bodyReadTimeout()))
		reject := func() {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s/.well-known/oauth-protected-resource/mcp", scope="%s"`, s.Origin, strings.Join(storage.AgentScopeNames(), " ")))
			http.Error(w, "unauthorized", http.StatusUnauthorized)
		}
		values := r.Header.Values("Authorization")
		if len(values) != 1 || !strings.HasPrefix(values[0], "Bearer ") {
			reject()
			return
		}
		bearer := strings.TrimPrefix(values[0], "Bearer ")
		if strings.HasPrefix(bearer, "ppk1_") {
			s.serveKey(w, r, bearer, reject)
			return
		}
		digest, err := oauthserver.DigestSecret(bearer)
		if err != nil {
			reject()
			return
		}
		slots := s.currentSlots()
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), s.requestTimeout())
		defer cancel()
		r = r.WithContext(ctx)
		_, resource := s.Protocol.Metadata()
		authority := storage.RemoteMCPAuthority{SiteID: s.Site, TokenDigest: digest, Configuration: s.Protocol.Fingerprint(), Generation: s.Generation, Resource: resource.Resource}
		agent, siteErr := s.Store.ReadAgentSession(ctx, authority)
		if siteErr == nil {
			if s.HostID == uuid.Nil {
				reject()
				return
			}
			s.serveCaller(w, r, caller{OAuth: authority}, &agent, nil)
			return
		}
		if !errors.Is(siteErr, storage.ErrNotFound) && !errors.Is(siteErr, storage.ErrForbidden) {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		scopes, err := s.Store.RemoteMCPPermissions(ctx, authority)
		if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrForbidden) {
			reject()
			return
		}
		if err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		requestLimit := int64(128 << 10)
		if scopes.ShareFullRead || scopes.ShareSave {
			// Native JSON plus a bounded JSON-RPC envelope. The limit is chosen
			// only from the authenticated grant, before the SDK reads the body.
			bodyLimit := max(storage.MaxJSONBytes, s.limits().MaxArticleBodyBytes())
			requestLimit = int64(storage.MaxFieldsDocumentBytes + bodyLimit + (1 << 20) + (64 << 10))
			release, ok := s.admitNative(w, r, requestLimit)
			if !ok {
				return
			}
			defer release()
		}
		server := mcp.NewServer(&mcp.Implementation{Name: "pressprout", Version: "1"}, &mcp.ServerOptions{Instructions: "Use only the article and permissions selected by the editor.", Capabilities: statelessCapabilities()})
		server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
			return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
				result, err := next(ctx, method, request)
				if method != "tools/list" || err != nil {
					return result, err
				}
				current, err := s.Store.RemoteMCPPermissions(ctx, authority)
				if err != nil || current != scopes {
					return nil, &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "the shared article is unavailable"}
				}
				list, ok := result.(*mcp.ListToolsResult)
				if !ok {
					return nil, &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "the shared article is unavailable"}
				}
				list.Cacheable = mcp.Cacheable{CacheScope: "private", TTLMs: 0}
				return list, nil
			}
		})
		readonly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
		if scopes.ShareText || scopes.ShareSEO {
			mcp.AddTool(server, &mcp.Tool{Name: "read_draft", Description: "Read the saved article fields selected by the editor.", Annotations: readonly}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, draft, error) {
				saved, err := s.Store.ReadRemoteMCP(ctx, authority)
				if err != nil {
					return nil, draft{}, errors.New("the shared article is unavailable")
				}
				out := draft{ContentID: saved.ContentID.String(), Locale: saved.Locale, Version: saved.Version, Revision: saved.DraftRevision}
				if saved.Scope.ShareText {
					title := editorialmcp.TextLimit(saved.Title, 1024)
					paragraphs, truncated := editorialmcp.Paragraphs(saved.Body)
					out.Title = &title
					out.Paragraphs = &paragraphs
					out.TextTruncated = truncated || len(title) < len(saved.Title)
				}
				if saved.Scope.ShareSEO {
					out.SEODescription = &saved.SEODescription
				}
				return nil, out, nil
			})
		}
		if scopes.ShareMedia {
			mcp.AddTool(server, &mcp.Tool{Name: "list_cover_images", Description: "List eligible cover images selected by the editor.", Annotations: readonly}, func(ctx context.Context, _ *mcp.CallToolRequest, in mediaQuery) (*mcp.CallToolResult, mediaPage, error) {
				images, err := s.Store.ListRemoteMCPImages(ctx, authority, in.Prefix, 12)
				if err != nil {
					return nil, mediaPage{}, errors.New("the shared media is unavailable")
				}
				out := mediaPage{Items: []mediaItem{}}
				for _, image := range images {
					out.Items = append(out.Items, mediaItem{VersionID: image.VersionID.String(), Name: image.Name})
				}
				return nil, out, nil
			})
		}
		s.registerNativeTools(server, scopes, caller{OAuth: authority})
		mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: requestLimit,
			// The configured Host and Origin are validated above; this permits a loopback reverse proxy.
			DisableLocalhostProtection: true}).ServeHTTP(w, r)
	})
}

// MetadataHandlers expose only the statically configured OAuth endpoints.
func (s *Server) AuthorizationMetadataHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.allowRequest(w, r) {
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		slots := s.currentSlots()
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), s.requestTimeout())
		defer cancel()
		r = r.WithContext(ctx)
		if err := s.Store.CheckRemoteMCPConfig(r.Context(), s.Site, s.Generation, s.Protocol.Fingerprint()); err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		metadata, _ := s.Protocol.Metadata()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if settings, err := s.Store.AgentSettings(r.Context(), s.Site); err == nil && settings.AllowLoopbackDCR {
			raw, mErr := json.Marshal(metadata)
			if mErr == nil {
				var doc map[string]any
				if json.Unmarshal(raw, &doc) == nil {
					doc["registration_endpoint"] = s.Origin + "/oauth/register"
					_ = json.NewEncoder(w).Encode(doc)
					return
				}
			}
		}
		_ = json.NewEncoder(w).Encode(metadata)
	})
}
func (s *Server) ResourceMetadataHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.allowRequest(w, r) {
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		slots := s.currentSlots()
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), s.requestTimeout())
		defer cancel()
		r = r.WithContext(ctx)
		if err := s.Store.CheckRemoteMCPConfig(r.Context(), s.Site, s.Generation, s.Protocol.Fingerprint()); err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		_, metadata := s.Protocol.Metadata()
		// A client may ask for every scope listed here, so this names what the
		// 401 challenge names. The article scopes cannot be requested with the
		// agent scopes; a registered client of that flow names its own.
		metadata.ScopesSupported = storage.AgentScopeNames()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(metadata)
	})
}
